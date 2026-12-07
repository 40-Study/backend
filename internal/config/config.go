package config

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/spf13/viper"
)

type GithubOAuthConfig struct {
	ClientID     string `mapstructure:"GITHUB_CLIENT_ID"`     // Github client ID lấy từ trang developer của Github
	ClientSecret string `mapstructure:"GITHUB_CLIENT_SECRET"` // Github client secret lấy từ trang developer của Github
	RedirectURL  string `mapstructure:"GITHUB_REDIRECT_URL"`  // URL mà Github sẽ redirect về sau khi user authorize, phải trùng với URL đã đăng ký trên trang developer của Github
	Endpoint     struct {
		AuthURL  string `mapstructure:"GITHUB_AUTH_URL"`  // URL của endpoint authorize của Github
		TokenURL string `mapstructure:"GITHUB_TOKEN_URL"` // URL của endpoint token của Github
	} `mapstructure:"GITHUB_ENDPOINT"`
	Scopes []string `mapstructure:"GITHUB_SCOPES"` // Các scope cần thiết để lấy thông tin user từ Github, ví dụ: "user:email" để lấy email của user
}

type GoogleOAuthConfig struct {
	ClientID     string `mapstructure:"GOOGLE_CLIENT_ID"`
	ClientSecret string `mapstructure:"GOOGLE_CLIENT_SECRET"`
	RedirectURL  string `mapstructure:"GOOGLE_REDIRECT_URL"`
}

type FacebookOAuthConfig struct {
	ClientID     string `mapstructure:"FACEBOOK_CLIENT_ID"`     // Facebook App ID
	ClientSecret string `mapstructure:"FACEBOOK_CLIENT_SECRET"` // Facebook App Secret
	RedirectURL  string `mapstructure:"FACEBOOK_REDIRECT_URL"`
}
type Config struct {
	Judge0URL        string `mapstructure:"JUDGE0_URL"`
	ViettelAIAPIKey  string `mapstructure:"VIETTEL_AI_API_KEY"`
	ViettelAIBaseURL string `mapstructure:"VIETTEL_AI_BASE_URL"`
	ViettelAIModel   string `mapstructure:"VIETTEL_AI_MODEL"`
	StudySTTURL      string `mapstructure:"STUDY_STT_URL"`
	StudySTTToken    string `mapstructure:"STUDY_STT_TOKEN"`
	Environment      string `mapstructure:"ENVIRONMENT"`
	Port             string `mapstructure:"PORT"`
	Host             string `mapstructure:"HOST"`

	DBHost     string `mapstructure:"DB_HOST"`
	DBPort     string `mapstructure:"DB_PORT"`
	DBUser     string `mapstructure:"DB_USER"`
	DBPassword string `mapstructure:"DB_PASSWORD"`
	DBName     string `mapstructure:"DB_NAME"`

	RedisHost     string `mapstructure:"REDIS_HOST"`
	RedisPort     string `mapstructure:"REDIS_PORT"`
	RedisPassword string `mapstructure:"REDIS_PASSWORD"`
	RedisDB       int    `mapstructure:"REDIS_DB"`

	MinioHost           string `mapstructure:"MINIO_HOST"`
	MinioPort           string `mapstructure:"MINIO_PORT"`
	MinioAccessKey      string `mapstructure:"MINIO_ACCESS_KEY"`
	MinioSecretKey      string `mapstructure:"MINIO_SECRET_KEY"`
	MinioUseSSL         bool   `mapstructure:"MINIO_USE_SSL"`
	MinioPublicEndpoint string `mapstructure:"MINIO_PUBLIC_ENDPOINT"` // Public URL for presigned URLs (e.g., https://cdn.fortex.ai.vn)
	MinioRegion         string `mapstructure:"MINIO_REGION"`          // Region MinIO dùng để ký presigned URL theo host công khai; phải khớp MINIO_REGION của server (mặc định us-east-1)

	// Minio Buckets
	MinioBucketImages string `mapstructure:"MINIO_BUCKET_IMAGES"`
	MinioBucketVideos string `mapstructure:"MINIO_BUCKET_VIDEOS"`

	MinIOEndpoint   string `mapstructure:"MINIO_ENDPOINT"`    // host:port format
	MinIOBucketName string `mapstructure:"MINIO_BUCKET_NAME"` // Main bucket for videos

	// SMTP Configuration
	SMTPHost     string `mapstructure:"SMTP_HOST"`
	SMTPPort     int    `mapstructure:"SMTP_PORT"`
	SMTPUser     string `mapstructure:"SMTP_USERNAME"`
	SMTPPassword string `mapstructure:"SMTP_PASSWORD"`
	SMTPFrom     string `mapstructure:"FROM_EMAIL"`

	RabbitMQHost     string `mapstructure:"RABBITMQ_HOST"`
	RabbitMQPort     string `mapstructure:"RABBITMQ_PORT"`
	RabbitMQUser     string `mapstructure:"RABBITMQ_USER"`
	RabbitMQPassword string `mapstructure:"RABBITMQ_PASSWORD"`
	RabbitMQVHost    string `mapstructure:"RABBITMQ_VHOST"`

	// Push notification qua Firebase Cloud Messaging. Để trống cả hai thì backend không gửi push (chỉ in-app + WebSocket).
	// FIREBASE_CREDENTIALS_FILE: đường dẫn file service account JSON; FIREBASE_CREDENTIALS_JSON: nội dung JSON đó (dùng khi
	// deploy bằng secret). Không commit file service account vào repo.
	FirebaseCredentialsFile string `mapstructure:"FIREBASE_CREDENTIALS_FILE"`
	FirebaseCredentialsJSON string `mapstructure:"FIREBASE_CREDENTIALS_JSON"`

	// LiveKit Configuration
	LivekitNodeIP    string `mapstructure:"LIVEKIT_NODE_IP"`
	LivekitNodePort  string `mapstructure:"LIVEKIT_NODE_PORT"`
	LivekitAPIKey    string `mapstructure:"LIVEKIT_API_KEY"`
	LivekitAPISecret string `mapstructure:"LIVEKIT_API_SECRET"`
	LivekitURL       string `mapstructure:"LIVEKIT_URL"`

	// Lane BE-LIVE-GAME (C3). LivekitEgressEnabled: có service livekit/egress chạy cạnh LiveKit hay không — tắt thì
	// ghi hình trả 503 RECORDING_UNAVAILABLE thay vì gọi một Egress không tồn tại rồi treo. LivekitEgressS3Endpoint:
	// địa chỉ MinIO mà CONTAINER egress tới được (vd http://minio:9000); rỗng = http(s)://MINIO_HOST:MINIO_PORT.
	LivekitEgressEnabled    bool   `mapstructure:"LIVEKIT_EGRESS_ENABLED"`
	LivekitEgressS3Endpoint string `mapstructure:"LIVEKIT_EGRESS_S3_ENDPOINT"`
	// Bản ghi ngoài. RecordingExternalHosts: danh sách host (cách dấu phẩy) được nhận làm link bản ghi và được tải về
	// MinIO; RecordingImportMaxBytes: giới hạn kích thước một file khi sao về MinIO.
	RecordingExternalHosts  string `mapstructure:"RECORDING_EXTERNAL_HOSTS"`
	RecordingImportMaxBytes int64  `mapstructure:"RECORDING_IMPORT_MAX_BYTES"`
	// RecordingImportConcurrency: số lần sao chạy cùng lúc trên một instance (mỗi lần giữ một bộ đệm 16 MiB);
	// RecordingExternalMaxPerSession: số bản ghi ngoài tối đa của một buổi.
	RecordingImportConcurrency     int `mapstructure:"RECORDING_IMPORT_CONCURRENCY"`
	RecordingExternalMaxPerSession int `mapstructure:"RECORDING_EXTERNAL_MAX_PER_SESSION"`
	// StreakFreezePriceCoins: giá một lượt đóng băng chuỗi học (xu).
	StreakFreezePriceCoins int64 `mapstructure:"STREAK_FREEZE_PRICE_COINS"`
	// LearningEventRetentionDays (lane BE-TRACK): số ngày giữ sự kiện thô learning_session_events; phiên đã tổng hợp
	// (learning_sessions) giữ mãi. <= 0 thì dùng mặc định.
	LearningEventRetentionDays int `mapstructure:"LEARNING_EVENT_RETENTION_DAYS"`
	// Tệp đính kèm tin nhắn (POST /api/attachments/upload): số lần tải lên tối đa mỗi phút mỗi người, số tệp chờ gửi
	// tối đa mỗi người, tổng byte tải lên tối đa mỗi người trong 24 giờ trượt. <= 0 thì dùng mặc định.
	MessageUploadPerMinute  int   `mapstructure:"MESSAGE_UPLOAD_PER_MINUTE"`
	MessageUploadMaxPending int   `mapstructure:"MESSAGE_UPLOAD_MAX_PENDING"`
	MessageUploadDailyBytes int64 `mapstructure:"MESSAGE_UPLOAD_DAILY_BYTES"`

	// JWT Configuration
	JWTSecret            string `mapstructure:"JWT_SECRET"`
	JWTAccessExpiration  time.Duration
	JWTRefreshExpiration time.Duration

	// HLSSigningSecret: secret HMAC ký URL ngắn hạn cho /api/hls/* (xem package hlsauth). Bắt buộc,
	// KHÔNG có mặc định — kiểm ở app.InitResources (không kiểm trong LoadConfig để cmd/seed, vốn
	// không phát video, vẫn chạy được mà không cần secret này).
	HLSSigningSecret string `mapstructure:"HLS_SIGNING_SECRET"`

	// CORS
	AllowedOrigins string `mapstructure:"ALLOWED_ORIGINS"`

	// TrustedProxies (review PR #69 BLOCKER, QA 260927): danh sách IP/CIDR của các hop đứng
	// TRƯỚC Fiber mà server tin tưởng để đọc header X-Forwarded-For thay vì TCP peer trực tiếp —
	// xem ResolvedTrustedProxies() để biết vì sao cần field này.
	TrustedProxies string `mapstructure:"TRUSTED_PROXIES"`

	// Tài khoản nhận chuyển khoản hiện trong hộp thanh toán (QR VietQR, ngân hàng, số TK, chủ TK) của
	// đơn khoá học, mua xu và phí sàn. Đọc qua viper để khoá trong file cấu hình có tác dụng cả khi chạy
	// `go run` (trước đây đọc bằng os.Getenv nên chỉ thấy biến đã export ra môi trường tiến trình).
	MBBankName      string `mapstructure:"MB_BANK_NAME"`
	MBAccountNo     string `mapstructure:"MB_ACCOUNT_NO"`
	BankAccountName string `mapstructure:"BANK_ACCOUNT_NAME"`

	// Transaction Service (MBBank gRPC)
	TransactionServiceHost string `mapstructure:"TRANSACTION_SERVICE_HOST"`
	TransactionServicePort string `mapstructure:"TRANSACTION_SERVICE_PORT"`
	// TransactionServiceToken (S6): secret dùng chung với service Python — gửi trong metadata gRPC
	// "x-transaction-token". Rỗng = không gửi (tương thích service chưa bật xác thực).
	TransactionServiceToken string `mapstructure:"TRANSACTION_SERVICE_TOKEN"`
	// AIServiceAddr (lane BE-AI): host:port gRPC của ai.AIService (repo 40-Study/AI). Rỗng = tắt AI (route AI 503).
	AIServiceAddr string `mapstructure:"AI_SERVICE_ADDR"`
	// PaymentReconcileIntervalMinutes (L6 mục 5): chu kỳ (phút) của job nền đối chiếu ngân hàng cho đơn
	// chờ, đơn vừa hoàn tất và lượt mua xu đang chờ. Mặc định 1 (đọc sao kê từ cache của service Python nên rẻ); hợp lệ 1-59 (cron theo phút), ngoài khoảng thì
	// LoadConfig báo lỗi lúc khởi động thay vì lặng lẽ đổi giá trị.
	PaymentReconcileIntervalMinutes int `mapstructure:"PAYMENT_RECONCILE_INTERVAL_MINUTES"`
	// MigrateLockTimeoutMinutes (L9 mục 3): thời gian tối đa (phút) một tiến trình khởi động chờ khoá migrate khi
	// tiến trình khác đang migrate. Mặc định 45 (một lần migrate local từng mất ~30 phút); hợp lệ 1-1440. Hết giờ thì khởi động dừng với lỗi rõ ràng.
	MigrateLockTimeoutMinutes int `mapstructure:"MIGRATE_LOCK_TIMEOUT_MINUTES"`

	// OAuth Providers
	GitHub   GithubOAuthConfig
	Google   GoogleOAuthConfig
	Facebook FacebookOAuthConfig

	// Frontend URL for OAuth redirect
	FrontendURL string `mapstructure:"FRONTEND_URL"`
	// MCPPublicURL: gốc URL công khai của backend cho máy chủ MCP và OAuth của nó (vd https://api.fortex.ai.vn).
	// Endpoint MCP = MCPPublicURL + "/api/mcp"; đây cũng là issuer OAuth. Rỗng = suy từ request (chỉ hợp cho dev).
	MCPPublicURL string `mapstructure:"MCP_PUBLIC_URL"`
	// MobileOAuthRedirectURIs (04/12/2026): danh sách redirect_uri của app mobile (cách nhau bằng dấu phẩy) mà
	// GET /auth/oauth/:provider chấp nhận. So khớp CHÍNH XÁC từng chuỗi, không so tiền tố/host: backend chỉ được
	// redirect về địa chỉ đã đăng ký trước, không bao giờ về URI do client tự khai (chống open redirect,
	// RFC 9700 §4.1). Rỗng = DefaultMobileOAuthRedirectURIs. Xem ResolvedMobileOAuthRedirectURIs.
	MobileOAuthRedirectURIs string `mapstructure:"MOBILE_OAUTH_REDIRECT_URIS"`
	// Q9-PG-01: Raw là chuỗi đọc từ env PARENT_INVITATION_DAILY_LIMIT; ParentInvitationDailyLimit là giá trị đã
	// parse trong LoadConfig (thiếu/sai định dạng/âm -> DefaultParentInvitationDailyLimit, ghi log một lần; chỉ "0"
	// đặt tường minh mới là "từ chối mọi lời mời").
	ParentInvitationDailyLimitRaw string `mapstructure:"PARENT_INVITATION_DAILY_LIMIT"`
	ParentInvitationDailyLimit    int    `mapstructure:"-"`        // Số lần gửi lời mời phụ huynh tối đa trong 24 giờ của mỗi học sinh
	TempDir                       string `mapstructure:"TEMP_DIR"` // Thư mục tạm để xử lý video, nên đặt ở ổ đĩa có dung lượng lớn và tốc độ cao (ví dụ: D:\temp\video-processing)

	// Phase 4 rút tiền giảng viên (quyết định chủ dự án #7: tối thiểu 100.000đ, cấu hình được).
	// Raw là chuỗi đọc từ env WITHDRAWAL_MIN_AMOUNT; WithdrawalMinAmount là giá trị đã parse +
	// validate trong LoadConfig (sai định dạng hoặc <= 0 thì dừng khởi động, không lặng lẽ dùng mặc định).
	WithdrawalMinAmountRaw string          `mapstructure:"WITHDRAWAL_MIN_AMOUNT"`
	WithdrawalMinAmount    decimal.Decimal `mapstructure:"-"`
}

// DefaultWithdrawalMinAmount — mặc định của WITHDRAWAL_MIN_AMOUNT (VND).
const DefaultWithdrawalMinAmount = "100000"

// DefaultStreakFreezePriceCoins — mặc định của STREAK_FREEZE_PRICE_COINS (lane BE-LIVE-GAME, C3).
const DefaultStreakFreezePriceCoins = 50

// DefaultLearningEventRetentionDays — mặc định của LEARNING_EVENT_RETENTION_DAYS (lane BE-TRACK).
const DefaultLearningEventRetentionDays = 90

// Mặc định hạn mức tải tệp đính kèm tin nhắn: 20 lần/phút, 20 tệp chờ gửi, 200 MB mỗi 24 giờ (tệp tối đa 4 MB).
const (
	DefaultMessageUploadPerMinute  = 20
	DefaultMessageUploadMaxPending = 20
	DefaultMessageUploadDailyBytes = int64(200 << 20)
)

// DefaultParentInvitationDailyLimit — mặc định của PARENT_INVITATION_DAILY_LIMIT khi biến thiếu hoặc không hợp lệ.
const DefaultParentInvitationDailyLimit = 10

// parseParentInvitationDailyLimit là hàm thuần để unit test. Trả hạn mức và một cảnh báo (rỗng nếu không có gì
// đáng nói). Thiếu/rỗng/không phải số nguyên/âm -> mặc định kèm cảnh báo; "0" tường minh -> 0 (cố ý khoá tính năng).
func parseParentInvitationDailyLimit(raw string) (int, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return DefaultParentInvitationDailyLimit, fmt.Sprintf("PARENT_INVITATION_DAILY_LIMIT is not set, using default %d", DefaultParentInvitationDailyLimit)
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 0 {
		return DefaultParentInvitationDailyLimit, fmt.Sprintf("PARENT_INVITATION_DAILY_LIMIT=%q is not a non-negative integer, using default %d", raw, DefaultParentInvitationDailyLimit)
	}
	return n, ""
}

// DefaultPaymentReconcileIntervalMinutes — mặc định của PAYMENT_RECONCILE_INTERVAL_MINUTES.
const DefaultPaymentReconcileIntervalMinutes = 1

// validatePaymentReconcileInterval là hàm thuần để unit test: 1-59 phút. Job đăng ký "@every Nm" nên đều với
// mọi N; trần 59 chỉ giữ chu kỳ ở mức phút hợp lý cho một job đối chiếu.
func validatePaymentReconcileInterval(minutes int) (int, error) {
	if minutes < 1 || minutes > 59 {
		return 0, fmt.Errorf("PAYMENT_RECONCILE_INTERVAL_MINUTES must be between 1 and 59, got %d", minutes)
	}
	return minutes, nil
}

// DefaultMigrateLockTimeoutMinutes — mặc định của MIGRATE_LOCK_TIMEOUT_MINUTES.
const DefaultMigrateLockTimeoutMinutes = 45

// validateMigrateLockTimeout là hàm thuần để unit test: 1-1440 phút (một ngày là trần hợp lý cho một lần chờ
// migration; không có "vô hạn" vì đó chính là lỗi mà giới hạn này sửa).
func validateMigrateLockTimeout(minutes int) (int, error) {
	if minutes < 1 || minutes > 1440 {
		return 0, fmt.Errorf("MIGRATE_LOCK_TIMEOUT_MINUTES must be between 1 and 1440, got %d", minutes)
	}
	return minutes, nil
}

// MigrateLockTimeout — thời gian chờ khoá migrate lúc khởi động (xem MigrateLockTimeoutMinutes).
func (c *Config) MigrateLockTimeout() time.Duration {
	return time.Duration(c.MigrateLockTimeoutMinutes) * time.Minute
}

// parseWithdrawalMinAmount là hàm thuần để unit test: chỉ chấp nhận số dương.
func parseWithdrawalMinAmount(raw string) (decimal.Decimal, error) {
	v, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil {
		return decimal.Zero, fmt.Errorf("WITHDRAWAL_MIN_AMOUNT %q is not a number: %w", raw, err)
	}
	if !v.IsPositive() {
		return decimal.Zero, fmt.Errorf("WITHDRAWAL_MIN_AMOUNT must be greater than 0, got %s", v)
	}
	return v, nil
}

// DefaultPort — cổng Fiber khi không đặt PORT: cổng dev local (macOS AirPlay chiếm 5000), trùng PORT trong
// .env.example và URL backend mặc định của web. Production luôn tự đặt PORT trong .env prod (nginx đọc cùng biến đó
// qua API_BACKEND_PORT trong docker-compose.yaml), nên giá trị này không đổi cổng prod.
const DefaultPort = "5001"

func LoadConfig() (*Config, error) {
	var env string
	defaultEnv := strings.ToLower(strings.TrimSpace(os.Getenv("ENVIRONMENT")))
	if defaultEnv == "" {
		defaultEnv = "dev"
	}
	if defaultEnv == "production" {
		defaultEnv = "prod"
	}
	flag.StringVar(&env, "env", defaultEnv, "Environment (dev, test, prod)")
	flag.Parse()
	env = strings.ToLower(strings.TrimSpace(env))
	if env == "production" {
		env = "prod"
	}

	config := &Config{}
	viper.Set("ENVIRONMENT", env)

	// Set default values
	viper.SetDefault("PORT", DefaultPort)
	viper.SetDefault("HOST", "localhost")
	viper.SetDefault("JUDGE0_URL", "")
	viper.SetDefault("VIETTEL_AI_API_KEY", "")
	viper.SetDefault("VIETTEL_AI_BASE_URL", "")
	viper.SetDefault("VIETTEL_AI_MODEL", "")
	viper.SetDefault("STUDY_STT_URL", "http://127.0.0.1:50053")
	viper.SetDefault("STUDY_STT_TOKEN", "")
	viper.SetDefault("REDIS_DB", 0)
	viper.SetDefault("MINIO_USE_SSL", false)
	viper.SetDefault("MINIO_BUCKET_IMAGES", "images")
	viper.SetDefault("MINIO_BUCKET_VIDEOS", "videos")
	viper.SetDefault("MINIO_BUCKET_NAME", "videos")
	// QA-B-02: phải có default thì viper.Unmarshal mới thấy biến môi trường MINIO_PUBLIC_ENDPOINT khi file .env
	// không khai báo khoá này (AutomaticEnv chỉ áp cho khoá viper đã biết). Rỗng = giữ URL nội bộ như cũ.
	viper.SetDefault("MINIO_PUBLIC_ENDPOINT", "")
	viper.SetDefault("MINIO_REGION", "us-east-1")
	// Lane BE-LIVE-GAME (C3): default để Unmarshal thấy biến môi trường (cùng lý do QA-B-02 ở trên).
	viper.SetDefault("LIVEKIT_EGRESS_ENABLED", false)
	// FCM: default rỗng để Unmarshal thấy biến môi trường (cùng lý do QA-B-02); rỗng = tắt push.
	viper.SetDefault("FIREBASE_CREDENTIALS_FILE", "")
	viper.SetDefault("FIREBASE_CREDENTIALS_JSON", "")
	viper.SetDefault("LIVEKIT_EGRESS_S3_ENDPOINT", "")
	viper.SetDefault("RECORDING_EXTERNAL_HOSTS", DefaultRecordingExternalHosts)
	viper.SetDefault("RECORDING_IMPORT_MAX_BYTES", DefaultRecordingImportMaxBytes)
	viper.SetDefault("RECORDING_IMPORT_CONCURRENCY", DefaultRecordingImportConcurrency)
	viper.SetDefault("RECORDING_EXTERNAL_MAX_PER_SESSION", DefaultRecordingExternalMaxPerSession)
	// 50 xu ~ một bài học hoàn thành vài lần: đủ "đắt" để freeze là lựa chọn có cân nhắc, không rẻ tới mức mua tích trữ.
	viper.SetDefault("STREAK_FREEZE_PRICE_COINS", DefaultStreakFreezePriceCoins)
	viper.SetDefault("LEARNING_EVENT_RETENTION_DAYS", DefaultLearningEventRetentionDays)
	viper.SetDefault("MESSAGE_UPLOAD_PER_MINUTE", DefaultMessageUploadPerMinute)
	viper.SetDefault("MESSAGE_UPLOAD_MAX_PENDING", DefaultMessageUploadMaxPending)
	viper.SetDefault("MESSAGE_UPLOAD_DAILY_BYTES", DefaultMessageUploadDailyBytes)

	// Transaction Service
	viper.SetDefault("TRANSACTION_SERVICE_HOST", "localhost")
	viper.SetDefault("TRANSACTION_SERVICE_PORT", "50051")
	viper.SetDefault("TRANSACTION_SERVICE_TOKEN", "")
	viper.SetDefault("AI_SERVICE_ADDR", "localhost:50052")
	viper.SetDefault("PAYMENT_RECONCILE_INTERVAL_MINUTES", DefaultPaymentReconcileIntervalMinutes)
	viper.SetDefault("MIGRATE_LOCK_TIMEOUT_MINUTES", DefaultMigrateLockTimeoutMinutes)

	// GITHUB
	viper.SetDefault("GITHUB_CLIENT_ID", "")
	viper.SetDefault("GITHUB_CLIENT_SECRET", "")
	viper.SetDefault("GITHUB_REDIRECT_URL", "")
	viper.SetDefault("GITHUB_AUTH_URL", "https://github.com/login/oauth/authorize")
	viper.SetDefault("GITHUB_TOKEN_URL", "https://github.com/login/oauth/access_token")
	viper.SetDefault("GITHUB_SCOPES", []string{"user:email"})
	viper.SetDefault("FRONTEND_URL", "http://localhost:3000")
	viper.SetDefault("MCP_PUBLIC_URL", "")
	viper.SetDefault("WITHDRAWAL_MIN_AMOUNT", DefaultWithdrawalMinAmount)
	// Q9-PG-01: default rỗng chỉ để Unmarshal thấy biến môi trường; parse + mặc định thật ở parseParentInvitationDailyLimit.
	viper.SetDefault("PARENT_INVITATION_DAILY_LIMIT", "")

	viper.AutomaticEnv()

	// Load appropriate .env file based on environment
	var configFile string
	if env == "prod" {
		configFile = ".env.prod"
	} else {
		configFile = ".env"
	}

	viper.SetConfigType("env")
	viper.SetConfigFile(configFile)

	if err := viper.ReadInConfig(); err != nil {
		// It's okay if config file doesn't exist, we might rely on env vars
		if !isMissingConfigFile(err) {
			return nil, fmt.Errorf("error reading config file: %w", err)
		}
		fmt.Printf("No %s file found, relying on environment variables\n", configFile)
	} else {
		fmt.Printf("Loaded configuration from %s file\n", configFile)
	}
	if env == "test" || env == "dev" {
		// If standard DB_HOST is not set, try TEST_DB_HOST
		if viper.GetString("DB_HOST") == "" && viper.GetString("TEST_DB_HOST") != "" {
			viper.Set("DB_HOST", viper.GetString("TEST_DB_HOST"))
		}
		if viper.GetString("DB_PORT") == "" && viper.GetString("TEST_DB_PORT") != "" {
			viper.Set("DB_PORT", viper.GetString("TEST_DB_PORT"))
		}
		if viper.GetString("DB_USER") == "" && viper.GetString("TEST_DB_USER") != "" {
			viper.Set("DB_USER", viper.GetString("TEST_DB_USER"))
		}
		if viper.GetString("DB_PASSWORD") == "" && viper.GetString("TEST_DB_PASSWORD") != "" {
			viper.Set("DB_PASSWORD", viper.GetString("TEST_DB_PASSWORD"))
		}
		if viper.GetString("DB_NAME") == "" && viper.GetString("TEST_DB_NAME") != "" {
			viper.Set("DB_NAME", viper.GetString("TEST_DB_NAME"))
		}
		if viper.GetString("PORT") == "3000" && viper.GetString("TEST_PORT") != "" { // Default is 3000
			viper.Set("PORT", viper.GetString("TEST_PORT"))
		}
		if viper.GetString("HOST") == "localhost" && viper.GetString("TEST_HOST") != "" {
			viper.Set("HOST", viper.GetString("TEST_HOST"))
		}
	}

	// Set defaults for SMTP and JWT
	viper.SetDefault("SMTP_HOST", "smtp.gmail.com")
	viper.SetDefault("SMTP_PORT", 587)
	// H-04 (audit 260909 vòng 2): trước đây có viper.SetDefault("JWT_SECRET",
	// "supersecretkey-change-in-production") — nếu deploy thiếu biến môi trường JWT_SECRET,
	// app vẫn khởi động bình thường và ký/verify token bằng 1 secret CÔNG KHAI (nằm thẳng
	// trong source code), cho phép bất kỳ ai tự ký JWT hợp lệ giả danh user/admin bất kỳ.
	// Xoá default — JWT_SECRET bắt buộc phải được set qua .env/.env.prod hoặc biến môi
	// trường thật; validate ngay dưới đây để fail-fast khi thiếu/còn giá trị mặc định cũ.
	// Đăng ký key với viper (giá trị rỗng, KHÔNG phải secret mặc định) để Unmarshal thấy biến môi
	// trường HLS_SIGNING_SECRET; giá trị rỗng bị hlsauth.ValidateSecret từ chối lúc khởi động.
	viper.SetDefault("HLS_SIGNING_SECRET", "")
	viper.SetDefault("ALLOWED_ORIGINS", "http://localhost:3000")
	viper.SetDefault("JWT_ACCESS_EXPIRATION_MINUTES", 15)
	viper.SetDefault("JWT_REFRESH_EXPIRATION_DAYS", 7)

	// Không có file .env (chỉ biến môi trường): AutomaticEnv chỉ áp cho khoá viper đã biết, nên khoá nào chưa có trong
	// file hay SetDefault sẽ bị Unmarshal bỏ qua. Gắn mọi khoá của Config với biến môi trường cùng tên.
	for _, key := range configEnvKeys(reflect.TypeOf(Config{})) {
		if err := viper.BindEnv(key); err != nil {
			return nil, fmt.Errorf("bind env %s: %w", key, err)
		}
	}
	if err := viper.Unmarshal(config); err != nil {
		return nil, fmt.Errorf("unable to decode into struct: %w", err)
	}

	// H-04: fail-fast thay vì âm thầm chạy với secret rỗng hoặc secret mặc định cũ đã từng
	// nằm trong source code (nếu deploy nào đó copy nguyên .env mẫu cũ có giá trị này).
	// Tách thành hàm thuần validateJWTSecret để unit test được (LoadConfig dùng flag/viper
	// global state, gọi 2 lần trong 1 process test sẽ panic "flag redefined").
	if err := validateJWTSecret(config.JWTSecret, configFile); err != nil {
		return nil, err
	}

	// QA4-T09: không âm thầm trả URL MinIO nội bộ cho trình duyệt.
	minioWarning, err := validateMinioPublicEndpoint(env, config.MinioPublicEndpoint, config.MinioHost)
	if err != nil {
		return nil, err
	}
	if minioWarning != "" {
		fmt.Println(minioWarning)
	}

	minWithdrawal, err := parseWithdrawalMinAmount(config.WithdrawalMinAmountRaw)
	if err != nil {
		return nil, err
	}
	config.WithdrawalMinAmount = minWithdrawal

	inviteLimit, inviteWarning := parseParentInvitationDailyLimit(config.ParentInvitationDailyLimitRaw)
	if inviteWarning != "" {
		log.Printf("[config] %s", inviteWarning)
	}
	config.ParentInvitationDailyLimit = inviteLimit

	reconcileMinutes, err := validatePaymentReconcileInterval(config.PaymentReconcileIntervalMinutes)
	if err != nil {
		return nil, err
	}
	config.PaymentReconcileIntervalMinutes = reconcileMinutes

	lockMinutes, err := validateMigrateLockTimeout(config.MigrateLockTimeoutMinutes)
	if err != nil {
		return nil, err
	}
	config.MigrateLockTimeoutMinutes = lockMinutes

	// Set JWT expiration durations
	accessMinutes := viper.GetInt("JWT_ACCESS_EXPIRATION_MINUTES")
	refreshDays := viper.GetInt("JWT_REFRESH_EXPIRATION_DAYS")
	config.JWTAccessExpiration = time.Duration(accessMinutes) * time.Minute
	config.JWTRefreshExpiration = time.Duration(refreshDays) * 24 * time.Hour

	// Viper unmarshal không tự map flat env vars vào nested struct
	// nên phải load thủ công cho OAuth providers
	config.GitHub = GithubOAuthConfig{
		ClientID:     viper.GetString("GITHUB_CLIENT_ID"),
		ClientSecret: viper.GetString("GITHUB_CLIENT_SECRET"),
		RedirectURL:  viper.GetString("GITHUB_REDIRECT_URL"),
		Scopes:       viper.GetStringSlice("GITHUB_SCOPES"),
	}
	config.GitHub.Endpoint.AuthURL = viper.GetString("GITHUB_AUTH_URL")
	config.GitHub.Endpoint.TokenURL = viper.GetString("GITHUB_TOKEN_URL")

	config.Google = GoogleOAuthConfig{
		ClientID:     viper.GetString("GOOGLE_CLIENT_ID"),
		ClientSecret: viper.GetString("GOOGLE_CLIENT_SECRET"),
		RedirectURL:  viper.GetString("GOOGLE_REDIRECT_URL"),
	}

	config.Facebook = FacebookOAuthConfig{
		ClientID:     viper.GetString("FACEBOOK_CLIENT_ID"),
		ClientSecret: viper.GetString("FACEBOOK_CLIENT_SECRET"),
		RedirectURL:  viper.GetString("FACEBOOK_REDIRECT_URL"),
	}

	return config, nil
}

// insecureDefaultJWTSecret là giá trị mặc định KHÔNG AN TOÀN đã từng nằm thẳng trong source
// code trước H-04 (audit 260909 vòng 2) — nếu bất kỳ deploy nào copy nguyên file .env mẫu cũ
// (chứa chuỗi này), token vẫn ký được bằng secret công khai. Giữ hằng số riêng (không phải
// literal lặp lại) để dễ grep/audit sau này.
const insecureDefaultJWTSecret = "supersecretkey-change-in-production"

// validateJWTSecret (H-04) là hàm THUẦN (không đụng viper/flag/env) để unit test được độc
// lập — LoadConfig() dùng global flag.CommandLine nên gọi LoadConfig() nhiều lần trong 1
// process test sẽ panic "flag redefined: env"; tách validate ra khỏi đó tránh vấn đề này.
func validateJWTSecret(secret, configFileHint string) error {
	if strings.TrimSpace(secret) == "" {
		return fmt.Errorf("JWT_SECRET is required but not set — set it in %s or as an environment variable", configFileHint)
	}
	if secret == insecureDefaultJWTSecret {
		return fmt.Errorf("JWT_SECRET is still set to the old insecure default value — set a real secret in %s or as an environment variable", configFileHint)
	}
	return nil
}

// DefaultAllowedOrigins (N4, review vong 2 260915): gia tri mac dinh SSOT khi ALLOWED_ORIGINS
// khong duoc dat trong .env — truoc day chuoi "http://localhost:3000" bi LAP o hai noi
// (internal/app/app.go cho middleware cors.New, internal/router/enrollment_router.go cho
// middleware.SameOriginRequired). Doi mot noi ma quen doi noi kia thi hai middleware nay se
// khong con dung chung mot default nua ma khong co dau hieu bao loi nao.
const DefaultAllowedOrigins = "http://localhost:3000"

// ResolvedAllowedOrigins tra ve ALLOWED_ORIGINS da fallback ve DefaultAllowedOrigins khi rong,
// va log canh bao MOT LAN moi lan goi neu gia tri la "*". An toan goi tren con tro nil (tra ve
// thang default) de cac noi mount router trong test (cfg=nil, xem enrollment_router_test.go)
// khong can tu kiem nil truoc khi goi.
//
// "*" tat HOAN TOAN ca cors.New lan middleware.SameOriginRequired (chan CSRF cho
// POST /api/progress) — khong co dau hieu nao khac luc khoi dong, nen mot file .env production
// dat gia tri nay se mat lop bao ve CSRF ma khong ai biet cho toi khi bi khai thac.
func (c *Config) ResolvedAllowedOrigins() string {
	if c == nil || c.AllowedOrigins == "" {
		return DefaultAllowedOrigins
	}
	if c.AllowedOrigins == "*" {
		log.Printf("[WARN] ALLOWED_ORIGINS=\"*\" — CORS mo hoan toan VA middleware.SameOriginRequired (chan CSRF cho POST /api/progress) bi TAT HOAN TOAN. Chi dung gia tri nay o moi truong dev, khong dung production.")
	}
	return c.AllowedOrigins
}

// Mặc định bản ghi ngoài: link phát của ClassIn; mỗi file sao về MinIO tối đa 2 GiB.
const (
	DefaultRecordingExternalHosts               = "playback.eeo.cn"
	DefaultRecordingImportMaxBytes        int64 = 2 << 30
	DefaultRecordingImportConcurrency           = 2
	DefaultRecordingExternalMaxPerSession       = 20
)

// DefaultTrustedProxies (review PR #69 BLOCKER, QA 260927): mac dinh khi TRUSTED_PROXIES rong —
// CHI localhost (nginx/Next.js chay tren cung may trong dev, hoac reverse-proxy tren cung host
// trong mot so hạ tang). Production dung Next.js server o may/container khac PHAI dat
// TRUSTED_PROXIES that trong .env, neu khong X-Forwarded-For se bi bo qua va rate-limit quay ve
// dung TCP peer (dung nhung khong phan biet duoc user that voi nhau qua proxy — xem
// ResolvedTrustedProxies).
const DefaultTrustedProxies = "127.0.0.1,::1"

// ResolvedTrustedProxies (review PR #69 BLOCKER, QA 260927): danh sach IP/CIDR "hop cuoi cung
// truoc Fiber" ma server duoc PHEP tin de doc X-Forwarded-For thay vi TCP peer.
//
// Ly do can field nay: web goi backend qua proxy server-side cua Next.js
// (web/src/app/api/[...path]/route.ts) — trinh duyet luon noi voi Next.js truoc, roi Next.js
// (khong phai trinh duyet) moi la ben THAT SU mo ket noi TCP toi backend. Neu Fiber khong duoc
// cau hinh doc X-Forwarded-For, moi request tu MOI nguoi dung that deu bi Fiber nhin thanh CUNG
// MOT TCP peer (IP cua tien trinh Next.js) — cac rate limiter theo IP (AuthRateLimiter,
// WideAuthRateLimiter, OTPRateLimiter) vi vay chia se DUY NHAT 1 bucket cho toan bo website,
// khong phai rieng cho tung nguoi dung/mang nhu PR S-P1-2 (QA 260927) tuong nham.
//
// EnableTrustedProxyCheck=true bat buoc Fiber CHI doc X-Forwarded-For khi TCP peer THAT SU nam
// trong danh sach nay — neu khong, bat ky client nao cung tu xung IP gia qua header de né rate
// limit hoac mao danh IP nguoi khac. KHONG duoc bat ProxyHeader ma khong co danh sach nay (hoac
// de rong ma khong xac nhan reverse-proxy that su dung dung dia chi trong danh sach).
func (c *Config) ResolvedTrustedProxies() []string {
	raw := DefaultTrustedProxies
	if c != nil && strings.TrimSpace(c.TrustedProxies) != "" {
		raw = c.TrustedProxies
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// DefaultMobileOAuthRedirectURIs: deep link mặc định của app mobile khi MOBILE_OAUTH_REDIRECT_URIS rỗng. Scheme theo
// kiểu tên miền đảo ngược của bundle id iOS (com.duong.fortystudy) như RFC 8252 §7.1 khuyến nghị: scheme ngắn kiểu
// "40study" vừa không hợp lệ (scheme URI phải bắt đầu bằng chữ cái, RFC 3986 §3.1) vừa dễ bị app khác đăng ký trùng.
const DefaultMobileOAuthRedirectURIs = "com.duong.fortystudy://oauth/callback"

// ResolvedMobileOAuthRedirectURIs trả allowlist redirect_uri của app mobile đã tách/cắt khoảng trắng. An toàn gọi trên
// con trỏ nil (trả mặc định) để test dựng service không cần Config đầy đủ.
func (c *Config) ResolvedMobileOAuthRedirectURIs() []string {
	raw := DefaultMobileOAuthRedirectURIs
	if c != nil && strings.TrimSpace(c.MobileOAuthRedirectURIs) != "" {
		raw = c.MobileOAuthRedirectURIs
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// isMissingConfigFile: file .env / .env.prod không tồn tại — không phải lỗi, cấu hình lấy từ biến môi trường (container,
// CI, binary chạy ở thư mục khác). viper.SetConfigFile trả *fs.PathError (không phải ConfigFileNotFoundError, kiểu
// này chỉ có khi dò theo SetConfigName) nên phải nhận cả hai.
func isMissingConfigFile(err error) bool {
	var notFound viper.ConfigFileNotFoundError
	return errors.As(err, &notFound) || errors.Is(err, fs.ErrNotExist)
}

// configEnvKeys: tên biến môi trường (thẻ mapstructure) của mọi trường trong t, kể cả struct lồng nhau.
func configEnvKeys(t reflect.Type) []string {
	var keys []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if tag := strings.Split(f.Tag.Get("mapstructure"), ",")[0]; tag != "" && tag != "-" {
			keys = append(keys, tag)
			continue
		}
		if f.Type.Kind() == reflect.Struct && f.Type.PkgPath() == t.PkgPath() {
			keys = append(keys, configEnvKeys(f.Type)...)
		}
	}
	return keys
}
