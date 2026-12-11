// ForgeCart load test (k6). Each virtual user registers once, then repeatedly
// browses the catalogue, adds to cart, checks out and reads its order/payment.
//
// Run against the docker-compose stack (no local k6 install needed):
//   make loadtest                      # 300 VUs for 2 minutes
//   VUS=50 DURATION=30s make loadtest
//
// Requires an admin account: ADMIN_EMAILS must contain ADMIN_EMAIL (default admin@forgecart.local).
import http from 'k6/http';
import { check, fail, sleep } from 'k6';
import { Trend } from 'k6/metrics';

// Time from checkout response until the event-driven saga (Kafka: order.created ->
// inventory.reserved -> payment created) has produced the order's payment.
const sagaLatency = new Trend('saga_order_to_payment_ms', true);

const BASE = __ENV.BASE_URL || 'http://localhost:8080';
const ADMIN_EMAIL = __ENV.ADMIN_EMAIL || 'admin@forgecart.local';
const PASSWORD = 'password123';

export const options = {
  scenarios: {
    shoppers: {
      executor: 'ramping-vus',
      startVUs: 0,
      stages: [
        { duration: '30s', target: Number(__ENV.VUS || 300) },
        { duration: __ENV.DURATION || '2m', target: Number(__ENV.VUS || 300) },
        { duration: '15s', target: 0 },
      ],
      gracefulRampDown: '30s',
    },
  },
  // Pass/fail gate: zero failed requests and every functional check passing.
  // Latency depends on the host; set P95_READ_MS / P95_CHECKOUT_MS to enforce limits.
  thresholds: Object.assign(
    { http_req_failed: ['rate==0'], checks: ['rate==1'] },
    __ENV.P95_READ_MS ? { 'http_req_duration{kind:read}': [`p(95)<${__ENV.P95_READ_MS}`] } : { 'http_req_duration{kind:read}': ['p(95)>=0'] },
    __ENV.P95_CHECKOUT_MS ? { 'http_req_duration{kind:checkout}': [`p(95)<${__ENV.P95_CHECKOUT_MS}`] } : { 'http_req_duration{kind:checkout}': ['p(95)>=0'] },
  ),
};

const json = { headers: { 'Content-Type': 'application/json' } };
const authed = (token) => ({ headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` } });

function login(email) {
  let res = http.post(`${BASE}/api/auth/register`,
    JSON.stringify({ email, password: PASSWORD, first_name: 'Load', last_name: 'Test' }),
    { ...json, responseCallback: http.expectedStatuses(201, 409), tags: { kind: 'auth' } });
  if (res.status === 409) {
    res = http.post(`${BASE}/api/auth/login`, JSON.stringify({ email, password: PASSWORD }), { ...json, tags: { kind: 'auth' } });
  }
  if (!res.json('token')) fail(`auth failed for ${email}: ${res.status} ${res.body}`);
  return res.json('token');
}

export function setup() {
  const admin = login(ADMIN_EMAIL);
  const products = [];
  for (let i = 0; i < 5; i++) {
    const res = http.post(`${BASE}/api/products`,
      JSON.stringify({ name: `Load Item ${i} ${Date.now()}`, description: 'k6', price: 9.99 + i, stock: 10000000 }),
      authed(admin));
    if (res.status !== 201) fail(`create product: ${res.status} ${res.body}`);
    products.push(res.json('id'));
  }
  return { products };
}

const tokens = {};

export default function (data) {
  const vu = __VU;
  if (!tokens[vu]) tokens[vu] = login(`k6-${vu}-${Date.now()}@load.test`);
  const p = authed(tokens[vu]);
  const productId = data.products[Math.floor(Math.random() * data.products.length)];

  const list = http.get(`${BASE}/api/products?limit=10`, { tags: { kind: 'read' } });
  check(list, { 'list products 200': (r) => r.status === 200 });

  const product = http.get(`${BASE}/api/products/${productId}`, { tags: { kind: 'read' } });
  check(product, { 'get product 200': (r) => r.status === 200 });

  const add = http.post(`${BASE}/api/cart/items`, JSON.stringify({ product_id: productId, quantity: 1 }), { ...p, tags: { kind: 'write' } });
  check(add, { 'add to cart 200': (r) => r.status === 200 && r.json('total') > 0 });

  const order = http.post(`${BASE}/api/orders`, JSON.stringify({ shipping_address: 'k6 street' }), { ...p, tags: { kind: 'checkout' } });
  check(order, { 'checkout 201': (r) => r.status === 201 && r.json('total') > 0 });

  if (order.status === 201) {
    const id = order.json('id');
    const got = http.get(`${BASE}/api/orders/${id}`, { ...p, tags: { kind: 'read' } });
    check(got, { 'get order 200': (r) => r.status === 200 });
    // The payment appears once inventory-service has reserved the stock (async).
    const started = Date.now();
    let pay;
    for (let i = 0; i < 60; i++) {
      pay = http.get(`${BASE}/api/payments/order/${id}`,
        { ...p, tags: { kind: 'poll' }, responseCallback: http.expectedStatuses(200, 404) });
      if (pay.status === 200) break;
      sleep(0.25);
    }
    if (pay.status === 200) sagaLatency.add(Date.now() - started);
    check(pay, { 'saga created payment with order total': (r) => r.status === 200 && Math.abs(r.json('amount') - order.json('total')) < 0.005 });
  }

  sleep(1);
}
