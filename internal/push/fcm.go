package push

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/messaging"
	"google.golang.org/api/option"
)

// AndroidChannelID: kênh thông báo Android mà app mobile tạo sẵn (độ ưu tiên cao để hiện banner).
const AndroidChannelID = "fortex_default"

// fcmMulticastLimit: số token tối đa trong một lần SendEachForMulticast.
const fcmMulticastLimit = 500

// ErrNoCredentials: không cấu hình service account, push bị tắt.
var ErrNoCredentials = errors.New("push: chưa cấu hình FIREBASE_CREDENTIALS_FILE hoặc FIREBASE_CREDENTIALS_JSON")

// FCMSender gửi qua Firebase Admin SDK.
type FCMSender struct {
	client *messaging.Client
}

// NewFCMSender tạo sender từ service account: credentialsJSON (nội dung) được ưu tiên, sau đó tới credentialsFile.
// Cả hai rỗng thì trả ErrNoCredentials.
func NewFCMSender(ctx context.Context, credentialsFile, credentialsJSON string) (*FCMSender, error) {
	var raw []byte
	switch {
	case strings.TrimSpace(credentialsJSON) != "":
		raw = []byte(credentialsJSON)
	case strings.TrimSpace(credentialsFile) != "":
		b, err := os.ReadFile(strings.TrimSpace(credentialsFile))
		if err != nil {
			return nil, fmt.Errorf("push: đọc file service account: %w", err)
		}
		raw = b
	default:
		return nil, ErrNoCredentials
	}
	app, err := firebase.NewApp(ctx, nil, option.WithCredentialsJSON(raw))
	if err != nil {
		return nil, fmt.Errorf("push: khởi tạo Firebase: %w", err)
	}
	client, err := app.Messaging(ctx)
	if err != nil {
		return nil, fmt.Errorf("push: khởi tạo FCM: %w", err)
	}
	return &FCMSender{client: client}, nil
}

func (f *FCMSender) Send(ctx context.Context, tokens []string, msg Message) ([]string, error) {
	var invalid []string
	var firstErr error
	for start := 0; start < len(tokens); start += fcmMulticastLimit {
		end := min(start+fcmMulticastLimit, len(tokens))
		batch := tokens[start:end]
		resp, err := f.client.SendEachForMulticast(ctx, buildMulticast(batch, msg))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for i, r := range resp.Responses {
			if r.Success || r.Error == nil {
				continue
			}
			if isTokenGone(r.Error) {
				invalid = append(invalid, batch[i])
			} else if firstErr == nil {
				firstErr = r.Error
			}
		}
	}
	return invalid, firstErr
}

// isTokenGone: token không còn dùng được, nên xoá (gỡ app, token hết hạn, token sai định dạng/khác project).
func isTokenGone(err error) bool {
	return messaging.IsUnregistered(err) || messaging.IsInvalidArgument(err) || messaging.IsSenderIDMismatch(err)
}

func buildMulticast(tokens []string, msg Message) *messaging.MulticastMessage {
	return &messaging.MulticastMessage{
		Tokens: tokens,
		Notification: &messaging.Notification{
			Title: msg.Title,
			Body:  msg.Body,
		},
		Data: msg.Data,
		Android: &messaging.AndroidConfig{
			Priority: "high",
			Notification: &messaging.AndroidNotification{
				ChannelID: AndroidChannelID,
				Sound:     "default",
			},
		},
		APNS: &messaging.APNSConfig{
			Payload: &messaging.APNSPayload{
				Aps: &messaging.Aps{Sound: "default"},
			},
		},
		Webpush: &messaging.WebpushConfig{
			Notification: &messaging.WebpushNotification{
				Title: msg.Title,
				Body:  msg.Body,
			},
		},
	}
}
