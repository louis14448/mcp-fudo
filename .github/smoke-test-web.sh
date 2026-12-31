#!/usr/bin/env bash
# Starts the web image as compose.example.yml does, with an invented config and
# a fake Claude, then checks who gets in and prints one report.
# Usage: .github/smoke-test-web.sh IMAGE
set -euo pipefail

image=$1
dir=$(mktemp -d)
name=mcp-fudo-web-test-$$
trap 'docker rm -f "$name" > /dev/null 2>&1 || true; rm -rf "$dir"' EXIT
fail() {
  echo "$*" >&2
  docker logs "$name" >&2 || true
  exit 1
}

umask 077
mkdir "$dir/run" "$dir/reports"
cat > "$dir/config.yml" <<'YAML'
fudo:
  login: nobody@example
  password: invented
  base_url: http://127.0.0.1:9
web:
  listen: unix:/run/mcp-fudo/web.sock
  public_origin: https://host.example.ts.net:8443
  tailscale_user: owner@example.com
  claude_command: /claude
  claude_token_file: /claude-token
  chrome_command: chromium-headless-shell --no-sandbox
  reports_dir: /reports
YAML
echo invented-token > "$dir/token"

# Prints the events of a run whose one data call succeeded.
cat > "$dir/claude" <<'SH'
#!/bin/sh
cat > /dev/null
[ "$CLAUDE_CODE_OAUTH_TOKEN" = invented-token ] || exit 3
echo '{"type":"system","subtype":"init","apiKeySource":"none","model":"fake","tools":["StructuredOutput","mcp__fudo__get_sales"],"mcp_servers":[{"name":"fudo","status":"connected"}]}'
echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"a","name":"mcp__fudo__get_sales","input":{"t1":"2026-01-01"}}]}}'
echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","is_error":false,"content":[{"type":"text","text":"{}"}]}]}}'
echo '{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0,"structured_output":{"title":"Essai","period":"2026","summary":"Texte inventé","complete":true,"blocks":[],"notes":[]}}'
SH
chmod 700 "$dir/claude"

docker run -d --name "$name" --init --read-only --tmpfs /tmp:mode=1777 --network none \
  --cap-drop ALL --security-opt no-new-privileges --user "$(id -u):$(id -g)" \
  --security-opt label=disable \
  --mount "type=bind,src=$dir/config.yml,dst=/config.yml,readonly" \
  --mount "type=bind,src=$dir/token,dst=/claude-token,readonly" \
  --mount "type=bind,src=$dir/claude,dst=/claude,readonly" \
  --mount "type=bind,src=$dir/run,dst=/run/mcp-fudo" \
  --mount "type=bind,src=$dir/reports,dst=/reports" \
  "$image" > /dev/null

health=(docker exec "$name" /app/mcp-fudo-web --config /config.yml --health)
for _ in $(seq 50); do
  "${health[@]}" 2> /dev/null && break
  sleep 0.2
done
"${health[@]}" || fail "the app is not healthy"

[ "$(stat -c %a "$dir/run/web.sock")" = 600 ] || fail "the socket is open to other accounts"

# ask STATUS CURL_ARGUMENTS...: a request as tailscale serve sends it, then checked.
served=(-H 'X-Forwarded-Host: host.example.ts.net:8443')
owner=(-H 'Tailscale-User-Login: owner@example.com')
origin=(-H 'Origin: https://host.example.ts.net:8443')
ask() {
  local want=$1 got
  shift
  got=$(curl -s -m 10 -o "$dir/answer" -w '%{http_code}' --unix-socket "$dir/run/web.sock" "$@") || true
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
  pdf=$(find "$dir/reports" -name '*.pdf' -size +0 -print -quit)
  [ -n "$pdf" ] && break
  sleep 0.2
done
[ -n "$pdf" ] || fail "no PDF"
[ "$(head -c 5 "$pdf")" = %PDF- ] || fail "the PDF is not valid"
[ -n "$(find "$dir/reports" -name '*.html' -size +0 -print -quit)" ] || fail "no HTML report"

if docker logs "$name" 2>&1 | grep -q invented-token; then
  echo "the token is in the log" >&2
  exit 1
fi
echo "ok: access rules, one report in HTML and PDF"
