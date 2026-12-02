#!/usr/bin/env bash
# Nạp seed_bulk vào Postgres LOCAL (container study_postgres). Không dùng cho staging/production.
#   ./run.sh            nạp (idempotent: chạy lại không nhân đôi)
#   ./run.sh --reset    xoá các dòng do seed_bulk tạo
#   ./run.sh --refresh  reset rồi nạp lại (làm mới ngày giờ theo hôm nay: buổi live, lịch, phiên học...)
set -euo pipefail
cd "$(dirname "$0")"
CONTAINER="${SEED_PG_CONTAINER:-study_postgres}"
DB_USER="${SEED_DB_USER:-study_user}"
DB_NAME="${SEED_DB_NAME:-study_db}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

psql_run() { docker exec -i "$CONTAINER" psql -q -U "$DB_USER" -d "$DB_NAME" -v ON_ERROR_STOP=1 < "$1"; }

mode="${1:-load}"
if [[ "$mode" == "--reset" || "$mode" == "--refresh" ]]; then
  python3 gen_bulk.py --reset > "$TMP/reset.sql"
  psql_run "$TMP/reset.sql"
  echo "Đã xoá dữ liệu seed_bulk."
fi
if [[ "$mode" != "--reset" ]]; then
  python3 gen_bulk.py > "$TMP/seed.sql"
  psql_run "$TMP/seed.sql"
  echo "Đã nạp seed_bulk."
fi
