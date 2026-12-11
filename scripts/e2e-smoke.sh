#!/usr/bin/env bash
set -euo pipefail

expected_commit="$(git rev-parse --short HEAD)"
[ -n "${E2E_SERVICES:-}" ] || { echo "e2e: E2E_SERVICES is empty, run make e2e" >&2; exit 1; }
# gateway reports every service but itself, sorted by name.
expected_services="$(printf '%s\n' $E2E_SERVICES | grep -vx gateway | LC_ALL=C sort | jq -R . | jq -sc .)"

fail() {
  echo "e2e: $*" >&2
  exit 1
}

if [ "${E2E_WEB:-1}" = "1" ]; then
  web_addr="$(docker compose port web 8080 2>/dev/null)" || web_addr=""
  [ -n "$web_addr" ] || fail "стенд не поднят: сервис web проекта ${COMPOSE_PROJECT_NAME:-acme} не запущен, выполните make up"
  if [ -n "${E2E_EXPECT_WEB_ADDR:-}" ] && [ "$web_addr" != "$E2E_EXPECT_WEB_ADDR" ]; then
    fail "web опубликован на $web_addr, а E2E_EXPECT_WEB_ADDR=$E2E_EXPECT_WEB_ADDR"
  fi
  base_url="http://$web_addr"

  html="$(curl -fsS "$base_url/")" || fail "GET / failed"
  grep -q '<div id="root">' <<<"$html" || fail "GET / did not return the SPA shell"
else
  gateway_addr="$(docker compose port gateway 8080 2>/dev/null)" || gateway_addr=""
  [ -n "$gateway_addr" ] || fail "стенд не поднят: сервис gateway проекта ${COMPOSE_PROJECT_NAME:-acme} не запущен, выполните make up"
  if [ -n "${E2E_EXPECT_GATEWAY_ADDR:-}" ] && [ "$gateway_addr" != "$E2E_EXPECT_GATEWAY_ADDR" ]; then
    fail "gateway опубликован на $gateway_addr, а E2E_EXPECT_GATEWAY_ADDR=$E2E_EXPECT_GATEWAY_ADDR"
  fi
  base_url="http://$gateway_addr"

  curl -fsS "$base_url/api/healthz" >/dev/null || fail "GET /api/healthz failed"
fi

status=""
for _ in $(seq 1 30); do
  if status="$(curl -fsS "$base_url/api/system/status")" && [ "$(jq -r '.healthy' <<<"$status")" = "true" ]; then
    break
  fi
  sleep 1
done
[ -n "$status" ] || fail "GET /api/system/status failed"
echo "$status" | jq .

jq -e --arg commit "$expected_commit" --argjson names "$expected_services" '
  .healthy == true
  and ([.services[].name] == $names)
  and all(.services[]; .healthy == true and (.version // "") != "" and .commit == $commit)
' <<<"$status" >/dev/null || fail "system status does not match: expected healthy, services $expected_services, version set, commit $expected_commit"

echo "e2e: ok"
