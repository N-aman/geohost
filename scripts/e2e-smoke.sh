#!/usr/bin/env bash
# GeoHost live end-to-end smoke & security regression test suite.
# Run on the production VM: bash scripts/e2e-smoke.sh
set -euo pipefail

BASE_URL="${GEOHOST_BASE_URL:-https://geohost.site}"
APP_URL="${GEOHOST_TEST_APP_URL:-https://bloomberg-terminal.geohost.site}"
APP_HOST="${APP_URL#https://}"
APP_HOST="${APP_HOST#http://}"
APP_HOST="${APP_HOST%%/*}"

PASS=0
FAIL=0

check() {
  local name="$1" expected="$2" actual="$3"
  if [[ "$actual" == "$expected" ]]; then
    echo "PASS: $name ($actual)"
    PASS=$((PASS + 1))
  else
    echo "FAIL: $name (expected=$expected actual=$actual)"
    FAIL=$((FAIL + 1))
  fi
}

check "service geohost active" "active" "$(systemctl is-active geohost)"
check "service nginx active" "active" "$(systemctl is-active nginx)"
check "service caddy active" "active" "$(systemctl is-active caddy)"
check "service docker active" "active" "$(systemctl is-active docker)"
check "healthz 200" "200" "$(curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/healthz)"
check "control-plane 200" "200" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/")"
check "dynamic app 200" "200" "$(curl -sS -o /dev/null -w '%{http_code}' "${APP_URL}/")"
check "direct origin blocked 403" "403" "$(curl -sS -o /dev/null -w '%{http_code}' --resolve geohost.site:443:127.0.0.1 -k https://geohost.site/)"
check "CSWSH origin blocked 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' -H 'Origin: https://evil.geohost.site' "${BASE_URL}/api/v1/projects/1/workspace/ws")"
check "admin CSRF blocked 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H 'Origin: https://evil.geohost.site' "${BASE_URL}/admin/approve")"
check "admin alerts auth 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/admin/alerts")"
check "admin backups auth 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/admin/backups")"
check "admin metrics auth 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/admin/metrics")"
check "admin doctor auth 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/admin/doctor")"
check "admin ops-events auth 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/admin/ops-events")"
check "admin incidents auth 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/admin/incidents")"
check "public status json 200" "200" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/api/v1/status")"
check "public status rss 200" "200" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/api/v1/status.xml")"
check "public templates 200" "200" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/api/v1/templates")"
check "password reset fails closed 503" "503" "$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{"email":"x@example.com"}' "${BASE_URL}/auth/password-reset/request")"
check "project config auth 401" "401" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/api/v1/projects/1/config")"
check "public badge SVG 200" "200" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/api/v1/badge/bloomberg-terminal.svg")"
RECEIPT_CODE=$(curl -sS -o /tmp/gh_receipt.json -w '%{http_code}' "${BASE_URL}/api/v1/receipt/bloomberg-terminal")
if [[ "${RECEIPT_CODE}" == "200" ]] || ([[ "${RECEIPT_CODE}" == "404" ]] && grep -q "no signed build receipt recorded yet" /tmp/gh_receipt.json); then
  echo "PASS: public receipt endpoint valid (${RECEIPT_CODE})"
  PASS=$((PASS + 1))
else
  echo "FAIL: public receipt endpoint unexpected (${RECEIPT_CODE})"
  FAIL=$((FAIL + 1))
fi
rm -f /tmp/gh_receipt.json
check "beacon.js 200" "200" "$(curl -sS -o /dev/null -w '%{http_code}' "${BASE_URL}/beacon.js")"
check "no x-powered-by leak" "0" "$(curl -sSI "${APP_URL}/" | grep -ic '^x-powered-by:' || true)"
check "HSTS header present" "1" "$(curl -sSI "${BASE_URL}/" | grep -ic '^strict-transport-security:' || true)"
check "CSP header present" "1" "$(curl -sSI "${BASE_URL}/" | grep -ic '^content-security-policy:' || true)"
check "Prometheus loopback up" "1" "$(curl -sS http://127.0.0.1:8080/internal/metrics | grep -c '^geohost_up 1$' || true)"

ASSET_PATH=$(curl -sS "${APP_URL}/" | grep -oE '/_next/static/[^"'\'' >]+\.(css|js)' | head -n 1 || true)
if [[ -n "$ASSET_PATH" ]]; then
  check "CDN-Cache-Control on asset" "1" "$(curl -sS -D - -o /dev/null -H "Host: ${APP_HOST}" "http://127.0.0.1:8081${ASSET_PATH}" | grep -ic '^cdn-cache-control:' || true)"
fi

echo "=== E2E SUMMARY: PASS=${PASS} FAIL=${FAIL} ==="
test "${FAIL}" -eq 0
