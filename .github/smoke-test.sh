#!/usr/bin/env bash
# Starts the image with an invented config and checks its MCP answers.
# Usage: .github/smoke-test.sh IMAGE
set -euo pipefail

image=$1
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT

# Mode 600, like a real config: only --user makes it readable in the container.
umask 077
cat > "$dir/config.yml" <<'YAML'
fudo:
  login: nobody@example
  password: invented
  base_url: http://127.0.0.1:9
YAML

answers=$(
  printf '%s\n' \
    '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"smoke-test","version":"0"}}}' \
    '{"jsonrpc":"2.0","method":"notifications/initialized"}' \
    '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' |
    timeout 120 docker run --rm -i --network none --read-only --cap-drop ALL \
      --user "$(id -u):$(id -g)" \
      --mount "type=bind,src=$dir/config.yml,dst=/config.yml,readonly" \
      "$image"
) || {
  echo "docker run failed or timed out, answers: $answers" >&2
  exit 1
}

jq -es '
  (map(select(.id == 1))[0].result.serverInfo.name == "mcp-fudo") and
  (map(select(.id == 2))[0].result.tools | length > 0)
' <<< "$answers" > /dev/null || {
  echo "unexpected answers: $answers" >&2
  exit 1
}
echo "ok: $(jq -rs 'map(select(.id == 2))[0].result.tools | length' <<< "$answers") tools"
