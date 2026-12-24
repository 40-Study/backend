"""Vá mbbank-lib trước khi dùng: import module này trước khi tạo mbbank.MBBank.

Tường lửa (Akamai) của online.mbbank.com.vn nhận diện client theo dấu vân tay TLS/HTTP, không chỉ theo header. Mọi
request của python-requests bị giữ tới khi hết giờ, kể cả khi đã gửi đủ header trình duyệt (đo 2026-12-23 trên
getCaptchaImage: requests + headers_default -> ReadTimeout 25 s; curl_cffi giả TLS Chrome -> 200 trong 0.4 s). Nên dịch
vụ không đăng nhập được, mọi lần đối chiếu trả "error" và web chỉ báo "ngân hàng đang gặp sự cố".

mbbank-lib (0.3.0) gọi thẳng requests.get / requests.post ở module mbbank.main. Ở đây thay `requests` của module đó bằng
một lớp mỏng gửi qua curl_cffi với impersonate Chrome, giữ cùng chữ ký (headers, json, proxies, timeout) và cho dùng
được trong `with ... as r` như thư viện đang viết. Đồng thời _get_wasm_file tải main.wasm kèm headers_default và có
timeout (bản gốc không gửi header, không timeout).

Chặn đăng nhập lặp (MB khoá tài khoản khi bị đăng nhập dồn dập hoặc sai mật khẩu nhiều lần):
  - Mỗi client chỉ đăng nhập MỘT lần. Thư viện tự đăng nhập lại không giới hạn khi phiên hết hạn hay bị nơi khác đá
    (GW200), vòng đó thoát khỏi mọi bộ đếm. Ở đây lần đăng nhập thứ hai ném MBSessionLost, để MBSession bỏ client,
    chờ lùi và đếm lần đăng nhập.
  - doLogin bị từ chối mà không phải do sai captcha (sai mật khẩu, tài khoản khoá, chưa kích hoạt...) ném
    MBLoginRejected, để MBSession dừng hẳn thay vì thử lại (mỗi lần thử là thêm một lần sai MB đếm).
  - Mỗi lần đăng nhập thử captcha tối đa CAPTCHA_RETRIES lần (thư viện mặc định 30 lần doLogin liền nhau).
  - Mọi client của tiến trình dùng chung một deviceIdCommon (MB_DEVICE_ID hoặc tạo một lần), thay vì mỗi lần đăng
    nhập lại là một "thiết bị lạ" với MB.
"""

import logging
import os
import socket
import time

try:
    from curl_cffi import requests as _cffi
except ImportError:  # chưa cài curl_cffi (test dùng bản giả): giữ requests gốc, ghi cảnh báo lúc apply().
    _cffi = None

try:
    from mbbank import main as _mb_main
except ImportError:  # mbbank-lib chưa cài hoặc bị thay bằng bản giả (test): không có gì để vá.
    _mb_main = None

logger = logging.getLogger(__name__)

# Dấu vân tay trình duyệt mà curl_cffi giả lập; "chrome" = bản Chrome mới nhất mà curl_cffi hỗ trợ.
IMPERSONATE = "chrome"
# Thư viện mặc định không timeout cho file này; đủ rộng cho ~2.5 MB trên mạng chậm.
WASM_TIMEOUT_SECONDS = 60
# Header nói bản trình duyệt: bỏ của thư viện (Chrome 134 cố định) để curl_cffi điền đúng bản đang giả lập, tránh
# User-Agent lệch với dấu vân tay TLS (tường lửa có thể coi là bot).
BROWSER_IDENTITY_HEADERS = frozenset({"user-agent", "sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform"})
# Mã lỗi doLogin khi sai captcha: thư viện tự thử lại với captcha mới, không phải đăng nhập bị từ chối.
CAPTCHA_ERROR_CODE = "GW283"
# Số lần thử captcha trong một lần đăng nhập (mỗi lần là một request doLogin).
CAPTCHA_RETRIES = 3
# Timeout khi người gọi không đặt và tiến trình chưa có socket default timeout (statement_cache đặt giá trị này).
FALLBACK_TIMEOUT_SECONDS = 30


def _default_timeout():
    return socket.getdefaulttimeout() or FALLBACK_TIMEOUT_SECONDS


class _Response:
    """Bọc response của curl_cffi để dùng được như context manager (mbbank viết `with requests.post(...) as r`)."""

    def __init__(self, resp):
        self._resp = resp

    def __getattr__(self, name):
        return getattr(self._resp, name)

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        close = getattr(self._resp, "close", None)
        if close is not None:
            close()
        return False


class BrowserTLSRequests:
    """Thay cho module requests trong mbbank.main: cùng get/post, gửi bằng TLS của Chrome."""

    def __init__(self, backend):
        self._backend = backend

    def _call(self, method, url, *, headers=None, proxies=None, timeout=None, **kwargs):
        if headers:
            headers = {k: v for k, v in headers.items() if k.lower() not in BROWSER_IDENTITY_HEADERS}
        return _Response(
            self._backend.request(
                method,
                url,
                impersonate=IMPERSONATE,
                headers=headers,
                proxies=proxies or None,
                timeout=timeout if timeout is not None else _default_timeout(),
                **kwargs,
            )
        )

    def get(self, url, **kwargs):
        return self._call("GET", url, **kwargs)

    def post(self, url, **kwargs):
        return self._call("POST", url, **kwargs)


class MBLoginRejected(Exception):
    """MB trả lời doLogin nhưng từ chối (không phải do captcha). Thử lại chỉ làm MB đếm thêm một lần sai."""

    def __init__(self, code, message):
        self.code = code
        super().__init__(f"MB rejected the login ({code}): {message}")


class MBSessionLost(Exception):
    """Client đã đăng nhập mà thư viện cần đăng nhập lại: phiên MB hết hạn hoặc nơi khác đăng nhập cùng tài khoản."""


_device_id = None


def device_id():
    """deviceIdCommon dùng chung cho cả tiến trình: MB_DEVICE_ID nếu đặt, không thì tạo một lần theo mẫu của thư viện."""
    global _device_id
    if _device_id is None:
        _device_id = os.getenv("MB_DEVICE_ID", "").strip() or f"abi2jojr-mbib-0000-0000-{time.strftime('%Y%m%d%H%M')}00"
    return _device_id


def _wrap_init(original):
    def __init__(self, *args, **kwargs):
        kwargs.setdefault("retry_times", CAPTCHA_RETRIES)
        original(self, *args, **kwargs)
        self.deviceIdCommon = device_id()

    return __init__


def _wrap_authenticate(original):
    def _authenticate(self):
        if getattr(self, "_compat_login_started", False):
            raise MBSessionLost("MB session ended (expired, or the same account logged in elsewhere); "
                                "this client will not log in again")
        self._compat_login_started = True
        return original(self)

    return _authenticate


def _wrap_login(original):
    def login(self, captcha_text):
        try:
            return original(self, captcha_text)
        except Exception as e:
            code = getattr(e, "code", None)
            if type(e).__name__ == "MBBankAPIError" and code != CAPTCHA_ERROR_CODE:
                raise MBLoginRejected(code, getattr(e, "message", "")) from e
            raise

    return login


def _get_wasm_file(self):
    if self._wasm_cache is not None:
        return self._wasm_cache
    r = _mb_main.requests.get(
        "https://online.mbbank.com.vn/assets/wasm/main.wasm",
        headers=_mb_main.headers_default,
        proxies=self.proxy,
        timeout=self.timeout or WASM_TIMEOUT_SECONDS,
    )
    r.raise_for_status()
    self._wasm_cache = r.content
    return self._wasm_cache


def apply():
    """Đổi HTTP của mbbank.main sang TLS Chrome và vá _get_wasm_file; bản thư viện khác cấu trúc thì để nguyên, ghi cảnh báo."""
    if _mb_main is None:
        logger.warning("mbbank_compat: không import được mbbank.main, không vá")
        return
    if _cffi is None:
        logger.warning("mbbank_compat: thiếu curl_cffi, MB Bank sẽ chặn request của python-requests")
    elif hasattr(_mb_main, "requests"):
        _mb_main.requests = BrowserTLSRequests(_cffi)
    else:
        logger.warning("mbbank_compat: mbbank.main không còn dùng requests, không đổi sang TLS Chrome")
    cls = getattr(_mb_main, "MBBank", None)
    if cls is None or not hasattr(cls, "_get_wasm_file") or not hasattr(_mb_main, "headers_default"):
        logger.warning("mbbank_compat: mbbank-lib khác cấu trúc mong đợi, không vá _get_wasm_file")
        return
    cls._get_wasm_file = _get_wasm_file
    if getattr(cls, "_mbbank_compat_login_guard", False):
        return
    if not all(hasattr(cls, name) for name in ("__init__", "_authenticate", "login")):
        logger.warning("mbbank_compat: mbbank-lib khác cấu trúc mong đợi, không chặn được đăng nhập lặp")
        return
    cls.__init__ = _wrap_init(cls.__init__)
    cls._authenticate = _wrap_authenticate(cls._authenticate)
    cls.login = _wrap_login(cls.login)
    cls._mbbank_compat_login_guard = True


apply()
