# Code gRPC sinh cho ai.AIService

- Nguồn: `ai_service.proto` chép NGUYÊN VĂN từ repo `40-Study/AI`, file `proto/ai_service.proto`
  (commit `439b8295919cab70dfd8622e509807ac13221cc7`, blob `082fb0c550801acff4a002bc69d82e8d0cc15555`).
  Không sửa file proto ở đây: muốn đổi interface thì sửa ở repo AI rồi chép lại và sinh lại.
- `option go_package` trong proto trỏ `github.com/40-Study/backend/gen/ai`, không khớp module `study.com/v1`
  của backend, nên lúc sinh ghi đè bằng `M` option thành `study.com/v1/internal/grpc/ai` (proto giữ nguyên).
- Phiên bản: protoc 31.1 (apk `protobuf` của Alpine), protoc-gen-go v1.36.11 (khớp `google.golang.org/protobuf`
  trong go.mod), protoc-gen-go-grpc v1.6.0.

Lệnh sinh lại (chạy trong container, máy dev có Smart App Control chặn binary native). Từ gốc repo backend:

```sh
docker run --rm -v study_gomod:/go/pkg/mod -v "$PWD:/src" -w /src/internal/grpc/ai golang:1.25-alpine sh -c '
  apk add --no-cache protobuf protobuf-dev >/dev/null &&
  go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11 &&
  go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.0 &&
  protoc -I. \
    --go_out=. --go_opt=paths=source_relative --go_opt=Mai_service.proto=study.com/v1/internal/grpc/ai \
    --go-grpc_out=. --go-grpc_opt=paths=source_relative --go-grpc_opt=Mai_service.proto=study.com/v1/internal/grpc/ai \
    ai_service.proto'
```

Client dùng code này: `internal/grpc/ai_client.go` (env `AI_SERVICE_ADDR`, mặc định `localhost:50052`).
