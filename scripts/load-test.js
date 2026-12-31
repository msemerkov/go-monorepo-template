import http from 'k6/http';
import { check } from 'k6';

const { ENDPOINT, ROUTE } = __ENV;
if (!/^127\.0\.0\.1:[1-9]\d{0,4}$/.test(ENDPOINT) || Number(ENDPOINT.split(':')[1]) > 65535 ||
    !['healthz', 'system/status'].includes(ROUTE)) {
  throw new Error('Invalid local scenario');
}

export const options = {
  maxRedirects: 0,
  thresholds: { checks: ['rate==1'], http_req_failed: ['rate==0'] },
};

export default function () {
  const response = http.get(`http://${ENDPOINT}/api/${ROUTE}`, { redirects: 0, timeout: '2s' });
  check(response, {
    healthy: (r) => r.status === 200 && (ROUTE === 'healthz' || r.json('healthy') === true),
  });
}

export function handleSummary({ metrics }) {
  const { checks, http_reqs, http_req_failed, http_req_duration } = metrics;
  return { stdout: JSON.stringify({ checks, http_reqs, http_req_failed, http_req_duration }) };
}
