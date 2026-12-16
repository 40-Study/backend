// K1: khách duyệt danh mục khoá học (không đăng nhập).
// Mỗi lượt: mở trang danh sách khoá học rồi mở trang chi tiết một khoá ngẫu nhiên, nghỉ THINK giây (mặc định 1)
// giữa hai thao tác. THINK=0 để đo thông lượng tối đa.
import http from 'k6/http';
import { check, sleep } from 'k6';
import { BASE, options as base, slugs, pick } from './lib/common.js';

export const options = base();
const THINK = parseFloat(__ENV.THINK || "1");

export default function () {
  const list = http.get(`${BASE}/api/courses?page=1&limit=12`, { tags: { name: 'GET /courses' } });
  check(list, { 'list 200': (r) => r.status === 200 });
  sleep(THINK);
  const detail = http.get(`${BASE}/api/courses/slug/${pick(slugs)}`, { tags: { name: 'GET /courses/slug/:slug' } });
  check(detail, { 'detail 200': (r) => r.status === 200 });
  sleep(THINK);
}
