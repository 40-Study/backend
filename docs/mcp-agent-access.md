# Kết nối AI agent qua MCP

Người dùng (học sinh, phụ huynh, giáo viên) nối trợ lý AI của chính mình (Claude, ChatGPT, Cursor, VS Code...) với
nền tảng qua [Model Context Protocol](https://modelcontextprotocol.io). AI chỉ **đọc** dữ liệu trong phạm vi được cho
phép; mọi tool dùng lại `AIPlatformToolService` (cùng kiểm quyền với trợ lý AI trên web).

## Endpoint

| Đường dẫn | Mô tả |
|---|---|
| `POST /api/mcp` | Máy chủ MCP, Streamable HTTP không giữ phiên, phản hồi `application/json`. `GET`/`DELETE` trả 405. |
| `GET /.well-known/oauth-protected-resource[/api/mcp]` | Protected Resource Metadata (RFC 9728). |
| `GET /.well-known/oauth-authorization-server` | Authorization Server Metadata (RFC 8414). |
| `POST /api/oauth/register` | Dynamic Client Registration (RFC 7591), chỉ client công khai. |
| `POST /api/oauth/token` | `authorization_code` (PKCE S256 bắt buộc) và `refresh_token`. |
| `POST /api/oauth/revoke` | Thu hồi token (RFC 7009). |
| `GET /api/oauth/authorize/info`, `POST /api/oauth/authorize/decision` | API của trang đồng ý web `/oauth/authorize` (cần đăng nhập). |
| `/api/me/mcp/*` | Trang Cài đặt > Kết nối AI: `config`, `tokens` (tạo/liệt kê/thu hồi/`revoke-all`), `apps` (ứng dụng OAuth), `…/:id/calls` (nhật ký). |

Cấu hình: `MCP_PUBLIC_URL` = gốc URL công khai của backend (prod `https://api.fortex.ai.vn`), là issuer OAuth và tiền tố
của `/api/mcp`. Rỗng thì suy từ request (chỉ dùng khi dev); ở production (`ENVIRONMENT=prod|production`) mà rỗng thì máy chủ
MCP và OAuth **không được bật** (log cảnh báo), tránh issuer đi theo header Host. Trang đồng ý nằm ở `FRONTEND_URL/oauth/authorize`.

## Hai cách kết nối

1. **Ứng dụng Claude / ChatGPT (OAuth)**: dán `https://api.fortex.ai.vn/api/mcp` làm connector tuỳ chỉnh. Ứng dụng nhận 401
   kèm `WWW-Authenticate: Bearer resource_metadata=…`, tự đăng ký, đưa người dùng tới trang đồng ý, đổi mã lấy token.
2. **Token cá nhân** (Claude Code, Cursor, VS Code): tạo ở Cài đặt > Kết nối AI, dán vào header `Authorization: Bearer fxm_…`.

## Phân quyền

Một lời gọi tool chỉ chạy khi đủ **cả bốn** lớp:

1. Token hợp lệ: tồn tại, chưa thu hồi, chưa hết hạn; chủ tài khoản còn hoạt động (không khoá, không tự xoá) và **còn giữ vai
   trò** gắn với token. Kiểm ở mọi request, không cache, nên thu hồi có hiệu lực ngay.
2. Vai trò của token được gọi tool đó theo hợp đồng tool nền tảng (`aiPlatformTools[].roles`).
3. Token có phạm vi tương ứng (`mcpToolScopes` trong `internal/service/mcp_scopes.go`).
4. Service nghiệp vụ kiểm như trên web: con đã liên kết và con cho phép xem điểm/chuyên cần/học phí, đã ghi danh, lớp mình
   phụ trách...

Phạm vi (đều chỉ đọc): `courses:read` (mọi vai trò), `learning:read` (học sinh), `children:read` (phụ huynh),
`teaching:read` (giáo viên), `tuition:read` (học sinh, phụ huynh; nhạy cảm), `finance:read` (giáo viên; nhạy cảm).
Phạm vi chỉ **thu hẹp** quyền, không bao giờ vượt quyền của chính tài khoản. ADMIN và vai trò tổ chức không tạo được token.
Danh tính luôn lấy từ token, không từ tham số agent gửi.

## Token

- Token cá nhân: `fxm_` + 32 byte ngẫu nhiên (base64url); DB chỉ lưu SHA-256, bản rõ hiện một lần. Thời hạn 7/30/90/365
  ngày (không có vĩnh viễn), tối đa 10 token đang hoạt động mỗi người.
- OAuth: mã 60 giây một lần dùng (Redis); token truy cập `fxm_` 1 giờ gắn với grant; refresh token `fxr_` 30 ngày, xoay vòng
  một lần dùng; grant tối đa 90 ngày. Gửi lại mã hoặc refresh token đã dùng thì thu hồi cả grant.
- Trang đồng ý chỉ cho **thu hẹp**: ứng dụng xin phạm vi cụ thể thì chỉ chọn trong số đó; không xin gì thì mọi phạm vi của vai
  trò (chọn sẵn phạm vi không nhạy cảm). Vai trò trang đã hiện phải trùng vai trò đang hoạt động lúc bấm Cho phép.
- Trang `/oauth/*` gửi `X-Frame-Options: DENY` và `frame-ancestors 'none'`, và không vẽ nút khi bị nhúng khung (chống clickjacking).
  `POST /api/oauth/authorize/decision` đi qua `SameOriginRequired` (chống CSRF với cookie SameSite=None).
- Tối đa 20 ứng dụng OAuth đang kết nối mỗi người (vượt thì ngắt ứng dụng cũ nhất); token truy cập OAuth hết hạn bị xoá khi refresh.
- Redirect URI phải khớp chính xác URI đã đăng ký: https, http loopback, hoặc scheme riêng của ứng dụng (`cursor://`).

## An toàn vận hành

- Giới hạn: 300 request/phút/IP và 120 lời gọi/phút/token ở `/api/mcp`; đăng ký client 20/giờ/IP; token 60/phút/IP; tạo token 20/giờ/người.
- Nhật ký `mcp_tool_call_logs`: tên tool, ok/mã lỗi, thời điểm; **không** lưu tham số hay dữ liệu trả về; giữ 90 ngày.
- `search_courses` với `for_child_id` cần thêm `children:read` (kết quả có tên, tuổi, khoá đang học của con).
- Tool khai báo `readOnlyHint: true`, `destructiveHint: false`. Lỗi nghiệp vụ trả `isError: true` với câu tiếng Việt an toàn.
- Lỗi OAuth và JSON-RPC giữ đúng hình dạng chuẩn (`middleware.KeepErrorBody`).

Bảng: `mcp_oauth_clients`, `mcp_oauth_grants`, `mcp_access_tokens`, `mcp_tool_call_logs` (AutoMigrate).
