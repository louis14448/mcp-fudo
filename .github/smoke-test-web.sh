#!/usr/bin/env bash
# Starts the web image with compose.example.yml, an invented config and a fake
# Claude, then checks who gets in and prints one report.
# Usage: .github/smoke-test-web.sh IMAGE
set -euo pipefail

image=$1
root=$(cd "$(dirname "$0")/.." && pwd)
dir=$(mktemp -d)
cd "$dir"
export COMPOSE_PROJECT_NAME=mcp-fudo-web-test-$$
trap 'docker compose down > /dev/null 2>&1 || true; rm -rf "$dir"' EXIT
fail() {
  echo "$*" >&2
  docker compose logs >&2 || true
  exit 1
}

umask 077
mkdir -p run reports home/.local/bin home/.local/share/claude
cp "$root/compose.example.yml" compose.yml
printf 'HOST_HOME=%s\nHOST_USER=%s:%s\n' "$dir/home" "$(id -u)" "$(id -g)" > .env
# Only what a test needs: the local image, no network, and SELinux out of the way.
cat > compose.override.yml <<YAML
services:
  web:
    image: $image
    pull_policy: never
    network_mode: none
    security_opt: ["label=disable"]
YAML
cat > config.yml <<YAML
fudo:
  login: nobody@example
  password: invented
  base_url: http://127.0.0.1:9
web:
  listen: unix:/run/mcp-fudo/web.sock
  public_origin: https://host.example.ts.net:8443
  tailscale_user: owner@example.com
  claude_command: $dir/home/.local/bin/claude
  claude_token_file: /claude-token
  chrome_command: chromium-headless-shell --no-sandbox
  reports_dir: /reports
YAML
echo invented-token > claude-token

# Prints the events of a run whose one data call succeeded.
cat > home/.local/bin/claude <<'SH'
#!/bin/sh
cat > /dev/null
[ "$CLAUDE_CODE_OAUTH_TOKEN" = invented-token ] || exit 3
echo '{"type":"system","subtype":"init","apiKeySource":"none","model":"fake","tools":["StructuredOutput","mcp__fudo__get_sales"],"mcp_servers":[{"name":"fudo","status":"connected"}]}'
echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"mcp__fudo__get_sales","input":{"t1":"2026-01-01"}}]}}'
echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":false,"content":[{"type":"text","text":"{}"}]}]}}'
echo '{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0,"structured_output":{"title":"Essai","period":"2026","summary":"Texte inventé","complete":true,"blocks":[],"notes":[]}}'
SH
chmod 700 home/.local/bin/claude

timeout 60 docker compose up -d --wait 2> /dev/null || fail "the app is not healthy"

[ "$(stat -c %a run/web.sock)" = 600 ] || fail "the socket is open to other accounts"

# ask STATUS CURL_ARGUMENTS...: a request as tailscale serve sends it, then checked.
served=(-H 'X-Forwarded-Host: host.example.ts.net:8443')
owner=(-H 'Tailscale-User-Login: owner@example.com')
origin=(-H 'Origin: https://host.example.ts.net:8443')
ask() {
  local want=$1 got
  shift
  got=$(curl -s -m 10 -o answer -w '%{http_code}' --unix-socket run/web.sock "$@") || true
  [ "$got" = "$want" ] || fail "status $got, want $want: $*"
}
ask 200 "${served[@]}" "${owner[@]}" http://localhost/
ask 403 "${served[@]}" http://localhost/
ask 403 "${served[@]}" -H 'Tailscale-User-Login: other@example.com' http://localhost/
ask 403 "${served[@]}" "${owner[@]}" -H 'Tailscale-User-Login: other@example.com' http://localhost/
ask 403 "${owner[@]}" http://localhost/
ask 403 "${owner[@]}" -H 'X-Forwarded-Host: evil.example' http://localhost/
ask 403 "${served[@]}" "${owner[@]}" http://evil.example/
ask 403 "${served[@]}" "${owner[@]}" -H 'Origin: https://evil.example' -d '{}' http://localhost/api/run

ask 202 "${served[@]}" "${owner[@]}" "${origin[@]}" -H 'Content-Type: application/json' \
  -d '{"question":"Essai ?","model":"sonnet"}' http://localhost/api/run
for _ in $(seq 150); do
  pdf=$(find reports -name '*.pdf' -size +0 -print -quit)
  [ -n "$pdf" ] && break
  sleep 0.2
done
[ -n "$pdf" ] || fail "no PDF"
[ "$(head -c 5 "$pdf")" = %PDF- ] || fail "the PDF is not valid"
[ -n "$(find reports -name '*.html' -size +0 -print -quit)" ] || fail "no HTML report"

answer=$(echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"smoke-test","version":"0"}}}' |
  timeout 20 docker compose exec -T web /app/mcp-fudo-server --config /config.yml 2> /dev/null) || fail "the MCP server failed"
[[ $answer == *'"name":"mcp-fudo"'* ]] || fail "unexpected MCP answer: $answer"

seen=$(docker compose logs 2>&1; docker inspect "$(docker compose ps -q web)")
if [[ $seen == *invented-token* ]]; then
  echo "the token is in the log or in the container settings" >&2
  exit 1
fi
echo "ok: access rules, one report in HTML and PDF, MCP server"
