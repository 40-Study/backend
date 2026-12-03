package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Actor token: danh tính + vai trò đã xác thực của người đang chat, Go cấp khi mở run và Go kiểm lại khi harness gọi
// ngược tool. Dạng: v1.<b64url(json{uid,role,exp,rid})>.<hex(hmac_sha256(secret, "ai-actor." + <phần giữa>))>.
// Token chỉ nằm trong bundle của run; không bao giờ vào prompt, log hay câu trả lời.

const (
	aiActorTokenVersion = "v1"
	aiActorTokenPrefix  = "ai-actor."
	// aiActorTokenGrace: cộng thêm vào timeout của run để tool gọi sát giờ chót vẫn hợp lệ.
	aiActorTokenGrace = 60 * time.Second
)

// ErrAIActorToken: token thiếu, sai định dạng, sai chữ ký, sai vai trò hoặc hết hạn (không phân biệt với người gọi).
var ErrAIActorToken = errors.New("invalid ai actor token")

// AIActor: người dùng mà một lời gọi tool đang thay mặt.
type AIActor struct {
	UserID uuid.UUID
	Role   string // STUDENT | TEACHER | PARENT | ADMIN
	RunID  string
}

func (a AIActor) IsAdmin() bool { return a.Role == "ADMIN" }

type aiActorClaims struct {
	UID  string `json:"uid"`
	Role string `json:"role"`
	Exp  int64  `json:"exp"`
	RID  string `json:"rid"`
}

func aiActorRoleValid(role string) bool {
	switch role {
	case "STUDENT", "TEACHER", "PARENT", "ADMIN":
		return true
	}
	return false
}

func aiActorSignature(secret, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(aiActorTokenPrefix + payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// MintAIActorToken cấp token hết hạn sau runTimeout + 60 s. Bí mật trống hoặc vai trò lạ -> "" (run không có tool nền tảng).
func MintAIActorToken(secret string, userID uuid.UUID, role, runID string, runTimeout time.Duration, now time.Time) string {
	if secret == "" || userID == uuid.Nil || !aiActorRoleValid(role) {
		return ""
	}
	raw, err := json.Marshal(aiActorClaims{UID: userID.String(), Role: role, Exp: now.Add(runTimeout + aiActorTokenGrace).Unix(), RID: runID})
	if err != nil {
		return ""
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return aiActorTokenVersion + "." + payload + "." + aiActorSignature(secret, payload)
}

// VerifyAIActorToken kiểm chữ ký TRƯỚC khi đọc nội dung, rồi kiểm hạn và vai trò.
func VerifyAIActorToken(secret, token string, now time.Time) (AIActor, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if secret == "" || len(parts) != 3 || parts[0] != aiActorTokenVersion || parts[1] == "" {
		return AIActor{}, ErrAIActorToken
	}
	if !hmac.Equal([]byte(aiActorSignature(secret, parts[1])), []byte(parts[2])) {
		return AIActor{}, ErrAIActorToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return AIActor{}, ErrAIActorToken
	}
	var claims aiActorClaims
	if json.Unmarshal(raw, &claims) != nil {
		return AIActor{}, ErrAIActorToken
	}
	uid, err := uuid.Parse(claims.UID)
	if err != nil || uid == uuid.Nil || !aiActorRoleValid(claims.Role) || now.Unix() >= claims.Exp {
		return AIActor{}, ErrAIActorToken
	}
	return AIActor{UserID: uid, Role: claims.Role, RunID: claims.RID}, nil
}
