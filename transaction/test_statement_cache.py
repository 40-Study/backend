"""Phiên MB dùng chung và cache sao kê (statement_cache.py).

Chạy: cd transaction && python -m pytest -q
"""
import datetime
import threading
import time
import types

import pytest

import statement_cache
from statement_cache import BankCoolingDown, BankLoginHalted, BankSessionBusy, MBSession, StatementCache, int_env, redact, vn_datetime

UTC = datetime.timezone.utc
# 02/12/2026 10:00:00 giờ VN (03:00 UTC), không phụ thuộc múi giờ máy chạy test.
NOW = datetime.datetime(2026, 12, 2, 3, 0, 0, tzinfo=UTC).timestamp()


def _row(ref, date="02/12/2026 09:00:00"):
    return types.SimpleNamespace(refNo=ref, transactionDate=date, creditAmount="100000", description=ref)


class FakeBank:
    """Client MB giả: đếm lần đăng nhập/kéo sao kê, có thể lỗi theo lịch, phát hiện hai luồng dùng cùng lúc."""

    def __init__(self, rows=(), fail_times=0, delay=0.0):
        self.rows = list(rows)
        self.fail_times = fail_times
        self.delay = delay
        self.logins = 0
        self.fetches = []
        self.in_use = 0
        self.overlapped = False
        self._lock = threading.Lock()

    def factory(self):
        self.logins += 1
        return self

    def getTransactionAccountHistory(self, accountNo, from_date, to_date):
        with self._lock:
            self.in_use += 1
            if self.in_use > 1:
                self.overlapped = True
        try:
            if self.delay:
                time.sleep(self.delay)
            self.fetches.append((accountNo, from_date, to_date))
            if self.fail_times > 0:
                self.fail_times -= 1
                raise RuntimeError("session expired")
            return types.SimpleNamespace(transactionHistoryList=list(self.rows))
        finally:
            with self._lock:
                self.in_use -= 1


def _session(bank, account="0123", **kw):
    kw.setdefault("retry_base", 0)  # mặc định không chờ lùi; test lùi truyền retry_base riêng
    return MBSession(bank.factory, lambda: account, **kw)


class Clock:
    def __init__(self, now=NOW):
        self.now = now

    def __call__(self):
        return self.now


def _dt(day, hour=0):
    return datetime.datetime(2026, 12, day, hour, 0, 0)


# ---------- MBSession ----------

def test_session_logs_in_once_for_many_fetches():
    bank = FakeBank([_row("A")])
    session = _session(bank)
    for _ in range(5):
        assert [r.refNo for r in session.fetch(_dt(1), _dt(2, 23))] == ["A"]
    assert bank.logins == 1
    assert len(bank.fetches) == 5
    assert bank.fetches[0][0] == "0123"


def test_session_logs_in_again_only_after_an_error():
    bank = FakeBank([_row("A")], fail_times=1)
    session = _session(bank)
    with pytest.raises(RuntimeError):
        session.fetch(_dt(1), _dt(2))
    assert session.fetch(_dt(1), _dt(2))[0].refNo == "A"
    session.fetch(_dt(1), _dt(2))
    assert bank.logins == 2  # lần đầu + một lần sau lỗi, không thêm nữa


def test_session_serialises_concurrent_callers():
    bank = FakeBank([_row("A")], delay=0.01)
    session = _session(bank)
    threads = [threading.Thread(target=session.fetch, args=(_dt(1), _dt(2))) for _ in range(8)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    assert not bank.overlapped
    assert bank.logins == 1
    assert len(bank.fetches) == 8


# ---------- StatementCache ----------

def test_cache_answers_nothing_before_first_refresh():
    cache = StatementCache(_session(FakeBank()), clock=Clock())
    assert cache.rows_for(_dt(2), _dt(2, 23)) is None


def test_refresh_pulls_lookback_window_once():
    bank = FakeBank([_row("A")])
    cache = StatementCache(_session(bank), lookback_days=3, clock=Clock())
    assert cache.refresh() == 1
    _, from_date, to_date = bank.fetches[0]
    assert from_date == datetime.datetime(2026, 11, 29, 0, 0, 0)
    assert to_date == datetime.datetime(2026, 12, 2, 10, 0, 0)


def test_cached_lookups_do_not_call_the_bank():
    bank = FakeBank([_row("A")])
    cache = StatementCache(_session(bank), clock=Clock())
    cache.refresh()
    for _ in range(10):
        assert [r.refNo for r in cache.statement(_dt(1), _dt(2, 23))] == ["A"]
    assert len(bank.fetches) == 1
    assert bank.logins == 1


def test_rows_are_filtered_by_bank_day_like_mb_does():
    rows = [
        _row("OLD", "29/11/2026 08:00:00"),
        _row("IN-1", "01/12/2026 23:59:00"),
        _row("IN-2", "02/12/2026 09:00:00"),
        _row("DATE-ONLY", "02/12/2026"),
    ]
    cache = StatementCache(_session(FakeBank(rows)), clock=Clock())
    cache.refresh()
    got = cache.rows_for(_dt(1, 15), _dt(2, 1))  # giờ trong ngày không quan trọng, chỉ ngày
    assert [r.refNo for r in got] == ["IN-1", "IN-2", "DATE-ONLY"]


def test_unparseable_date_is_kept_for_go_to_judge():
    cache = StatementCache(_session(FakeBank([_row("ODD", "??")])), clock=Clock())
    cache.refresh()
    assert [r.refNo for r in cache.rows_for(_dt(2), _dt(2))] == ["ODD"]


def test_window_older_than_cache_goes_to_the_bank():
    bank = FakeBank([_row("A")])
    cache = StatementCache(_session(bank), lookback_days=3, clock=Clock())
    cache.refresh()
    old_from = datetime.datetime(2026, 11, 20)
    assert cache.rows_for(old_from, _dt(2)) is None
    cache.statement(old_from, _dt(2))
    assert len(bank.fetches) == 2
    assert bank.fetches[1][1] == old_from
    assert bank.logins == 1  # cùng phiên, không đăng nhập lại


def test_stale_cache_never_answers_not_found_from_old_data():
    """Luồng nền lỗi lâu thì không được trả "không thấy" từ bản cũ: gọi thẳng ngân hàng (lỗi thì lỗi thật)."""
    clock = Clock()
    bank = FakeBank([])
    cache = StatementCache(_session(bank), refresh_seconds=20, clock=clock)
    cache.refresh()
    clock.now += 20 * statement_cache.STALE_AFTER_REFRESHES + 1
    assert cache.rows_for(_dt(2), _dt(2)) is None
    bank.rows = [_row("NEW")]
    assert [r.refNo for r in cache.statement(_dt(2), _dt(2))] == ["NEW"]


def test_cache_still_fresh_within_a_few_refresh_periods():
    clock = Clock()
    cache = StatementCache(_session(FakeBank([_row("A")])), refresh_seconds=20, clock=clock)
    cache.refresh()
    clock.now += 20 * statement_cache.STALE_AFTER_REFRESHES
    assert cache.rows_for(_dt(2), _dt(2)) is not None


def test_failed_refresh_keeps_previous_snapshot():
    bank = FakeBank([_row("A")])
    cache = StatementCache(_session(bank), clock=Clock())
    cache.refresh()
    bank.fail_times = 1
    with pytest.raises(RuntimeError):
        cache.refresh()
    assert [r.refNo for r in cache.rows_for(_dt(2), _dt(2))] == ["A"]


def test_readers_always_see_a_whole_snapshot_while_refreshing():
    """Nhiều luồng đọc trong lúc luồng khác kéo lại: mỗi lần đọc thấy trọn một bản (toàn A hoặc toàn B)."""
    bank = FakeBank([_row(f"A{i}") for i in range(50)])
    cache = StatementCache(_session(bank), clock=Clock())
    cache.refresh()
    errors = []
    stop = threading.Event()

    def reader():
        while not stop.is_set():
            rows = cache.rows_for(_dt(2), _dt(2))
            prefixes = {r.refNo[0] for r in rows}
            if len(rows) != 50 or len(prefixes) != 1:
                errors.append((len(rows), prefixes))

    readers = [threading.Thread(target=reader) for _ in range(4)]
    for t in readers:
        t.start()
    for i in range(30):
        bank.rows = [_row(f"{'AB'[i % 2]}{j}") for j in range(50)]
        cache.refresh()
    stop.set()
    for t in readers:
        t.join()
    assert errors == []


def test_background_thread_refreshes_and_survives_errors():
    bank = FakeBank([_row("A")], fail_times=1)
    cache = StatementCache(_session(bank, retry_base=0.01), refresh_seconds=0.02)
    cache.start()
    try:
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline and cache.rows_for(datetime.datetime.now(), datetime.datetime.now()) is None:
            time.sleep(0.01)
    finally:
        cache.stop()
    assert len(bank.fetches) >= 2  # lần lỗi đầu không giết luồng
    assert bank.logins == 2


def test_refresh_error_log_never_contains_credentials(caplog):
    class LeakyBank(FakeBank):
        def getTransactionAccountHistory(self, **_):
            raise RuntimeError("login failed for user-secret with pass-secret")

    bank = LeakyBank()
    cache = StatementCache(_session(bank), refresh_seconds=0.02, secrets=("user-secret", "pass-secret"))
    with caplog.at_level("WARNING"):
        cache.start()
        time.sleep(0.1)
        cache.stop()
    text = caplog.text
    assert "statement cache refresh failed" in text
    assert "user-secret" not in text and "pass-secret" not in text


# ---------- helpers ----------

def test_redact_hides_every_secret_and_ignores_empty_ones():
    assert redact("u1 p1 u1", ("u1", "p1", "")) == "*** *** ***"
    assert redact(ValueError("plain"), ("",)) == "plain"


@pytest.mark.parametrize("raw,expected", [("", 20), ("25", 25), ("abc", 20), ("2", 20), ("5", 5)])
def test_int_env(raw, expected):
    assert int_env({"X": raw}, "X", 20, 5) == expected


# ---------- giờ VN (container chạy UTC) ----------

@pytest.fixture()
def utc_process(monkeypatch):
    """Tiến trình chạy UTC như container: datetime không chỉ rõ múi giờ sẽ ra giờ UTC."""
    if not hasattr(time, "tzset"):
        pytest.skip("time.tzset không có trên nền tảng này")
    monkeypatch.setenv("TZ", "UTC")
    time.tzset()
    yield
    monkeypatch.undo()
    time.tzset()


def test_vn_datetime_is_vietnam_time_whatever_the_process_zone(utc_process):
    at = datetime.datetime(2026, 12, 2, 18, 0, 0, tzinfo=UTC).timestamp()  # 01:00 ngày 03/12 giờ VN
    assert vn_datetime(at) == datetime.datetime(2026, 12, 3, 1, 0, 0)


def test_night_payments_are_in_cache_when_container_runs_utc(utc_process):
    """00:00-07:00 giờ VN: cache phải hỏi MB tới ngày VN hôm nay, không phải ngày UTC hôm qua."""
    clock = Clock(datetime.datetime(2026, 12, 2, 18, 0, 0, tzinfo=UTC).timestamp())
    bank = FakeBank([_row("NIGHT", "03/12/2026 00:45:00")])
    cache = StatementCache(_session(bank), clock=clock)
    cache.refresh()
    _, from_date, to_date = bank.fetches[0]
    assert to_date.date() == datetime.date(2026, 12, 3)
    assert from_date == datetime.datetime(2026, 11, 30)
    got = cache.rows_for(datetime.datetime(2026, 12, 3, 0, 0), datetime.datetime(2026, 12, 3, 23, 59, 59))
    assert [r.refNo for r in got] == ["NIGHT"]


# ---------- khoá có hạn, lùi sau lỗi ----------

class BlockingBank(FakeBank):
    """Request MB treo cho tới khi release được set."""

    def __init__(self, rows=()):
        super().__init__(rows)
        self.entered = threading.Event()
        self.release = threading.Event()

    def getTransactionAccountHistory(self, **kw):
        self.entered.set()
        self.release.wait(10)
        return super().getTransactionAccountHistory(**kw)


def test_busy_session_fails_fast_instead_of_hanging():
    """Một lời gọi ngân hàng treo không được giữ các lời gọi khác: chúng nhận BankSessionBusy sau lock_timeout."""
    bank = BlockingBank([_row("A")])
    session = _session(bank, lock_timeout=0.05)
    slow = threading.Thread(target=session.fetch, args=(_dt(1), _dt(2)))
    slow.start()
    assert bank.entered.wait(5)
    started = time.monotonic()
    with pytest.raises(BankSessionBusy):
        session.fetch(_dt(1), _dt(2))
    assert time.monotonic() - started < 3  # rộng tay cho máy CI chậm; không có khoá có hạn thì treo 10 giây
    bank.release.set()
    slow.join(5)
    assert [r.refNo for r in session.fetch(_dt(1), _dt(2))] == ["A"]  # hết bận thì dùng lại bình thường


def test_refresh_loop_warns_when_the_session_stays_busy(caplog):
    """Một request MB treo giữ phiên: luồng nền không im lặng mãi mà log cảnh báo, thưa (mỗi BUSY_LOG_EVERY lượt)."""
    bank = BlockingBank([_row("A")])
    session = _session(bank, lock_timeout=0.01)
    stuck = threading.Thread(target=session.fetch, args=(_dt(1), _dt(2)))
    stuck.start()
    assert bank.entered.wait(5)
    cache = StatementCache(session, refresh_seconds=0.01)
    with caplog.at_level("WARNING"):
        cache.start()
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline and "session busy" not in caplog.text:
            time.sleep(0.01)
        cache.stop()
    bank.release.set()
    stuck.join(5)
    warnings = [r for r in caplog.records if "session busy" in r.getMessage()]
    assert warnings, "phiên bận liên tiếp mà không có cảnh báo"
    assert "3 refreshes in a row" in warnings[0].getMessage()


def test_errors_back_off_exponentially_up_to_the_cap():
    clock = Clock(1000.0)
    bank = FakeBank([_row("A")], fail_times=10)
    session = _session(bank, retry_base=20, retry_max=100, clock=clock)
    delays = []
    for _ in range(4):
        with pytest.raises(RuntimeError):
            session.fetch(_dt(1), _dt(2))
        delays.append(session.retry_delay())
        logins = bank.logins
        with pytest.raises(BankCoolingDown):  # trong lúc chờ lùi: không đăng nhập lại
            session.fetch(_dt(1), _dt(2))
        assert bank.logins == logins
        clock.now += session.retry_delay()
    assert delays == [20, 40, 80, 100]


def test_success_resets_the_backoff():
    clock = Clock(1000.0)
    bank = FakeBank([_row("A")], fail_times=2)
    session = _session(bank, retry_base=20, clock=clock)
    for _ in range(2):
        with pytest.raises(RuntimeError):
            session.fetch(_dt(1), _dt(2))
        clock.now += session.retry_delay()
    assert session.fetch(_dt(1), _dt(2))[0].refNo == "A"
    assert session.retry_delay() == 0
    assert session.clients_created == 3


def test_background_refresh_does_not_hammer_logins_while_failing():
    """Mật khẩu sai: luồng nền kéo mỗi 0,01 giây nhưng chỉ đăng nhập lại khi hết thời gian lùi."""
    bank = FakeBank([], fail_times=10_000)
    cache = StatementCache(_session(bank, retry_base=2.0), refresh_seconds=0.01)
    cache.start()
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline and bank.logins == 0:
        time.sleep(0.01)
    time.sleep(0.3)  # ~30 lượt làm mới trong lúc còn chờ lùi 2 giây
    cache.stop()
    assert bank.logins == 1
    assert len(bank.fetches) == 1


def test_apply_request_timeout_bounds_requests_without_timeout(monkeypatch):
    """mbbank gọi requests.post KHÔNG có timeout: với máy chủ nhận kết nối mà không bao giờ trả lời, request phải hết
    giờ (ReadTimeout) trong khoảng đã đặt, không treo mãi giữ khoá phiên."""
    import socket

    requests = pytest.importorskip("requests")
    from requests.adapters import HTTPAdapter

    monkeypatch.setattr(HTTPAdapter, "send", HTTPAdapter.send)  # gỡ lớp bọc sau test
    before = socket.getdefaulttimeout()
    server = socket.socket()
    server.bind(("127.0.0.1", 0))
    server.listen(1)
    held = []
    stop = threading.Event()

    def accept_and_ignore():
        server.settimeout(5)
        try:
            conn, _ = server.accept()
            held.append(conn)  # giữ kết nối, không trả lời
            stop.wait(10)
            conn.close()  # không có timeout thì request treo tới đây rồi lỗi kết nối: test đỏ thay vì treo mãi
        except OSError:
            pass

    acceptor = threading.Thread(target=accept_and_ignore, daemon=True)
    acceptor.start()
    try:
        statement_cache.apply_request_timeout(0.5)
        statement_cache.apply_request_timeout(0.5)  # gọi lại không bọc chồng
        started = time.monotonic()
        with pytest.raises(requests.exceptions.ReadTimeout):
            requests.post(f"http://127.0.0.1:{server.getsockname()[1]}/x", data="{}")
        assert time.monotonic() - started < 5
    finally:
        stop.set()
        for c in held:
            c.close()
        server.close()
        socket.setdefaulttimeout(before)
        statement_cache.apply_request_timeout(statement_cache.DEFAULT_REQUEST_TIMEOUT_SECONDS)


class MBBankAPIError(Exception):
    """Cùng tên lớp lỗi mbbank ném khi MB từ chối một request."""


class RejectingBank(FakeBank):
    """Ngân hàng trả lời được nhưng từ chối khoảng ngày quá dài (MBBankAPIError), như MB với >3 tháng."""

    def getTransactionAccountHistory(self, accountNo, from_date, to_date):
        if (to_date - from_date).days > 90:
            self.fetches.append((accountNo, from_date, to_date))
            raise MBBankAPIError("GW21: range too long")
        return super().getTransactionAccountHistory(accountNo=accountNo, from_date=from_date, to_date=to_date)


def test_request_rejection_on_a_good_session_does_not_back_off():
    clock = Clock(1000.0)
    bank = RejectingBank([_row("A")])
    session = _session(bank, retry_base=20, clock=clock)
    session.fetch(_dt(1), _dt(2))  # phiên đã đăng nhập được
    with pytest.raises(MBBankAPIError):
        session.fetch(datetime.datetime(2026, 1, 1), _dt(2))
    assert session.retry_delay() == 0
    assert [r.refNo for r in session.fetch(_dt(1), _dt(2))] == ["A"]  # mọi người khác vẫn dùng phiên bình thường
    assert session.clients_created == 1


def test_rejection_before_any_success_backs_off_like_a_login_failure():
    """Lỗi khi client chưa từng gọi được (vd sai mật khẩu ném MBBankAPIError) vẫn phải chờ lùi, không đăng nhập liên tục."""
    clock = Clock(1000.0)
    bank = RejectingBank([_row("A")])
    session = _session(bank, retry_base=20, clock=clock)
    with pytest.raises(MBBankAPIError):
        session.fetch(datetime.datetime(2026, 1, 1), _dt(2))
    assert session.retry_delay() == 20
    with pytest.raises(BankCoolingDown):
        session.fetch(_dt(1), _dt(2))


def test_background_refresh_errors_always_back_off():
    clock = Clock(1000.0)
    bank = RejectingBank([_row("A")])
    session = _session(bank, retry_base=20, clock=clock)
    session.fetch(_dt(1), _dt(2))
    with pytest.raises(MBBankAPIError):
        session.fetch(datetime.datetime(2026, 1, 1), _dt(2), background=True)
    assert session.retry_delay() == 20


def test_client_creation_failure_also_backs_off():
    clock = Clock(1000.0)
    calls = []

    def broken_factory():
        calls.append(1)
        raise RuntimeError("cannot build client")

    session = MBSession(broken_factory, lambda: "0123", retry_base=20, clock=clock)
    with pytest.raises(RuntimeError):
        session.fetch(_dt(1), _dt(2))
    with pytest.raises(BankCoolingDown):
        session.fetch(_dt(1), _dt(2))
    assert len(calls) == 1
    clock.now += 20
    with pytest.raises(RuntimeError):
        session.fetch(_dt(1), _dt(2))
    assert session.retry_delay() == 40



# ---------- Chặn đăng nhập lặp (MB khoá tài khoản) ----------

class MBLoginRejected(Exception):
    """Cùng tên với mbbank_compat.MBLoginRejected (statement_cache nhận diện theo tên)."""


def test_login_rejection_stops_all_further_logins():
    bank = FakeBank()

    def reject(**_):
        raise MBLoginRejected("MB rejected the login (GW18): wrong password")

    bank.getTransactionAccountHistory = reject
    clock = Clock(0)
    session = _session(bank, clock=clock)
    with pytest.raises(MBLoginRejected):
        session.fetch(_dt(1), _dt(2), background=True)
    for _ in range(5):
        clock.now += 3600
        with pytest.raises(BankLoginHalted):
            session.fetch(_dt(1), _dt(2))
    assert bank.logins == 1
    assert "GW18" in session.halted


def test_missing_credentials_halt_without_calling_bank():
    calls = []

    def factory():
        calls.append(1)
        raise BankLoginHalted("MB_USERNAME / MB_PASSWORD are not configured")

    session = MBSession(factory, lambda: "0123", retry_base=0)
    with pytest.raises(BankLoginHalted):
        session.fetch(_dt(1), _dt(2))
    with pytest.raises(BankLoginHalted):
        session.fetch(_dt(1), _dt(2))
    assert len(calls) == 1


def test_logins_are_capped_per_hour_even_when_each_succeeds():
    """Phiên bị đá liên tục (nơi khác dùng cùng tài khoản): mỗi lần đăng nhập lại đều thành công rồi lại mất phiên."""
    bank = FakeBank([_row("A")])
    clock = Clock(0)
    session = _session(bank, clock=clock, max_logins_per_hour=3)
    for _ in range(3):
        session.fetch(_dt(1), _dt(2))
        session._client = None  # giống MBSessionLost ở lượt sau: bỏ client, phải đăng nhập lại
        clock.now += 60
    with pytest.raises(BankCoolingDown, match="too many logins"):
        session.fetch(_dt(1), _dt(2))
    assert bank.logins == 3
    clock.now = 3600 + 1  # lần đăng nhập đầu đã ra khỏi giờ trượt
    session.fetch(_dt(1), _dt(2))
    assert bank.logins == 4


def test_background_loop_survives_halt_quietly(caplog):
    bank = FakeBank()

    def reject(**_):
        raise MBLoginRejected("MB rejected the login (GW21): account locked")

    bank.getTransactionAccountHistory = reject
    cache = StatementCache(_session(bank), refresh_seconds=0.01)
    cache.start()
    time.sleep(0.2)
    cache.stop()
    assert bank.logins == 1
    assert sum("MB login stopped" in r.getMessage() for r in caplog.records) == 1
