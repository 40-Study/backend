// Phần dùng chung cho các kịch bản đo tải ForteX.
import http from 'k6/http';
import { SharedArray } from 'k6/data';
import { fail } from 'k6';

export const BASE = __ENV.BASE_URL || 'http://localhost:5000';
export const ORIGIN = __ENV.ORIGIN || 'http://localhost:3000';
export const PASSWORD = __ENV.PERF_PASSWORD || 'Demo@123';
export const VUS = parseInt(__ENV.VUS || '10', 10);
export const DURATION = __ENV.DURATION || '2m';

const lines = (path) => open(path).split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
export const students = new SharedArray('students', () => lines('../data/students.txt'));
export const lessons = new SharedArray('lessons', () => lines('../data/lessons.txt'));
export const slugs = new SharedArray('slugs', () => lines('../data/slugs.txt'));

// Ngưỡng rỗng chỉ để k6 tách riêng số liệu của pha đo (scenario main), không tính các lần đăng nhập ở setup().
export function options(extra = {}) {
  return {
    scenarios: {
      main: { executor: 'constant-vus', vus: VUS, duration: DURATION, gracefulStop: '120s' },
    },
    setupTimeout: '10m',
    summaryTrendStats: ['avg', 'min', 'med', 'p(90)', 'p(95)', 'p(99)', 'max'],
    thresholds: {
      'http_req_duration{scenario:main}': ['max>=0'],
      'http_req_failed{scenario:main}': ['rate>=0'],
      'http_reqs{scenario:main}': ['count>=0'],
    },
    ...extra,
  };
}

// Mỗi học viên đăng nhập từ một IP riêng (qua X-Forwarded-For, backend tin proxy 127.0.0.1 giống khi
// đứng sau nginx), nên giới hạn 5 lần/phút/IP của /login không chặn bước chuẩn bị.
function deviceId(i) {
  return `7b0f6a52-1111-4c2a-9a55-${String(i + 1).padStart(12, '0')}`;
}

export function login(i) {
  const email = students[i % students.length];
  const res = http.post(`${BASE}/api/auth/login`, JSON.stringify({
    email, password: PASSWORD,
    device_info: { device_id: deviceId(i), device_name: 'k6-perf', os: 'linux' },
  }), {
    headers: { 'Content-Type': 'application/json', 'X-Forwarded-For': `10.77.${Math.floor(i / 250)}.${(i % 250) + 1}` },
    tags: { name: 'setup_login' },
  });
  if (res.status !== 200) fail(`login ${email} -> ${res.status} ${res.body}`);
  const direct = res.json('data.access_token');
  if (direct) return direct;
  // Tài khoản có nhiều vai: chọn vai STUDENT hệ thống như màn chọn vai trên web.
  const role = (res.json('data.roles') || []).find((r) => r.type === 'system' && r.role_name === 'STUDENT');
  if (!role) fail(`login ${email}: không có vai STUDENT`);
  const sel = http.post(`${BASE}/api/auth/select-role`, JSON.stringify({
    session_token: res.json('data.session_token'), role_id: role.id, role_type: 'system',
  }), {
    headers: { 'Content-Type': 'application/json', 'X-Forwarded-For': `10.77.${Math.floor(i / 250)}.${(i % 250) + 1}` },
    tags: { name: 'setup_select_role' },
  });
  const token = sel.status === 200 ? sel.json('data.access_token') : null;
  if (!token) fail(`select-role ${email} -> ${sel.status} ${sel.body}`);
  return token;
}

// Đăng nhập đủ số tài khoản cho số VU (mỗi VU một học viên riêng).
export function loginPool(n) {
  const count = Math.min(n, students.length);
  const tokens = [];
  for (let i = 0; i < count; i++) tokens.push(login(i));
  return tokens;
}

export function authHeaders(token, extra = {}) {
  return { headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json', ...extra } };
}

export function pick(arr) {
  return arr[Math.floor(Math.random() * arr.length)];
}

export function uuidv4() {
  return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, (c) => {
    const r = (Math.random() * 16) | 0;
    return (c === 'x' ? r : (r & 0x3) | 0x8).toString(16);
  });
}
