// K4: học viên vào phòng học trực tuyến đang diễn ra. Mỗi lượt gọi API vào phòng (kiểm quyền thành viên lớp,
// sức chứa, ghi người tham gia, ký token LiveKit), nghỉ 5 giây rồi vào lại, giống người dùng tải lại trang.
import http from 'k6/http';
import { check, sleep } from 'k6';
import { BASE, VUS, options as base, loginPool, authHeaders } from './lib/common.js';

export const options = base();

const SESSION = __ENV.K4_SESSION || '587089e4-6932-50cf-be72-53c579007f93';

export function setup() {
  return { tokens: loginPool(VUS) };
}

export default function (data) {
  const token = data.tokens[(__VU - 1) % data.tokens.length];
  const res = http.post(`${BASE}/api/livestream/${SESSION}/join`, '{}',
    { ...authHeaders(token), tags: { name: 'POST /livestream/:id/join' } });
  check(res, { 'join 200': (r) => r.status === 200, 'has token': (r) => r.status === 200 && !!r.json('data.token') });
  sleep(5);
}
