#!/usr/bin/env bash
# Chạy một phần bộ test Go cho job CI song song, ghi log đầy đủ ra go-test.log.
#
#   go-test-shard.sh <gói> <tổng số phần> <phần thứ (1..N)>
#       Chia các test cấp cao nhất của một gói nặng theo vòng tròn (thứ tự tên cố định),
#       mỗi job chạy một phần. Gộp đủ N phần thì phủ hết mọi test của gói.
#   go-test-shard.sh rest
#       Chạy mọi gói KHÔNG nằm trong SHARDED_PKGS (gói mới thêm tự rơi vào đây).
set -euo pipefail

# Gói được chia nhỏ; phải khớp với matrix trong .github/workflows/be-ci.yaml.
SHARDED_PKGS="./internal/service ./internal/router ./internal/database"
LOG=go-test.log

if [ "${1:-}" = "rest" ]; then
  mod=$(go list -m)
  exclude=$(for p in $SHARDED_PKGS; do echo "$mod/${p#./}"; done)
  pkgs=$(go list ./... | grep -vxF "$exclude")
  echo "Chạy $(echo "$pkgs" | wc -l | tr -d ' ') gói còn lại"
  # shellcheck disable=SC2086 # tách danh sách gói thành từng tham số
  set -- -count=1 -timeout 25m -v $pkgs
else
  pkg=${1:?thiếu gói} total=${2:?thiếu tổng số phần} idx=${3:?thiếu phần thứ}
  case " $SHARDED_PKGS " in *" $pkg "*) ;; *) echo "::error::$pkg không có trong SHARDED_PKGS"; exit 1 ;; esac
  names=$(go test -list '^Test' "$pkg" | grep -E '^Test' | LC_ALL=C sort |
    awk -v n="$total" -v i="$idx" '(NR - 1) % n == i - 1')
  if [ -z "$names" ]; then
    echo "::error::Phần $idx/$total của $pkg không có test nào"
    exit 1
  fi
  echo "Phần $idx/$total của $pkg: $(echo "$names" | wc -l | tr -d ' ') test cấp cao nhất"
  set -- -count=1 -timeout 25m -v -run "^($(echo "$names" | paste -sd'|' -))\$" "$pkg"
fi

set +e
go test "$@" > "$LOG" 2>&1
rc=$?
set -e
grep -E '^(ok|FAIL|panic)|--- FAIL' "$LOG" || true
if [ "$rc" -ne 0 ]; then
  grep -B2 -A20 -- '--- FAIL' "$LOG" | head -200 || true
  # Lỗi biên dịch/panic không có dòng '--- FAIL': in đuôi log để thấy nguyên nhân.
  tail -50 "$LOG"
fi
exit "$rc"
