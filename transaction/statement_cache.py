"""Một phiên MB Bank dùng chung và cache sao kê cho service giao dịch.

Vì sao: trước đây MỖI lần backend Go hỏi một mã thanh toán, grpc_server tạo client MB mới và đăng nhập lại từ đầu,
nên mỗi lần kiểm tra chậm vài giây và dễ bị ngân hàng giới hạn/captcha. Giờ:
  - MBSession giữ MỘT client đã đăng nhập, chỉ tạo lại (đăng nhập lại) khi lần gọi trước lỗi (phiên hết hạn, mạng).
  - StatementCache kéo sao kê N ngày gần nhất mỗi 15-30 giây ở một luồng nền; CheckTransaction/GetTransactions đọc
    từ cache thay vì gọi ngân hàng. Cache cũ quá hạn (luồng nền đang lỗi) hoặc cửa sổ hỏi cũ hơn phạm vi cache thì
    trả None để caller gọi thẳng ngân hàng qua đúng phiên dùng chung, không bao giờ trả "không thấy" từ dữ liệu cũ.

Mọi mốc ngày tính theo giờ Việt Nam (UTC+7, VN_TZ), không theo múi giờ của máy: MB lọc sao kê theo NGÀY giờ VN, và
container chạy UTC từng làm cache bỏ sót mọi giao dịch từ 00:00 đến 07:00 giờ VN.

An toàn khi nhiều luồng gRPC gọi cùng lúc:
  - MBSession khoá quanh client (client mbbank không thread-safe). Chờ khoá có hạn (lock_timeout): một lời gọi ngân
    hàng treo không giữ được các RPC khác, chúng nhận lỗi (Go coi là ngân hàng chưa trả lời) thay vì treo theo.
  - Sau mỗi lần lỗi, MBSession không đăng nhập lại ngay mà chờ lùi dần (20 giây, gấp đôi mỗi lần, tối đa 15 phút) để
    ngân hàng lỗi không biến thành hàng nghìn lần đăng nhập mỗi ngày (MB khoá tài khoản).
  - MB từ chối đăng nhập (sai mật khẩu, tài khoản khoá, chưa kích hoạt...) thì dừng hẳn mọi lần đăng nhập tới khi
    khởi động lại (BankLoginHalted): chờ lùi rồi thử lại vẫn là một lần sai nữa, đủ năm lần là MB khoá tài khoản.
  - Tối đa max_logins_per_hour lần đăng nhập mỗi giờ, kể cả khi lần nào cũng thành công: phiên bị đá liên tục (thường
    do nơi khác chạy cùng tài khoản MB) không được biến thành đăng nhập mỗi vài chục giây.
  - StatementCache thay cả danh sách dưới khoá nên người đọc luôn thấy một bản sao kê trọn vẹn.

Không bao giờ ghi tên đăng nhập/mật khẩu ra log: mọi chuỗi lỗi đi qua redact() trước khi log hoặc trả về Go.
"""
import collections
import datetime
import logging
import socket
import threading
import time

logger = logging.getLogger(__name__)

DEFAULT_REFRESH_SECONDS = 20
MIN_REFRESH_SECONDS = 5
DEFAULT_LOOKBACK_DAYS = 3
# Cache coi là còn dùng được khi lần kéo thành công gần nhất cách hiện tại không quá chừng này lần chu kỳ.
STALE_AFTER_REFRESHES = 3
# Chờ khoá phiên tối đa chừng này giây; phải dưới timeout tra cứu 10 giây của Go (bankLookupTimeout).
DEFAULT_LOCK_TIMEOUT_SECONDS = 8
# Timeout mỗi request HTTP tới MB (mbbank không đặt timeout). Request MB đi qua curl_cffi (mbbank_compat) và lấy giá trị
# này từ socket.setdefaulttimeout; bọc HTTPAdapter chỉ còn cho request nào vẫn đi qua requests.
DEFAULT_REQUEST_TIMEOUT_SECONDS = 30
# Lùi sau lỗi: lần lỗi thứ n chờ min(BASE * 2^(n-1), MAX) giây trước khi đăng nhập lại.
RETRY_BASE_SECONDS = 20
RETRY_MAX_SECONDS = 15 * 60
# Tối đa chừng này lần đăng nhập (tạo client mới) trong một giờ trượt.
DEFAULT_MAX_LOGINS_PER_HOUR = 4
LOGIN_WINDOW_SECONDS = 3600
# Luồng nền thấy phiên bận liên tiếp chừng này lượt thì log một cảnh báo (rồi mỗi chừng ấy lượt nữa).
BUSY_LOG_EVERY = 3

# Giờ Việt Nam, cố định +07 (VN không có giờ mùa hè), không phụ thuộc tzdata của image.
VN_TZ = datetime.timezone(datetime.timedelta(hours=7), "ICT")

_MB_DATE_FORMATS = ("%d/%m/%Y %H:%M:%S", "%d/%m/%Y")


class BankSessionBusy(Exception):
    """Phiên MB đang bận (lời gọi khác chưa xong) quá lock_timeout."""


class BankCoolingDown(Exception):
    """Lần gọi trước lỗi: chưa tới lúc được đăng nhập lại."""


class BankLoginHalted(Exception):
    """Đăng nhập MB bị từ chối (hoặc chưa cấu hình tài khoản): không đăng nhập nữa tới khi khởi động lại service."""


def is_login_rejection(exc):
    """MB từ chối chính lần đăng nhập (mbbank_compat.MBLoginRejected), hoặc lỗi đã là BankLoginHalted."""
    return isinstance(exc, BankLoginHalted) or type(exc).__name__ == "MBLoginRejected"


def vn_datetime(timestamp):
    """Unix timestamp -> datetime (naive) theo giờ VN, đúng ngày MB dùng để lọc sao kê."""
    return datetime.datetime.fromtimestamp(timestamp, VN_TZ).replace(tzinfo=None)


def apply_request_timeout(seconds):
    """Mọi request HTTP của tiến trình (mbbank không đặt timeout) có timeout `seconds`, để một request MB treo không giữ
    khoá phiên mãi. Request MB đi qua curl_cffi (mbbank_compat) đọc giá trị từ socket.getdefaulttimeout(), nên dòng
    setdefaulttimeout dưới đây là thứ áp timeout cho chúng.

    socket.setdefaulttimeout một mình KHÔNG đủ: requests truyền timeout=None xuống urllib3, và urllib3 coi None là
    "chờ mãi" rồi gọi sock.settimeout(None), đè mất mặc định. Nên bọc HTTPAdapter.send: lời gọi không có timeout (hoặc
    None) nhận `seconds`; lời gọi đã tự đặt timeout giữ nguyên. Gọi lại thì chỉ đổi giá trị, không bọc chồng.
    """
    global _request_timeout_seconds
    _request_timeout_seconds = seconds
    socket.setdefaulttimeout(seconds)
    try:
        from requests.adapters import HTTPAdapter
    except ImportError:  # không có requests thì không có gì để bọc
        return
    if getattr(HTTPAdapter.send, "_mb_default_timeout", False):
        return
    original = HTTPAdapter.send

    def send(self, request, *args, **kwargs):
        if len(args) >= 2:  # send(request, stream, timeout, ...)
            if args[1] is None:
                args = (args[0], _request_timeout_seconds) + tuple(args[2:])
        elif kwargs.get("timeout") is None:
            kwargs["timeout"] = _request_timeout_seconds
        return original(self, request, *args, **kwargs)

    send._mb_default_timeout = True
    HTTPAdapter.send = send


_request_timeout_seconds = DEFAULT_REQUEST_TIMEOUT_SECONDS


def is_request_rejection(exc):
    """MB trả lời nhưng từ chối CHÍNH request này (vd khoảng ngày quá dài): mbbank ném MBBankAPIError. Khác lỗi mạng,
    timeout hay lỗi phiên, lỗi này không nói gì về phiên đăng nhập."""
    return type(exc).__name__ == "MBBankAPIError"


def redact(text, secrets):
    """Thay mọi bí mật (tên đăng nhập, mật khẩu) trong chuỗi lỗi bằng ***."""
    out = str(text)
    for secret in secrets:
        if secret:
            out = out.replace(secret, "***")
    return out


def int_env(env, name, default, minimum):
    """Đọc số nguyên dương từ env; sai hoặc dưới mức tối thiểu thì dùng mặc định."""
    raw = str(env.get(name, "") or "").strip()
    if not raw:
        return default
    try:
        value = int(raw)
    except ValueError:
        logger.warning("%s=%r is not an integer, using %d", name, raw, default)
        return default
    if value < minimum:
        logger.warning("%s=%d is below %d, using %d", name, value, minimum, default)
        return default
    return value


def _row_date(row):
    """Ngày giao dịch (theo giờ ngân hàng) của một dòng sao kê; None nếu không đọc được."""
    raw = str(getattr(row, "transactionDate", "") or "").strip()
    for fmt in _MB_DATE_FORMATS:
        try:
            return datetime.datetime.strptime(raw, fmt).date()
        except ValueError:
            continue
    return None


class MBSession:
    """Một client MB Bank đã đăng nhập, dùng chung cho mọi luồng.

    factory tạo client mới (mbbank đăng nhập ở request đầu của client đó); account_no là hàm trả số tài khoản lúc gọi.
    Lần gọi lỗi thì bỏ client và chờ lùi (BankCoolingDown) trước khi tạo client mới, còn lại giữ nguyên phiên.
    clients_created đếm số client đã tạo, tức số lần phiên được dựng lại từ đầu; mbbank còn tự đăng nhập lại bên trong
    một client khi phiên hết hạn, phần đó không đếm được từ ngoài.
    """

    def __init__(self, factory, account_no, lock_timeout=DEFAULT_LOCK_TIMEOUT_SECONDS,
                 retry_base=RETRY_BASE_SECONDS, retry_max=RETRY_MAX_SECONDS, clock=time.monotonic,
                 max_logins_per_hour=DEFAULT_MAX_LOGINS_PER_HOUR):
        self._factory = factory
        self._account_no = account_no
        self._lock_timeout = lock_timeout
        self._retry_base = retry_base
        self._retry_max = retry_max
        self._clock = clock
        self._client = None
        self._client_ok = False  # client hiện tại đã có ít nhất một lần gọi thành công (đã đăng nhập được)
        self._lock = threading.Lock()
        self._failures = 0
        self._retry_at = 0.0
        self._max_logins = max_logins_per_hour
        self._logins = collections.deque()  # thời điểm (clock) các lần tạo client trong giờ trượt gần nhất
        self._login_limit_warned = False
        self._halted = None  # lý do dừng đăng nhập (chuỗi), None khi chưa dừng
        self.clients_created = 0

    def retry_delay(self):
        """Thời gian chờ sau chuỗi lỗi hiện tại (0 khi chưa lỗi)."""
        if self._failures == 0:
            return 0
        return min(self._retry_base * (2 ** (self._failures - 1)), self._retry_max)

    def _fail(self):
        """Bỏ client và bắt đầu (hoặc kéo dài) thời gian chờ lùi trước lần đăng nhập sau."""
        self._client = None
        self._client_ok = False
        self._failures += 1
        self._retry_at = self._clock() + self.retry_delay()

    @property
    def halted(self):
        """Lý do đã dừng đăng nhập, hoặc None."""
        return self._halted

    def _halt(self, exc):
        self._client = None
        self._client_ok = False
        self._halted = str(exc)
        logger.error("MB login stopped until the service restarts (fix MB_USERNAME/MB_PASSWORD or unlock the "
                     "account first): %s", self._halted)

    def _login_limit_wait(self, now):
        """Số giây phải chờ trước khi được đăng nhập thêm (0 khi còn trong hạn mức giờ trượt)."""
        while self._logins and now - self._logins[0] >= LOGIN_WINDOW_SECONDS:
            self._logins.popleft()
        if len(self._logins) < self._max_logins:
            self._login_limit_warned = False
            return 0
        if not self._login_limit_warned:
            self._login_limit_warned = True
            logger.warning("MB logged in %d times within an hour; pausing logins. Repeated session loss usually "
                           "means another service or person is logged in to the same MB account", len(self._logins))
        return self._logins[0] + LOGIN_WINDOW_SECONDS - now

    def fetch(self, from_dt, to_dt, background=False):
        """Sao kê [from_dt, to_dt]. background=True: lời gọi của luồng làm mới cache (cửa sổ luôn hợp lệ).

        Lỗi nào làm bỏ phiên và chờ lùi: lỗi mạng/timeout/phiên; mọi lỗi khi client chưa từng gọi thành công (đăng nhập
        hỏng, vd sai mật khẩu); và mọi lỗi của luồng nền. MB từ chối riêng một request trực tiếp (MBBankAPIError, vd
        khoảng ngày quá dài) trên phiên đang tốt thì chỉ lời gọi đó lỗi, phiên giữ nguyên cho mọi người.
        """
        if not self._lock.acquire(timeout=self._lock_timeout):
            raise BankSessionBusy("bank session busy, try again later")
        try:
            if self._halted is not None:
                raise BankLoginHalted(self._halted)
            if self._client is None:
                now = self._clock()
                wait = self._retry_at - now
                if wait > 0:
                    raise BankCoolingDown(f"bank login paused for {int(wait) + 1}s after errors")
                wait = self._login_limit_wait(now)
                if wait > 0:
                    raise BankCoolingDown(f"bank login paused for {int(wait) + 1}s: too many logins this hour")
                self._logins.append(now)
                try:
                    self._client = self._factory()
                except Exception as e:
                    if is_login_rejection(e):
                        self._halt(e)
                    else:
                        self._fail()
                    raise
                self.clients_created += 1
            try:
                result = self._client.getTransactionAccountHistory(
                    accountNo=self._account_no(), from_date=from_dt, to_date=to_dt,
                )
            except Exception as e:
                if is_login_rejection(e):
                    self._halt(e)
                elif background or not self._client_ok or not is_request_rejection(e):
                    self._fail()
                raise
            self._client_ok = True
            self._failures = 0
            self._retry_at = 0.0
        finally:
            self._lock.release()
        return list(getattr(result, "transactionHistoryList", None) or [])


class StatementCache:
    """Sao kê `lookback_days` ngày gần nhất (ngày VN), kéo lại mỗi `refresh_seconds` giây bằng MBSession."""

    def __init__(self, session, refresh_seconds=DEFAULT_REFRESH_SECONDS, lookback_days=DEFAULT_LOOKBACK_DAYS,
                 clock=time.time, secrets=()):
        self.session = session
        self.refresh_seconds = refresh_seconds
        self.lookback_days = lookback_days
        self.max_age_seconds = refresh_seconds * STALE_AFTER_REFRESHES
        self._clock = clock
        self._secrets = tuple(secrets)
        self._lock = threading.Lock()
        self._rows = []
        self._covers_from = None  # ngày (VN) đầu tiên cache có sao kê
        self._refreshed_at = None  # epoch giây của lần kéo thành công gần nhất
        self._stop = threading.Event()
        self._thread = None

    def refresh(self):
        """Kéo sao kê một lần. Lỗi được ném ra cho caller (luồng nền chỉ log rồi thử lại)."""
        now = self._clock()
        to_dt = vn_datetime(now)
        from_dt = (to_dt - datetime.timedelta(days=self.lookback_days)).replace(hour=0, minute=0, second=0, microsecond=0)
        rows = self.session.fetch(from_dt, to_dt, background=True)
        with self._lock:
            self._rows = rows
            self._covers_from = from_dt.date()
            self._refreshed_at = now
        return len(rows)

    def rows_for(self, from_dt, to_dt):
        """Các dòng sao kê có ngày giao dịch trong [from_dt, to_dt] (theo ngày VN, giống bộ lọc của MB).

        Trả None khi cache không trả lời được: chưa kéo lần nào, quá cũ, hoặc from_dt cũ hơn phạm vi cache.
        Dòng không đọc được ngày được GIỮ lại (Go tự đối chiếu ngày), không giấu một khoản có thể là tiền thật.
        """
        with self._lock:
            rows, covers_from, refreshed_at = self._rows, self._covers_from, self._refreshed_at
        if refreshed_at is None or self._clock() - refreshed_at > self.max_age_seconds:
            return None
        start, end = from_dt.date(), to_dt.date()
        if start < covers_from:
            return None
        out = []
        for row in rows:
            day = _row_date(row)
            if day is None or start <= day <= end:
                out.append(row)
        return out

    def statement(self, from_dt, to_dt):
        """Sao kê cho cửa sổ hỏi: từ cache nếu được, còn lại gọi thẳng ngân hàng qua phiên dùng chung."""
        rows = self.rows_for(from_dt, to_dt)
        if rows is not None:
            return rows
        return self.session.fetch(from_dt, to_dt)

    def _run(self):
        busy_streak = 0
        while not self._stop.is_set():
            try:
                count = self.refresh()
                busy_streak = 0
                logger.debug("statement cache refreshed: %d rows", count)
            except BankSessionBusy:
                # Phiên bị giữ suốt nhiều lượt: có thể một request MB đang treo. Log thưa để thấy được, không spam.
                busy_streak += 1
                if busy_streak % BUSY_LOG_EVERY == 0:
                    logger.warning("statement cache refresh: bank session busy for %d refreshes in a row "
                                   "(a bank request may be stuck)", busy_streak)
            except (BankCoolingDown, BankLoginHalted):
                busy_streak = 0  # đã log lúc bắt đầu chờ hoặc lúc dừng; không log lại mỗi lượt
            except Exception as e:  # luồng nền không được chết; lần sau thử lại (đăng nhập lại khi hết thời gian lùi)
                busy_streak = 0
                logger.warning("statement cache refresh failed (retry in %ss): %s: %s",
                               self.session.retry_delay(), type(e).__name__, redact(e, self._secrets))
            self._stop.wait(self.refresh_seconds)

    def start(self):
        if self._thread is None:
            self._thread = threading.Thread(target=self._run, name="mb-statement-cache", daemon=True)
            self._thread.start()

    def stop(self):
        self._stop.set()
        if self._thread is not None:
            self._thread.join(timeout=5)
