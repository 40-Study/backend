package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	livekit "github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"study.com/v1/internal/config"
)

// ErrEgressNotConfigured: chưa bật LIVEKIT_EGRESS_ENABLED hoặc thiếu cấu hình LiveKit/MinIO cho Egress. Handler trả 503
// RECORDING_UNAVAILABLE.
var ErrEgressNotConfigured = errors.New("livekit egress is not configured")

// EgressSnapshot: trạng thái một egress đã quy về kiểu của mình, để service ghi hình và test không phụ thuộc kiểu
// protobuf của LiveKit (seam theo library-third-party-decoupling).
type EgressSnapshot struct {
	EgressID string
	// Done: egress đã kết thúc (COMPLETE/FAILED/ABORTED/LIMIT_REACHED). Failed chỉ có nghĩa khi Done.
	Done      bool
	Failed    bool
	Active    bool // ACTIVE (đang ghi thật), khác STARTING
	EndedAt   *time.Time
	Duration  *int // giây, theo FileInfo.Duration
	ErrorText string
}

// EgressClient: phần Egress API mà ghi hình cần. Bản thật là livekitEgressClient; test dùng fake.
type EgressClient interface {
	// StartRoomCompositeMP4 ghi toàn phòng ra một file MP4 tại objectKey trong bucket ghi hình.
	StartRoomCompositeMP4(ctx context.Context, roomName, objectKey string) (*EgressSnapshot, error)
	Stop(ctx context.Context, egressID string) (*EgressSnapshot, error)
	Get(ctx context.Context, egressID string) (*EgressSnapshot, error)
}

// livekitEgressClient gọi LiveKit Egress qua server-sdk-go; S3Upload trỏ vào MinIO hiện có (force path style vì MinIO
// không dùng virtual-host bucket).
type livekitEgressClient struct {
	client *lksdk.EgressClient
	s3     *livekit.S3Upload
}

// NewEgressClient trả nil + ErrEgressNotConfigured khi Egress chưa bật hoặc thiếu cấu hình — service ghi hình coi nil
// là "không khả dụng" (503), phần còn lại của API vẫn chạy.
func NewEgressClient(cfg *config.Config) (EgressClient, error) {
	if !cfg.LivekitEgressEnabled || len(livekitMissingConfig(cfg)) > 0 ||
		strings.TrimSpace(cfg.MinioAccessKey) == "" || strings.TrimSpace(cfg.MinIOBucketName) == "" {
		return nil, ErrEgressNotConfigured
	}
	endpoint := strings.TrimSpace(cfg.LivekitEgressS3Endpoint)
	if endpoint == "" {
		scheme := "http"
		if cfg.MinioUseSSL {
			scheme = "https"
		}
		endpoint = fmt.Sprintf("%s://%s:%s", scheme, cfg.MinioHost, cfg.MinioPort)
	}
	host := fmt.Sprintf("http://%s:%s", cfg.LivekitNodeIP, cfg.LivekitNodePort)
	return &livekitEgressClient{
		client: lksdk.NewEgressClient(host, cfg.LivekitAPIKey, cfg.LivekitAPISecret),
		s3: &livekit.S3Upload{
			AccessKey:      cfg.MinioAccessKey,
			Secret:         cfg.MinioSecretKey,
			Endpoint:       endpoint,
			Bucket:         cfg.MinIOBucketName,
			Region:         "us-east-1", // MinIO bỏ qua region nhưng SDK S3 của egress cần một giá trị hợp lệ
			ForcePathStyle: true,
		},
	}, nil
}

func (c *livekitEgressClient) StartRoomCompositeMP4(ctx context.Context, roomName, objectKey string) (*EgressSnapshot, error) {
	info, err := c.client.StartRoomCompositeEgress(ctx, &livekit.RoomCompositeEgressRequest{
		RoomName: roomName,
		Layout:   "speaker",
		FileOutputs: []*livekit.EncodedFileOutput{{
			FileType: livekit.EncodedFileType_MP4,
			Filepath: objectKey,
			Output:   &livekit.EncodedFileOutput_S3{S3: c.s3},
		}},
	})
	if err != nil {
		return nil, err
	}
	return snapshotFromEgressInfo(info), nil
}

func (c *livekitEgressClient) Stop(ctx context.Context, egressID string) (*EgressSnapshot, error) {
	info, err := c.client.StopEgress(ctx, &livekit.StopEgressRequest{EgressId: egressID})
	if err != nil {
		return nil, err
	}
	return snapshotFromEgressInfo(info), nil
}

func (c *livekitEgressClient) Get(ctx context.Context, egressID string) (*EgressSnapshot, error) {
	res, err := c.client.ListEgress(ctx, &livekit.ListEgressRequest{EgressId: egressID})
	if err != nil {
		return nil, err
	}
	for _, info := range res.Items {
		if info.EgressId == egressID {
			return snapshotFromEgressInfo(info), nil
		}
	}
	return nil, fmt.Errorf("egress %s not found", egressID)
}

// snapshotFromEgressInfo: EndedAt/Duration của LiveKit tính bằng nano giây (0 = chưa có).
func snapshotFromEgressInfo(info *livekit.EgressInfo) *EgressSnapshot {
	s := &EgressSnapshot{EgressID: info.EgressId, ErrorText: info.Error}
	switch info.Status {
	case livekit.EgressStatus_EGRESS_ACTIVE:
		s.Active = true
	// LIMIT_REACHED: egress tự dừng vì chạm giới hạn thời lượng nhưng file vẫn được ghi và tải lên -> coi như xong.
	case livekit.EgressStatus_EGRESS_COMPLETE, livekit.EgressStatus_EGRESS_LIMIT_REACHED:
		s.Done = true
	case livekit.EgressStatus_EGRESS_FAILED, livekit.EgressStatus_EGRESS_ABORTED:
		s.Done, s.Failed = true, true
	}
	if info.EndedAt > 0 {
		t := time.Unix(0, info.EndedAt).UTC()
		s.EndedAt = &t
	}
	for _, f := range info.FileResults {
		if f != nil && f.Duration > 0 {
			d := int(time.Duration(f.Duration).Seconds())
			s.Duration = &d
			break
		}
	}
	return s
}
