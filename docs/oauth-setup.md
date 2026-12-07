# Cài đặt đăng nhập OAuth (Google, Facebook, GitHub)

Backend chỉ bật provider nào có ĐỦ ba biến: client ID, client secret và redirect URL. Thiếu một biến thì provider bị
tắt và log khởi động ghi `Warning: OAuth <provider> disabled, missing <TÊN_BIẾN>` (chỉ tên biến, không ghi giá trị).
Web hỏi `GET /api/auth/oauth/providers` để biết provider nào bật và chỉ cho bấm nút của provider đó.

## Callback URL cần đăng ký

Callback luôn có dạng `<BACKEND_PUBLIC_URL>/api/auth/oauth/<provider>/callback`, ví dụ local `http://localhost:5001`:

| Provider | Nơi tạo app | Callback (local) | Biến môi trường |
|---|---|---|---|
| Google | Google Cloud Console → APIs & Services → Credentials → OAuth client ID (Web application) | `http://localhost:5001/api/auth/oauth/google/callback` | `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REDIRECT_URL` |
| Facebook | developers.facebook.com → My Apps → Facebook Login → Settings → Valid OAuth Redirect URIs | `http://localhost:5001/api/auth/oauth/facebook/callback` | `FACEBOOK_CLIENT_ID`, `FACEBOOK_CLIENT_SECRET`, `FACEBOOK_REDIRECT_URL` |
| GitHub | github.com → Settings → Developer settings → OAuth Apps | `http://localhost:5001/api/auth/oauth/github/callback` | `GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET`, `GITHUB_REDIRECT_URL` |

- `*_REDIRECT_URL` phải trùng ký tự với callback đã đăng ký ở provider (cả `http`/`https`, cổng, không có `/` cuối).
- Trên server thật, thay `http://localhost:5001` bằng domain public của backend (https). Google và Facebook không nhận
  `http` trừ `localhost`.
- Scope dùng: Google `openid email profile`; Facebook `email,public_profile`; GitHub `user:email`.
- `FRONTEND_URL` phải đúng domain web: sau khi đăng nhập, backend chuyển về `<FRONTEND_URL>/oauth/callback`.
- App mobile: deep link nằm trong `MOBILE_OAUTH_REDIRECT_URIS` (xem `.env.example`); không cần đăng ký thêm ở provider
  vì provider vẫn gọi về callback của backend.

## Kiểm tra sau khi điền

1. Khởi động lại backend, xem log không còn dòng `OAuth ... disabled`.
2. `curl <BACKEND>/api/auth/oauth/providers` trả tên provider vừa bật.
3. `curl -s -o /dev/null -w '%{redirect_url}' <BACKEND>/api/auth/oauth/google` phải chuyển tới trang đăng nhập của
   Google, không phải `/login?error=unsupported+oauth+provider`.
4. Đăng nhập thử trên web; tài khoản mới được tạo với email đã xác minh từ provider.

Không commit secret: điền vào `.env` (đã nằm trong `.gitignore`) hoặc biến môi trường của server.
