"""Vá mbbank-lib trước khi dùng: import module này trước khi tạo mbbank.MBBank.

mbbank-lib (0.3.0) tải https://online.mbbank.com.vn/assets/wasm/main.wasm (bước mã hoá body lúc đăng nhập) bằng
requests.get KHÔNG kèm headers_default, tức User-Agent "python-requests/x.y". Tường lửa (Akamai) phía MB giữ kết nối
của User-Agent không phải trình duyệt cho tới khi hết giờ, nên mọi lần đăng nhập ReadTimeout và dịch vụ không bao giờ
đọc được sao kê (đo 2026-12-06: không header -> ReadTimeout 20 s; với headers_default -> 200 trong ~1 s). Các request
khác của thư viện đã gửi headers_default, chỉ hàm này thiếu.
"""

import logging

import requests

try:
    from mbbank import main as _mb_main
except ImportError:  # mbbank-lib chưa cài hoặc bị thay bằng bản giả (test): không có gì để vá.
    _mb_main = None

logger = logging.getLogger(__name__)

# Thư viện mặc định không timeout cho file này; đủ rộng cho ~2.5 MB trên mạng chậm.
WASM_TIMEOUT_SECONDS = 60


def _get_wasm_file(self):
    if self._wasm_cache is not None:
        return self._wasm_cache
    r = requests.get(
        "https://online.mbbank.com.vn/assets/wasm/main.wasm",
        headers=_mb_main.headers_default,
        proxies=self.proxy,
        timeout=self.timeout or WASM_TIMEOUT_SECONDS,
    )
    r.raise_for_status()
    self._wasm_cache = r.content
    return self._wasm_cache


def apply():
    """Thay MBBank._get_wasm_file nếu thư viện còn có hàm này (bản mới đổi cấu trúc thì để nguyên, ghi cảnh báo)."""
    if _mb_main is None:
        logger.warning("mbbank_compat: không import được mbbank.main, không vá _get_wasm_file")
        return
    cls = getattr(_mb_main, "MBBank", None)
    if cls is None or not hasattr(cls, "_get_wasm_file") or not hasattr(_mb_main, "headers_default"):
        logger.warning("mbbank_compat: mbbank-lib khác cấu trúc mong đợi, không vá _get_wasm_file")
        return
    cls._get_wasm_file = _get_wasm_file


apply()
