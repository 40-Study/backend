"""Một phiên MB Bank dùng chung và cache sao kê cho service giao dịch.

Vì sao: trước đây MỖI lần backend Go hỏi một mã thanh toán, grpc_server tạo client MB mới và đăng nhập lại từ đầu,
nên mỗi lần kiểm tra chậm vài giây và dễ bị ngân hàng giới hạn/captcha. Giờ:
  - MBSession giữ MỘT client đã đăng nhập, chỉ tạo lại (đăng nhập lại) khi lần gọi trước lỗi (phiên hết hạn, mạng).
  - StatementCache kéo sao kê N ngày gần nhất mỗi 15-30 giây ở một luồng nền; CheckTransaction/GetTransactions đọc
    từ cache thay vì gọi ngân hàng. Cache cũ quá hạn (luồng nền đang lỗi) hoặc cửa sổ hỏi cũ hơn phạm vi cache thì
    trả None để caller gọi thẳng ngân hàng qua đúng phiên dùng chung, không bao giờ trả "không thấy" từ dữ liệu cũ.

Cả hai an toàn khi nhiều luồng gRPC gọi cùng lúc: MBSession khoá quanh client (client mbbank không thread-safe),
StatementCache thay cả danh sách dưới khoá nên người đọc luôn thấy một bản sao kê trọn vẹn.

Không bao giờ ghi tên đăng nhập/mật khẩu ra log: mọi chuỗi lỗi đi qua redact() trước khi log hoặc trả về Go.
"""
import datetime
import logging
import threading
import time

logger = logging.getLogger(__name__)

DEFAULT_REFRESH_SECONDS = 20
MIN_REFRESH_SECONDS = 5
DEFAULT_LOOKBACK_DAYS = 3
# Cache coi là còn dùng được khi lần kéo thành công gần nhất cách hiện tại không quá chừng này lần chu kỳ.
STALE_AFTER_REFRESHES = 3

_MB_DATE_FORMATS = ("%d/%m/%Y %H:%M:%S", "%d/%m/%Y")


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

    factory tạo client mới (đăng nhập); account_no là hàm trả số tài khoản lúc gọi. Lần gọi lỗi thì bỏ client để lần
    sau đăng nhập lại, còn lại giữ nguyên phiên.
    """

    def __init__(self, factory, account_no):
        self._factory = factory
        self._account_no = account_no
        self._client = None
        self._lock = threading.Lock()
        self.logins = 0

    def fetch(self, from_dt, to_dt):
        with self._lock:
            if self._client is None:
                self._client = self._factory()
                self.logins += 1
            try:
                result = self._client.getTransactionAccountHistory(
                    accountNo=self._account_no(), from_date=from_dt, to_date=to_dt,
                )
            except Exception:
                self._client = None
                raise
        return list(getattr(result, "transactionHistoryList", None) or [])


class StatementCache:
    """Sao kê `lookback_days` ngày gần nhất, kéo lại mỗi `refresh_seconds` giây bằng MBSession."""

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
        self._covers_from = None  # ngày đầu tiên cache có sao kê
        self._refreshed_at = None  # epoch giây của lần kéo thành công gần nhất
        self._stop = threading.Event()
        self._thread = None

    def refresh(self):
        """Kéo sao kê một lần. Lỗi được ném ra cho caller (luồng nền chỉ log rồi thử lại)."""
        now = self._clock()
        to_dt = datetime.datetime.fromtimestamp(now)
        from_dt = (to_dt - datetime.timedelta(days=self.lookback_days)).replace(hour=0, minute=0, second=0, microsecond=0)
        rows = self.session.fetch(from_dt, to_dt)
        with self._lock:
            self._rows = rows
            self._covers_from = from_dt.date()
            self._refreshed_at = now
        return len(rows)

    def rows_for(self, from_dt, to_dt):
        """Các dòng sao kê có ngày giao dịch trong [from_dt, to_dt] (theo ngày, giống bộ lọc của MB).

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
        while not self._stop.is_set():
            try:
                count = self.refresh()
                logger.debug("statement cache refreshed: %d rows", count)
            except Exception as e:  # luồng nền không được chết; lần sau thử lại (đăng nhập lại nếu cần)
                logger.warning("statement cache refresh failed: %s: %s", type(e).__name__, redact(e, self._secrets))
            self._stop.wait(self.refresh_seconds)

    def start(self):
        if self._thread is None:
            self._thread = threading.Thread(target=self._run, name="mb-statement-cache", daemon=True)
            self._thread.start()

    def stop(self):
        self._stop.set()
        if self._thread is not None:
            self._thread.join(timeout=5)
