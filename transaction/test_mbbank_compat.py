"""mbbank_compat: mọi request của mbbank.main đi qua TLS Chrome (curl_cffi), main.wasm tải kèm header trình duyệt;
không làm hỏng import khi thiếu mbbank.main hoặc curl_cffi."""
import socket
import types

import mbbank_compat


class _Resp:
    content = b"wasm-bytes"
    status_code = 200

    def __init__(self):
        self.closed = False

    def raise_for_status(self):
        pass

    def json(self):
        return {"ok": True}

    def close(self):
        self.closed = True


class _FakeCffi:
    def __init__(self):
        self.calls = []
        self.responses = []

    def request(self, method, url, **kwargs):
        self.calls.append({"method": method, "url": url, **kwargs})
        resp = _Resp()
        self.responses.append(resp)
        return resp


def _fake_lib():
    class MBBank:
        proxy = {}
        timeout = None

        def __init__(self):
            self._wasm_cache = None

        def _get_wasm_file(self):
            raise AssertionError("bản gốc không được gọi sau khi vá")

    return types.SimpleNamespace(
        MBBank=MBBank,
        headers_default={"User-Agent": "Mozilla/5.0 test", "Origin": "https://online.mbbank.com.vn"},
        requests=types.SimpleNamespace(get=None, post=None),
    )


def _patched(monkeypatch):
    lib = _fake_lib()
    cffi = _FakeCffi()
    monkeypatch.setattr(mbbank_compat, "_mb_main", lib)
    monkeypatch.setattr(mbbank_compat, "_cffi", cffi)
    mbbank_compat.apply()
    return lib, cffi


def test_import_without_mbbank_main_is_a_no_op():
    # conftest thay mbbank bằng bản giả không có .main: module vẫn import được và apply() không ném.
    assert mbbank_compat._mb_main is None or hasattr(mbbank_compat._mb_main, "MBBank")
    mbbank_compat.apply()


def test_library_requests_go_through_chrome_tls(monkeypatch):
    lib, cffi = _patched(monkeypatch)
    monkeypatch.setattr(socket, "getdefaulttimeout", lambda: 12)

    with lib.requests.post("https://mb/api", headers={"A": "1"}, json={"x": 1}, proxies={}) as r:
        assert r.status_code == 200
        assert r.json() == {"ok": True}

    call = cffi.calls[0]
    assert call["method"] == "POST"
    assert call["impersonate"] == mbbank_compat.IMPERSONATE
    assert call["json"] == {"x": 1}
    assert call["headers"] == {"A": "1"}
    assert call["proxies"] is None  # dict rỗng của thư viện = không proxy
    assert call["timeout"] == 12  # không đặt timeout -> lấy socket default timeout của tiến trình
    assert cffi.responses[0].closed


def test_explicit_timeout_and_fallback(monkeypatch):
    lib, cffi = _patched(monkeypatch)
    monkeypatch.setattr(socket, "getdefaulttimeout", lambda: None)
    lib.requests.get("https://mb/a", timeout=5)
    lib.requests.get("https://mb/b")
    assert cffi.calls[0]["timeout"] == 5
    assert cffi.calls[1]["timeout"] == mbbank_compat.FALLBACK_TIMEOUT_SECONDS


def test_wasm_download_sends_library_headers_and_caches(monkeypatch):
    lib, cffi = _patched(monkeypatch)

    client = lib.MBBank()
    assert client._get_wasm_file() == b"wasm-bytes"
    assert client._get_wasm_file() == b"wasm-bytes"
    assert len(cffi.calls) == 1
    # Header của thư viện vẫn gửi, riêng User-Agent để curl_cffi điền theo bản Chrome đang giả lập.
    assert cffi.calls[0]["headers"] == {"Origin": "https://online.mbbank.com.vn"}
    assert cffi.calls[0]["impersonate"] == mbbank_compat.IMPERSONATE
    assert cffi.calls[0]["timeout"] == mbbank_compat.WASM_TIMEOUT_SECONDS


def test_without_curl_cffi_keeps_library_requests(monkeypatch):
    lib = _fake_lib()
    original = lib.requests
    monkeypatch.setattr(mbbank_compat, "_mb_main", lib)
    monkeypatch.setattr(mbbank_compat, "_cffi", None)
    mbbank_compat.apply()
    assert lib.requests is original


def test_unexpected_library_shape_is_left_alone(monkeypatch):
    lib = types.SimpleNamespace(MBBank=type("MBBank", (), {}))
    monkeypatch.setattr(mbbank_compat, "_mb_main", lib)
    mbbank_compat.apply()
    assert not hasattr(lib.MBBank, "_get_wasm_file")
    assert not hasattr(lib, "requests")


def test_real_mbbank_lib_is_patched():
    """Với mbbank-lib thật (conftest thay bằng bản giả nên phải chạy tiến trình riêng): bump bản thư viện mà mất bản vá
    thì test này đỏ, không chỉ còn một dòng cảnh báo trong log."""
    import subprocess
    import sys

    code = (
        "import importlib.util, sys\n"
        "if importlib.util.find_spec('mbbank') is None or importlib.util.find_spec('curl_cffi') is None: sys.exit(3)\n"
        "import mbbank_compat\n"
        "from mbbank import main as m\n"
        "assert isinstance(m.requests, mbbank_compat.BrowserTLSRequests), type(m.requests)\n"
        "assert m.MBBank._get_wasm_file is mbbank_compat._get_wasm_file\n"
        "assert m.MBBank._mbbank_compat_login_guard\n"
        "a, b = m.MBBank(username='u', password='p'), m.MBBank(username='u', password='p')\n"
        "assert a.retry_times == mbbank_compat.CAPTCHA_RETRIES, a.retry_times\n"
        "assert a.deviceIdCommon == b.deviceIdCommon == mbbank_compat.device_id()\n"
    )
    result = subprocess.run([sys.executable, "-c", code], capture_output=True, text=True, cwd=__file__.rsplit("/", 1)[0])
    if result.returncode == 3:
        import pytest

        pytest.skip("chưa cài mbbank-lib / curl_cffi")
    assert result.returncode == 0, result.stderr


def test_browser_identity_headers_left_to_impersonation(monkeypatch):
    lib, cffi = _patched(monkeypatch)
    lib.requests.post("https://mb/api", headers={"User-Agent": "Chrome/134", "Sec-Ch-Ua": "x", "Authorization": "Basic a"})
    assert cffi.calls[0]["headers"] == {"Authorization": "Basic a"}


class _APIError(Exception):
    """Cùng tên và thuộc tính với mbbank.errors.MBBankAPIError (mbbank_compat nhận diện theo tên)."""

    def __init__(self, code):
        self.code = code
        self.message = "msg " + code
        super().__init__(f"{code} | {self.message}")


_APIError.__name__ = "MBBankAPIError"


def _login_lib(login_codes):
    """mbbank.main giả có _authenticate giống bản 0.3.0: thử lại khi GW283, lỗi khác ném lên."""

    class MBBank:
        proxy = {}
        timeout = None

        def __init__(self, *, username, password, retry_times=30):
            self.retry_times = retry_times
            self.deviceIdCommon = "random-per-client"
            self._wasm_cache = None
            self.logins = 0

        def _get_wasm_file(self):
            raise AssertionError

        def login(self, captcha_text):
            self.logins += 1
            code = login_codes.pop(0) if login_codes else None
            if code:
                raise _APIError(code)

        def _authenticate(self):
            for _ in range(self.retry_times):
                try:
                    return self.login("abc")
                except _APIError as e:
                    if e.code == "GW283":
                        continue
                    raise
            raise RuntimeError("captcha retries exceeded")

    return types.SimpleNamespace(MBBank=MBBank, headers_default={}, requests=types.SimpleNamespace())


def _guarded(monkeypatch, login_codes):
    lib = _login_lib(login_codes)
    monkeypatch.setattr(mbbank_compat, "_mb_main", lib)
    monkeypatch.setattr(mbbank_compat, "_cffi", _FakeCffi())
    mbbank_compat.apply()
    return lib


def test_client_logs_in_once_then_reports_session_lost(monkeypatch):
    lib = _guarded(monkeypatch, [])
    client = lib.MBBank(username="u", password="p")
    client._authenticate()
    try:
        client._authenticate()  # thư viện muốn đăng nhập lại (GW200): không được, để MBSession đếm và chờ lùi
    except mbbank_compat.MBSessionLost:
        pass
    else:
        raise AssertionError("second login on the same client must raise MBSessionLost")
    assert client.logins == 1


def test_wrong_password_is_rejected_without_retry(monkeypatch):
    lib = _guarded(monkeypatch, ["GW18"])
    client = lib.MBBank(username="u", password="p")
    try:
        client._authenticate()
    except mbbank_compat.MBLoginRejected as e:
        assert e.code == "GW18"
    else:
        raise AssertionError("MB rejecting the login must raise MBLoginRejected")
    assert client.logins == 1


def test_captcha_retries_are_capped(monkeypatch):
    lib = _guarded(monkeypatch, ["GW283"] * 10)
    client = lib.MBBank(username="u", password="p")
    try:
        client._authenticate()
    except RuntimeError:
        pass
    assert client.logins == mbbank_compat.CAPTCHA_RETRIES


def test_all_clients_share_one_device_id(monkeypatch):
    monkeypatch.setattr(mbbank_compat, "_device_id", None)
    monkeypatch.setenv("MB_DEVICE_ID", "fixed-device")
    lib = _guarded(monkeypatch, [])
    a, b = lib.MBBank(username="u", password="p"), lib.MBBank(username="u", password="p")
    assert a.deviceIdCommon == b.deviceIdCommon == "fixed-device"


def test_login_guard_is_applied_once(monkeypatch):
    lib = _guarded(monkeypatch, [])
    mbbank_compat.apply()  # gọi lại không bọc chồng: vẫn chỉ một lần đăng nhập rồi MBSessionLost
    client = lib.MBBank(username="u", password="p")
    client._authenticate()
    assert client.logins == 1
