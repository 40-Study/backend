#!/usr/bin/env bash
# Chạy toàn bộ bộ đo tải K1-K4 theo từng bậc VU, mỗi bậc một lần chạy k6 riêng, kèm ghi tài nguyên.
#   bash perf/run_all.sh <thư_mục_kết_quả> [lượt]
# Yêu cầu: backend đã chạy ở BASE_URL trên DB local đã nạp seed + perf/fixtures.sql, TRUSTED_PROXIES gồm 127.0.0.1.
set -uo pipefail
cd "$(dirname "$0")"
OUT="${1:?thư mục kết quả}"; RUN="${2:-1}"
K6="${K6:-k6}"
DURATION="${DURATION:-2m}"
mkdir -p "$OUT"

declare -A LEVELS=(
  [k1-catalog]="10 50 100 200"
  [k2-progress]="10 50 100 200"
  [k3-judge]="1 5 10 20"
  [k4-live-join]="10 50 100 200"
)

for s in k1-catalog k2-progress k3-judge k4-live-join; do
  for v in ${LEVELS[$s]}; do
    tag="${s}_vu${v}_run${RUN}"
    echo "=== $tag ($(date +%T))"
    rm -f "$OUT/$tag.res.csv.stop"
    python sample_resources.py "$OUT/$tag.res.csv" 5 &
    sampler=$!
    (cd k6 && "$K6" run -q -e VUS="$v" -e DURATION="$DURATION" \
        --summary-export "../$OUT/$tag.json" "$s.js" > "../$OUT/$tag.log" 2>&1)
    echo "k6 exit $?"
    # setup_data chứa access token của các tài khoản đo: xoá trước khi lưu/commit kết quả.
    python -c "import json,sys; p=sys.argv[1]; d=json.load(open(p,encoding='utf-8')); d.pop('setup_data',None); json.dump(d,open(p,'w',encoding='utf-8'),indent=1)" "$OUT/$tag.json" || true
    touch "$OUT/$tag.res.csv.stop"; wait "$sampler"; rm -f "$OUT/$tag.res.csv.stop"
    sleep 20   # cho backend/DB/Judge0 trở về trạng thái nghỉ giữa các bậc
  done
done
echo "XONG $(date +%T)"
