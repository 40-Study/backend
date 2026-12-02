"""Phiên MB dùng chung và cache sao kê (statement_cache.py).

Chạy: cd transaction && python -m pytest -q
"""
import datetime
import threading
import time
import types

import pytest

import statement_cache
from statement_cache import MBSession, StatementCache, int_env, redact

# 02/12/2026 10:00:00 giờ máy chạy test.
NOW = datetime.datetime(2026, 12, 2, 10, 0, 0).timestamp()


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


def _session(bank, account="0123"):
    return MBSession(bank.factory, lambda: account)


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
    assert to_date == datetime.datetime.fromtimestamp(NOW)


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
    cache = StatementCache(_session(bank), refresh_seconds=0.02)
    cache.start()
    try:
        deadline = time.monotonic() + 3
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
