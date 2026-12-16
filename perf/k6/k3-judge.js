// K3: học viên nộp bài code Python, máy chấm Judge0 chạy đủ 20 test rồi mới trả kết quả.
// Mỗi học viên nộp một bài mỗi 10 giây, dưới giới hạn 10 lần/phút/người của route nộp bài.
import http from 'k6/http';
import { check, sleep } from 'k6';
import { Rate } from 'k6/metrics';
import { BASE, ORIGIN, VUS, options as base, loginPool, authHeaders, uuidv4 } from './lib/common.js';

export const options = base();

const LESSON = __ENV.K3_LESSON || '0891989d-737e-5249-92f2-099d8d413115';
const EXERCISE = __ENV.K3_EXERCISE || 'a0000000-0000-4000-8000-00000000e001';
const accepted = new Rate('judge_accepted');

export function setup() {
  return { tokens: loginPool(VUS) };
}

export default function (data) {
  const token = data.tokens[(__VU - 1) % data.tokens.length];
  const body = JSON.stringify({
    request_id: uuidv4(), language: 'python',
    // Thêm chú thích theo VU/lượt để mỗi bài nộp là mã nguồn khác nhau.
    code: `# vu ${__VU} iter ${__ITER}\nn = int(input())\nprint(n * (n + 1) // 2)\n`,
  });
  const res = http.post(`${BASE}/api/lessons/${LESSON}/exercises/${EXERCISE}/submit`, body,
    { ...authHeaders(token, { Origin: ORIGIN }), tags: { name: 'POST submit (20 test)' }, timeout: '120s' });
  const ok = res.status === 200 && res.json('data.status') === 'ACCEPTED' && res.json('data.passed') === 20;
  accepted.add(ok);
  check(res, { 'submit 200': (r) => r.status === 200, 'accepted 20/20': () => ok });
  sleep(10);
}
