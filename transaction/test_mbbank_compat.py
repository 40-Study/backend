"""mbbank_compat: vá _get_wasm_file để tải main.wasm kèm header trình duyệt; không làm hỏng import khi thiếu mbbank.main."""
import types

import mbbank_compat


class _Resp:
    content = b"wasm-bytes"

    def raise_for_status(self):
        pass


def _fake_lib():
    class MBBank:
        proxy = None
        timeout = None

        def __init__(self):
            self._wasm_cache = None

        def _get_wasm_file(self):
            raise AssertionError("bản gốc không được gọi sau khi vá")

    return types.SimpleNamespace(MBBank=MBBank, headers_default={"User-Agent": "Mozilla/5.0 test"})


def test_import_without_mbbank_main_is_a_no_op():
    # conftest thay mbbank bằng bản giả không có .main: module vẫn import được và apply() không ném.
    assert mbbank_compat._mb_main is None or hasattr(mbbank_compat._mb_main, "MBBank")
    mbbank_compat.apply()


def test_patched_download_sends_browser_headers_and_caches(monkeypatch):
    lib = _fake_lib()
    monkeypatch.setattr(mbbank_compat, "_mb_main", lib)
    calls = []

    def fake_get(url, headers=None, proxies=None, timeout=None):
        calls.append({"url": url, "headers": headers, "timeout": timeout})
        return _Resp()

    monkeypatch.setattr(mbbank_compat.requests, "get", fake_get)
    mbbank_compat.apply()

    client = lib.MBBank()
    assert client._get_wasm_file() == b"wasm-bytes"
    assert client._get_wasm_file() == b"wasm-bytes"
    assert len(calls) == 1
    assert calls[0]["headers"]["User-Agent"].startswith("Mozilla")
    assert calls[0]["timeout"] == mbbank_compat.WASM_TIMEOUT_SECONDS


def test_unexpected_library_shape_is_left_alone(monkeypatch):
    lib = types.SimpleNamespace(MBBank=type("MBBank", (), {}))
    monkeypatch.setattr(mbbank_compat, "_mb_main", lib)
    mbbank_compat.apply()
    assert not hasattr(lib.MBBank, "_get_wasm_file")
