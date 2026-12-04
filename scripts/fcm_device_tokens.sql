-- Bảng device_tokens cho push notification (FCM). Cùng schema AutoMigrate tạo từ model.DeviceToken
-- (internal/model/device_token.go). Dùng cho DB chạy với SKIP_DB_MIGRATE=true: người phụ trách DB chạy file này một lần.
-- Chạy lại không đổi gì.
CREATE TABLE IF NOT EXISTS device_tokens (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid        NOT NULL,
    token        text        NOT NULL,
    platform     varchar(16) NOT NULL,
    last_seen_at timestamptz NOT NULL,
    created_at   timestamptz,
    updated_at   timestamptz,
    CONSTRAINT fk_device_tokens_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_device_tokens_token ON device_tokens (token);
CREATE INDEX IF NOT EXISTS idx_device_tokens_user_id ON device_tokens (user_id);
