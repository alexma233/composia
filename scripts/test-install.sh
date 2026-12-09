#!/usr/bin/env sh
set -eu

ROOT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
TEST_DIR=$(mktemp -d)
trap 'rm -rf "$TEST_DIR"' EXIT
mkdir -p "$TEST_DIR/bin"

cat > "$TEST_DIR/bin/curl" <<'EOF'
#!/usr/bin/env sh
while [ "$#" -gt 0 ]; do
  if [ "$1" = -o ]; then
    output=$2
    shift 2
  else
    shift
  fi
done
cp "$SOURCE_COMPOSE" "$output"
EOF

cat > "$TEST_DIR/bin/docker" <<'EOF'
#!/usr/bin/env sh
case "$*" in
  'compose version' | 'info') exit 0 ;;
  *) printf '%s\n' "$*" >> "$DOCKER_LOG" ;;
esac
EOF
chmod +x "$TEST_DIR/bin/curl" "$TEST_DIR/bin/docker"

INSTALL_DIR="$TEST_DIR/install"
printf '1\n%s\n\ny\n' "$INSTALL_DIR" | \
  PATH="$TEST_DIR/bin:$PATH" \
  SOURCE_COMPOSE="$ROOT_DIR/docker-compose.yaml" \
  DOCKER_LOG="$TEST_DIR/docker.log" \
  sh "$ROOT_DIR/install.sh" > "$TEST_DIR/output.log" 2> "$TEST_DIR/prompts.log"

[ -f "$INSTALL_DIR/docker-compose.yaml" ]
[ "$(stat -c '%a' "$INSTALL_DIR/.env")" = 600 ]
[ "$(stat -c '%a' "$INSTALL_DIR/config/config.yaml")" = 600 ]
grep -q '^controller:' "$INSTALL_DIR/config/config.yaml"
grep -q '^      web_login: true$' "$INSTALL_DIR/config/config.yaml"
grep -q 'Execution plan' "$TEST_DIR/output.log"
grep -q 'docker compose --project-directory' "$TEST_DIR/output.log"
grep -q 'config --quiet' "$TEST_DIR/docker.log"
grep -q 'up -d controller$' "$TEST_DIR/docker.log"

CANCEL_DIR="$TEST_DIR/cancelled"
printf '1\n%s\n\nn\n' "$CANCEL_DIR" | \
  PATH="$TEST_DIR/bin:$PATH" \
  SOURCE_COMPOSE="$ROOT_DIR/docker-compose.yaml" \
  DOCKER_LOG="$TEST_DIR/docker.log" \
  sh "$ROOT_DIR/install.sh" >/dev/null 2>&1
[ ! -e "$CANCEL_DIR" ]

AGENT_DIR="$TEST_DIR/agent"
if printf '2\n%s\ninvalid-controller-url\nmain\nagent-token\n' "$AGENT_DIR" | \
  PATH="$TEST_DIR/bin:$PATH" \
  SOURCE_COMPOSE="$ROOT_DIR/docker-compose.yaml" \
  DOCKER_LOG="$TEST_DIR/docker.log" \
  sh "$ROOT_DIR/install.sh" > "$TEST_DIR/agent-output.log" 2> "$TEST_DIR/agent-prompts.log"; then
  printf '%s\n' 'Error: invalid Agent controller URL was accepted.' >&2
  exit 1
fi
grep -q 'Agent controller URL must be an http:// or https:// URL' "$TEST_DIR/agent-prompts.log"
[ ! -e "$AGENT_DIR" ]

# Agent installs inspect the real socket's group, but all Docker commands remain mocked.
if [ -S /var/run/docker.sock ]; then
  ALL_DIR="$TEST_DIR/all"
  printf '3\n%s\ny\n' "$ALL_DIR" | \
    PATH="$TEST_DIR/bin:$PATH" SOURCE_COMPOSE="$ROOT_DIR/docker-compose.yaml" DOCKER_LOG="$TEST_DIR/docker.log" \
    sh "$ROOT_DIR/install.sh" >/dev/null 2>&1
  grep -q '^      web_login: true$' "$ALL_DIR/config/config.yaml"
  grep -q 'up -d controller agent$' "$TEST_DIR/docker.log"

  printf '2\n%s\nhttps://controller.example.com\nmain\nagent-token\ny\n' "$AGENT_DIR" | \
    PATH="$TEST_DIR/bin:$PATH" SOURCE_COMPOSE="$ROOT_DIR/docker-compose.yaml" DOCKER_LOG="$TEST_DIR/docker.log" \
    sh "$ROOT_DIR/install.sh" >/dev/null 2>&1
  grep -q '^agent:' "$AGENT_DIR/config/config.yaml"
  grep -q 'up -d agent$' "$TEST_DIR/docker.log"
fi

# Compose escapes dollar signs so the container shell, not Compose, expands the path.
INIT_COMMAND=$(awk '
  /^  init-perms-agent:$/ { in_service = 1; next }
  in_service && /^    volumes:/ { exit }
  in_service && /^        / {
    sub(/^        /, "")
    gsub(/\$\$/, "$")
    print
  }
' "$ROOT_DIR/docker-compose.yaml")
[ -n "$INIT_COMMAND" ]
(
  COMPOSIA_AGENT_REPO_DIR="$TEST_DIR/agent repo;\$(exit 1)"
  mkdir() {
    [ "$#" -eq 2 ] && [ "$1" = -p ] && [ "$2" = /data/state-agent ]
  }
  chown() {
    [ "$#" -eq 4 ] && [ "$1" = -R ] && [ "$2" = 65532:65532 ] &&
      [ "$3" = "$COMPOSIA_AGENT_REPO_DIR" ] && [ "$4" = /data/state-agent ]
  }
  eval "$INIT_COMMAND"
)

printf '%s\n' 'install script check passed'
