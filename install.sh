#!/usr/bin/env sh
set -eu
umask 077

COMPOSE_URL="https://forgejo.alexma.top/alexma233/composia/raw/branch/main/docker-compose.yaml"

prompt() {
  label=$1
  default=${2:-}
  if [ -n "$default" ]; then
    printf '%s [%s]: ' "$label" "$default" >&2
  else
    printf '%s: ' "$label" >&2
  fi
  IFS= read -r value
  printf '%s\n' "${value:-$default}"
}

prompt_secret() {
  label=$1
  printf '%s: ' "$label" >&2
  if [ -t 0 ]; then
    stty -echo
    trap 'stty echo' EXIT HUP INT TERM
    IFS= read -r value
    stty echo
    trap - EXIT HUP INT TERM
    printf '\n' >&2
  else
    IFS= read -r value
  fi
  printf '%s\n' "$value"
}

require_value() {
  name=$1
  value=$2
  if [ -z "$value" ]; then
    printf 'Error: %s cannot be empty.\n' "$name" >&2
    exit 1
  fi
  case "$value" in
    *"'"* | *"
"*)
      printf "Error: %s cannot contain a single quote or newline.\n" "$name" >&2
      exit 1
      ;;
  esac
}

require_identifier() {
  name=$1
  value=$2
  require_value "$name" "$value"
  case "$value" in
    *[!A-Za-z0-9._-]*)
      printf 'Error: %s may contain only letters, numbers, dot, underscore, and hyphen.\n' "$name" >&2
      exit 1
      ;;
  esac
}

require_url() {
  name=$1
  value=$2
  require_value "$name" "$value"
  case "$value" in
    http://?* | https://?*) ;;
    *) printf 'Error: %s must be an http:// or https:// URL.\n' "$name" >&2; exit 1 ;;
  esac
}

random_token() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex 32
  elif [ -r /dev/urandom ] && command -v od >/dev/null 2>&1; then
    od -An -N32 -tx1 /dev/urandom | tr -d ' \n'
    printf '\n'
  else
    printf 'Error: openssl or od with /dev/urandom is required.\n' >&2
    exit 1
  fi
}

socket_gid() {
  if stat -c '%g' /var/run/docker.sock >/dev/null 2>&1; then
    stat -c '%g' /var/run/docker.sock
  else
    stat -f '%g' /var/run/docker.sock
  fi
}

create_directories() {
  case "$ROLE" in
    controller)
      mkdir -p \
        "$INSTALL_DIR/config" \
        "$INSTALL_DIR/data/repo-controller" \
        "$INSTALL_DIR/data/state-controller" \
        "$INSTALL_DIR/data/logs"
      ;;
    agent)
      mkdir -p \
        "$INSTALL_DIR/config" \
        "$INSTALL_DIR/data/repo-agent" \
        "$INSTALL_DIR/data/state-agent"
      ;;
    all)
      mkdir -p \
        "$INSTALL_DIR/config" \
        "$INSTALL_DIR/data/repo-controller" \
        "$INSTALL_DIR/data/state-controller" \
        "$INSTALL_DIR/data/logs" \
        "$INSTALL_DIR/data/repo-agent" \
        "$INSTALL_DIR/data/state-agent"
      ;;
  esac
}

write_env() {
  cat > "$INSTALL_DIR/.env" <<EOF
COMPOSIA_CONFIG_DIR='$INSTALL_DIR/config'
COMPOSIA_CONTROLLER_REPO_DIR='$INSTALL_DIR/data/repo-controller'
COMPOSIA_CONTROLLER_STATE_DIR='$INSTALL_DIR/data/state-controller'
COMPOSIA_CONTROLLER_LOG_DIR='$INSTALL_DIR/data/logs'
COMPOSIA_AGENT_REPO_DIR='$INSTALL_DIR/data/repo-agent'
COMPOSIA_AGENT_STATE_DIR='$INSTALL_DIR/data/state-agent'
DOCKER_SOCK_GID=$DOCKER_SOCK_GID
EOF
  chmod 600 "$INSTALL_DIR/.env"
}

write_config() {
  case "$ROLE" in
    controller)
      cat > "$INSTALL_DIR/config/config.yaml" <<EOF
controller:
  listen_addr: ":7001"
  repo_dir: "/data/repo-controller"
  state_dir: "/data/state-controller"
  log_dir: "/data/logs"
  access_tokens:
    - name: "web"
      token: '$WEB_ACCESS_TOKEN'
      enabled: true
      web_login: true
  nodes:
    - id: '$NODE_ID'
      display_name: '$NODE_ID'
      enabled: true
      token: '$AGENT_TOKEN'
EOF
      ;;
    agent)
      cat > "$INSTALL_DIR/config/config.yaml" <<EOF
agent:
  controller_addr: '$AGENT_CONTROLLER_ADDR'
  node_id: '$NODE_ID'
  token: '$AGENT_TOKEN'
  repo_dir: '$INSTALL_DIR/data/repo-agent'
  state_dir: "/data/state-agent"
EOF
      ;;
    all)
      cat > "$INSTALL_DIR/config/config.yaml" <<EOF
controller:
  listen_addr: ":7001"
  repo_dir: "/data/repo-controller"
  state_dir: "/data/state-controller"
  log_dir: "/data/logs"
  access_tokens:
    - name: "web"
      token: '$WEB_ACCESS_TOKEN'
      enabled: true
      web_login: true
  nodes:
    - id: "main"
      display_name: "Main"
      enabled: true
      token: '$AGENT_TOKEN'
agent:
  controller_addr: "http://controller:7001"
  node_id: "main"
  token: '$AGENT_TOKEN'
  repo_dir: '$INSTALL_DIR/data/repo-agent'
  state_dir: "/data/state-agent"
EOF
      ;;
  esac
  chmod 600 "$INSTALL_DIR/config/config.yaml"
}

compose() {
  docker compose \
    --project-directory "$INSTALL_DIR" \
    --env-file "$INSTALL_DIR/.env" \
    -f "$INSTALL_DIR/docker-compose.yaml" \
    "$@"
}

print_compose_command() {
  printf "docker compose --project-directory '%s' --env-file '%s/.env' -f '%s/docker-compose.yaml'" \
    "$INSTALL_DIR" "$INSTALL_DIR" "$INSTALL_DIR"
  for argument in "$@"; do
    printf " '%s'" "$argument"
  done
  printf '\n'
}

printf '%s\n' \
  'Composia Docker Compose installer' \
  '' \
  'Choose one installation role:' \
  '  1) Controller (includes Web UI)' \
  '  2) Agent only' \
  '  3) Controller + Agent'
ROLE_CHOICE=$(prompt 'Role' '3')
case "$ROLE_CHOICE" in
  1 | controller) ROLE=controller ;;
  2 | agent) ROLE=agent ;;
  3 | all) ROLE=all ;;
  *) printf 'Error: invalid role.\n' >&2; exit 1 ;;
esac

INSTALL_DIR=$(prompt 'Absolute installation directory' "$PWD/composia")
require_value 'Installation directory' "$INSTALL_DIR"
case "$INSTALL_DIR" in
  /*) ;;
  *) printf 'Error: installation directory must be absolute.\n' >&2; exit 1 ;;
esac

command -v curl >/dev/null 2>&1 || { printf 'Error: curl is required.\n' >&2; exit 1; }
command -v docker >/dev/null 2>&1 || { printf 'Error: Docker is required.\n' >&2; exit 1; }
docker compose version >/dev/null 2>&1 || { printf 'Error: Docker Compose v2 is required.\n' >&2; exit 1; }
docker info >/dev/null 2>&1 || { printf 'Error: the Docker daemon is not available.\n' >&2; exit 1; }

if [ -e "$INSTALL_DIR/.env" ] || [ -e "$INSTALL_DIR/config/config.yaml" ] || [ -e "$INSTALL_DIR/docker-compose.yaml" ]; then
  printf 'Error: installation files already exist under %s. Nothing was changed.\n' "$INSTALL_DIR" >&2
  exit 1
fi

WEB_ACCESS_TOKEN=disabled
AGENT_CONTROLLER_ADDR=http://controller:7001
AGENT_TOKEN=disabled
NODE_ID=main
DOCKER_SOCK_GID=0

case "$ROLE" in
  controller)
    WEB_ACCESS_TOKEN=$(random_token)
    AGENT_TOKEN=$(random_token)
    NODE_ID=$(prompt 'Agent node ID to authorize' 'main')
    require_identifier 'Agent node ID' "$NODE_ID"
    ;;
  agent)
    AGENT_CONTROLLER_ADDR=$(prompt 'Controller URL reachable from the Agent container')
    NODE_ID=$(prompt 'Agent node ID' 'main')
    AGENT_TOKEN=$(prompt_secret 'Agent token')
    require_identifier 'Agent node ID' "$NODE_ID"
    ;;
  all)
    WEB_ACCESS_TOKEN=$(random_token)
    AGENT_TOKEN=$(random_token)
    ;;
esac

require_url 'Agent controller URL' "$AGENT_CONTROLLER_ADDR"
require_value 'Controller access token' "$WEB_ACCESS_TOKEN"
require_value 'Agent token' "$AGENT_TOKEN"

if [ "$ROLE" = agent ] || [ "$ROLE" = all ]; then
  [ -S /var/run/docker.sock ] || { printf 'Error: /var/run/docker.sock is required for the Agent.\n' >&2; exit 1; }
  DOCKER_SOCK_GID=$(socket_gid)
fi

case "$ROLE" in
  controller) SERVICES=controller ;;
  agent) SERVICES=agent ;;
  all) SERVICES='controller agent' ;;
esac

printf '\n%s\n' 'Execution plan (secrets are intentionally redacted):'
printf '  Role:             %s\n' "$ROLE"
printf '  Install directory: %s\n' "$INSTALL_DIR"
printf '  Services:         %s\n\n' "$SERVICES"
printf '%s\n' '  1. Create only the directories required by the selected role:'
case "$ROLE" in
  controller) printf "     mkdir -p '%s/config' '%s/data/repo-controller' '%s/data/state-controller' '%s/data/logs'\n" "$INSTALL_DIR" "$INSTALL_DIR" "$INSTALL_DIR" "$INSTALL_DIR" ;;
  agent) printf "     mkdir -p '%s/config' '%s/data/repo-agent' '%s/data/state-agent'\n" "$INSTALL_DIR" "$INSTALL_DIR" "$INSTALL_DIR" ;;
  all) printf "     mkdir -p '%s/config' '%s/data/repo-controller' '%s/data/state-controller' '%s/data/logs' '%s/data/repo-agent' '%s/data/state-agent'\n" "$INSTALL_DIR" "$INSTALL_DIR" "$INSTALL_DIR" "$INSTALL_DIR" "$INSTALL_DIR" "$INSTALL_DIR" ;;
esac
printf '%s\n' \
  "  2. curl -fL '$COMPOSE_URL' -o '$INSTALL_DIR/docker-compose.yaml.tmp', then rename it" \
  "  3. Generate '$INSTALL_DIR/.env' and config/config.yaml (mode 600; secrets redacted)"
printf '  4. '; print_compose_command config --quiet
# The unquoted expansion intentionally passes the selected service names as separate arguments.
# shellcheck disable=SC2086
printf '  5. '; print_compose_command pull --include-deps $SERVICES
# shellcheck disable=SC2086
printf '  6. '; print_compose_command up -d $SERVICES
# shellcheck disable=SC2086
printf '  7. '; print_compose_command ps $SERVICES
printf '%s\n' '  8. Print completion paths; never print secrets'
printf '\nNo package manager, firewall, Docker daemon, or system service settings will be changed.\n'

CONFIRM=$(prompt 'Execute this plan? [y/N]' 'N')
case "$CONFIRM" in
  y | Y | yes | YES) ;;
  *) printf 'Cancelled. Nothing was changed.\n'; exit 0 ;;
esac

printf '\n[1/8] Creating installation directories\n'
printf '+ create only the directories listed in step 1\n'
create_directories

printf '\n[2/8] Downloading the public Compose file\n'
printf "+ curl -fL '%s' -o '%s/docker-compose.yaml.tmp'\n" "$COMPOSE_URL" "$INSTALL_DIR"
curl -fL "$COMPOSE_URL" -o "$INSTALL_DIR/docker-compose.yaml.tmp"
mv "$INSTALL_DIR/docker-compose.yaml.tmp" "$INSTALL_DIR/docker-compose.yaml"
chmod 644 "$INSTALL_DIR/docker-compose.yaml"

printf '\n[3/8] Writing generated configuration\n'
printf "+ write '%s/.env' with mode 600 (secrets redacted)\n" "$INSTALL_DIR"
write_env
printf "+ write '%s/config/config.yaml' with mode 600 (secrets redacted)\n" "$INSTALL_DIR"
write_config

printf '\n[4/8] Validating the rendered Compose configuration\n'
printf '+ '; print_compose_command config --quiet
compose config --quiet

printf '\n[5/8] Pulling selected images\n'
# shellcheck disable=SC2086
printf '+ '; print_compose_command pull --include-deps $SERVICES
# shellcheck disable=SC2086
compose pull --include-deps $SERVICES

printf '\n[6/8] Starting selected services\n'
# shellcheck disable=SC2086
printf '+ '; print_compose_command up -d $SERVICES
# shellcheck disable=SC2086
compose up -d $SERVICES

printf '\n[7/8] Showing service status\n'
# shellcheck disable=SC2086
printf '+ '; print_compose_command ps $SERVICES
# shellcheck disable=SC2086
compose ps $SERVICES

printf '\n[8/8] Installation complete\n'
printf 'Configuration: %s/.env\n' "$INSTALL_DIR"
printf 'Runtime config: %s/config/config.yaml\n' "$INSTALL_DIR"
if [ "$ROLE" != agent ]; then
  printf 'Web UI: http://localhost:7001 (use the dedicated web API key in config.yaml; remote access requires HTTPS)\n'
fi
printf 'Secrets were not printed. Inspect the mode-600 configuration files (with sudo after container initialization) when transferring credentials to another node.\n'
