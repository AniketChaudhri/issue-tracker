// Load test. Run from the repo root (uses the Compose network, talks to nginx):
//
//   docker run --rm -i --network issue-tracker_default -e BASE=http://nginx grafana/k6 run - < k6/load.js
//
// Scenarios:
//   browse - normal users: list, open an issue, search. Always on.
//   flood  - one "script user" hammering deep, expensive list pages. Enable with -e FLOOD=1.
//
// Watch Grafana (http://localhost:3000) while it runs.
import http from "k6/http";
import { check, sleep } from "k6";

const BASE = __ENV.BASE || "http://nginx";
const DURATION = __ENV.DURATION || "1m";
const humans = ["alice", "bob", "carol", "dave", "erin"];
const components = ["editor", "search", "auth", "billing", "api"];

const scenarios = {
  browse: { executor: "constant-vus", vus: 10, duration: DURATION, exec: "browse" },
};
if (__ENV.FLOOD) {
  scenarios.flood = {
    executor: "constant-arrival-rate", rate: Number(__ENV.FLOOD_RATE || 50), timeUnit: "1s",
    duration: DURATION, preAllocatedVUs: 50, maxVUs: 500, exec: "flood",
  };
}

export const options = {
  scenarios,
  thresholds: {
    // Only human traffic has an SLO; the flood is allowed to suffer.
    "http_req_duration{scenario:browse}": ["p(95)<500"],
    "http_req_failed{scenario:browse}": ["rate<0.01"],
  },
};

const auth = (user) => ({ headers: { Authorization: `Bearer dev-${user}`, "Content-Type": "application/json" } });
const pick = (xs) => xs[Math.floor(Math.random() * xs.length)];

export function browse() {
  const p = auth(pick(humans));
  const list = http.get(`${BASE}/api/v1/issues?limit=25`, { ...p, tags: { name: "list" } });
  check(list, { "list 200": (r) => r.status === 200 });
  const issues = list.status === 200 ? list.json("issues") : [];
  if (issues.length) {
    const id = pick(issues).id;
    check(http.get(`${BASE}/api/v1/issues/${id}`, { ...p, tags: { name: "get" } }), { "get 200": (r) => r.status === 200 });
  }
  const s = http.post(`${BASE}/api/v1/search`, JSON.stringify({ query: `status:open component:${pick(components)}` }), { ...p, tags: { name: "search" } });
  check(s, { "search 200": (r) => r.status === 200 });
  sleep(1);
}

export function flood() {
  // Deep OFFSET + COUNT(*) on a big table: each call holds a DB connection for a long time.
  const offset = Math.floor(Math.random() * 500000);
  http.get(`${BASE}/api/v1/issues?component=${pick(components)}&offset=${offset}&limit=100`, { ...auth("scriptbot"), tags: { name: "flood" } });
}
