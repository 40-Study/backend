package app

import (
	"context"
	"log"
	"os"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/redis/go-redis/v9"
	"github.com/spf13/viper"
	"gorm.io/gorm"
	"study.com/v1/internal/cache"
	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/hlsauth"
	asynq_queue "study.com/v1/internal/queue/asynq"
	rabbitmq_queue "study.com/v1/internal/queue/rabbitmq"
	"study.com/v1/internal/storage"
)

type Resources struct {
	DB           *gorm.DB
	Redis        *redis.Client
	MinioClient  *minio.Client
	MinioWrapper *storage.MinioClient
	RabbitMQ     *rabbitmq_queue.RabbitMQService
	Config       *config.Config
	Queue        *asynq_queue.Queue
}

func InitResources() (*Resources, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
		return nil, err
	}

	// Fail-fast: thiếu/yếu HLS_SIGNING_SECRET thì KHÔNG khởi động — không có chế độ "không ký".
	if err := hlsauth.ValidateSecret(cfg.HLSSigningSecret, ".env"); err != nil {
		log.Fatalf("Invalid config: %v", err)
		return nil, err
	}
	if err := hlsauth.Configure(cfg.HLSSigningSecret); err != nil {
		log.Fatalf("Invalid config: %v", err)
		return nil, err
	}
	// Bucket video là private: URL phụ đề .vtt lưu trong DB (URL MinIO trực tiếp) chỉ hợp lệ khi trỏ
	// vào bucket này, và được ký lại thành /api/hls/object khi trả cho người xem.
	hlsauth.ConfigureObjectBucket(cfg.MinIOBucketName)

	db, err := database.Connect(cfg)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
		return nil, err
	}

	// SKIP_DB_MIGRATE=true: DB dùng chung đã có schema (do người phụ trách migrate) — API khởi động thẳng, không AutoMigrate.
	if skipMigrateAtStartup() {
		log.Printf("SKIP_DB_MIGRATE=true: bỏ qua AutoMigrate lúc khởi động")
	} else if err := database.MigrateAtStartup(db, cfg.MigrateLockTimeout()); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
		return nil, err
	}

	rdb, err := cache.Connect(cfg)
	if err != nil {
		log.Printf("Warning: Failed to connect to redis: %v", err)
	}

	minioClient, err := storage.Connect(cfg)
	if err != nil {
		log.Printf("Warning: Failed to connect to minio: %v", err)
	}

	minioWrapper, err := storage.NewMinioClient(cfg)
	if err != nil {
		// Không có client thì không đặt được bucket video private -> không được chạy tiếp.
		log.Fatalf("Failed to create minio wrapper client: %v", err)
		return nil, err
	}
	// Review S1 F1: bucket video PHẢI private trước khi phục vụ request. Lỗi (gồm cấu hình trùng bucket
	// ảnh, gỡ policy thất bại, MinIO không với tới) là lỗi khởi động, không phải warning.
	if err := ensureVideoBucketsPrivate(context.Background(), minioWrapper); err != nil {
		log.Fatalf("Invalid MinIO setup: %v", err)
		return nil, err
	}

	rabbitMQ, err := rabbitmq_queue.NewRabbitMQService(cfg)
	if err != nil {
		log.Printf("Warning: Failed to connect to RabbitMQ: %v", err)
	}

	aq := asynq_queue.New(cfg)
	return &Resources{
		DB:           db,
		Redis:        rdb,
		MinioClient:  minioClient,
		MinioWrapper: minioWrapper,
		RabbitMQ:     rabbitMQ,
		Config:       cfg,
		Queue:        aq,
	}, nil
}

func (r *Resources) Close() error {
	if r.Redis != nil {
		if err := r.Redis.Close(); err != nil {
			log.Printf("Error closing Redis: %v", err)
			return err
		}
	}
	if r.RabbitMQ != nil {
		if err := r.RabbitMQ.Close(); err != nil {
			log.Printf("Error closing RabbitMQ: %v", err)
		}
	}
	if r.Queue != nil {
		r.Queue.Stop()
	}
	return nil
}

// skipMigrateAtStartup đọc SKIP_DB_MIGRATE từ biến môi trường hoặc .env (viper).
func skipMigrateAtStartup() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("SKIP_DB_MIGRATE")))
	if v == "" {
		v = strings.ToLower(strings.TrimSpace(viper.GetString("SKIP_DB_MIGRATE")))
	}
	return v == "1" || v == "true" || v == "yes"
}
