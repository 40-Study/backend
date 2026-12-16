// K2: học viên đang xem video, trình phát gửi tiến độ mỗi 10 giây (như web thật).
import http from 'k6/http';
import { check, sleep } from 'k6';
import { BASE, VUS, options as base, loginPool, authHeaders, lessons, pick } from './lib/common.js';

export const options = base();

export function setup() {
  return { tokens: loginPool(VUS) };
}

export default function (data) {
  const token = data.tokens[(__VU - 1) % data.tokens.length];
  const secs = 10 * (__ITER + 1);
  const res = http.put(`${BASE}/api/lessons/${pick(lessons)}/progress`,
    JSON.stringify({ status: 'in_progress', video_watched_seconds: Math.min(secs, 86400) }),
    { ...authHeaders(token), tags: { name: 'PUT /lessons/:id/progress' } });
  check(res, { 'progress 200': (r) => r.status === 200 });
  sleep(10);
}
