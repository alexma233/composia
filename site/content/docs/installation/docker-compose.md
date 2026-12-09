---
title: "Docker Compose"
date: '2026-05-26T00:00:00+08:00'
weight: 20
---

The interactive installer deploys the Controller (including the Web UI), the Agent, or both. It uses the canonical [`docker-compose.yaml`](https://forgejo.alexma.top/alexma233/composia/src/branch/main/docker-compose.yaml).

Upgrading an existing `web` service? See [Migrate from the Standalone Web UI](../migrate-web/).

## Interactive installer

Download the installer as a file so you can inspect it before execution. Do not pipe it directly into a shell:

```bash
curl -fLO https://forgejo.alexma.top/alexma233/composia/raw/branch/main/install.sh
less install.sh
sh install.sh
```

The installer:

1. asks which role to install and collects the required configuration;
2. prints every directory, download, generated file, container command, and Compose command before making changes;
3. redacts secrets from the plan and terminal output;
4. waits for one explicit confirmation;
5. executes and labels every step.

It does not install Docker, alter the firewall, or create system services. Generated secrets, including the Web API key, remain in mode-`600` configuration files.

The manual instructions below remain available if you prefer to create every file yourself.

## Manual installation

### Download the files

You do not need to clone the whole repository for a Docker Compose install. Download the compose file and environment template:

```bash
curl -LO https://forgejo.alexma.top/alexma233/composia/raw/branch/main/docker-compose.yaml
curl -L https://forgejo.alexma.top/alexma233/composia/raw/branch/main/.env.example -o .env
```

Edit `.env` before starting the stack. The template is grouped by role; for the all-in-one stack, keep all groups. See [Configuration](../configuration/) for the meaning of each variable.

Find the Docker socket group ID on the host:

```bash
stat -c '%g' /var/run/docker.sock
```

Set `DOCKER_SOCK_GID` to that value.

### Agent repository path

`COMPOSIA_AGENT_REPO_DIR` is mounted as:

```yaml
- ${COMPOSIA_AGENT_REPO_DIR}:${COMPOSIA_AGENT_REPO_DIR}
```

The host path and container path must be the same. The agent invokes the host Docker daemon, and the host Docker daemon resolves bind mounts from the host filesystem. If the service repository is mounted at a different path inside the agent container, Docker Compose can generate host paths that do not exist.

Use the same absolute path on both sides, for example:

```bash
COMPOSIA_AGENT_REPO_DIR=/data/repo-agent
```

Set `agent.repo_dir` in `config.yaml` to the same absolute path.

### Basic `config.yaml`

Create `config.yaml` inside `COMPOSIA_CONFIG_DIR`. The Docker Compose file mounts this directory at `/app/configs`.

```yaml {filename="config.yaml"}
controller:
  listen_addr: ":7001"
  repo_dir: "/data/repo-controller"
  state_dir: "/data/state-controller"
  log_dir: "/data/logs"
  access_tokens:
    - name: "web"
      token: "REPLACE_WITH_WEB_ACCESS_TOKEN"
      enabled: true
      web_login: true
  nodes:
    - id: "main"
      display_name: "Main"
      enabled: true
      token: "REPLACE_WITH_MAIN_AGENT_TOKEN"
agent:
  controller_addr: "http://controller:7001"
  node_id: "main"
  token: "REPLACE_WITH_MAIN_AGENT_TOKEN"
  repo_dir: "/data/repo-agent"
  state_dir: "/data/state-agent"
```

Generate a dedicated Web API key and use it as the `token` on the `web_login: true` entry. Use a different token for CLI and automation.

```bash
openssl rand -hex 32
```

### Start

```bash
docker compose up -d
docker compose ps
```

Open the Web UI at `http://localhost:7001` on the Controller host and sign in with the Web API key. For remote access, use an HTTPS reverse proxy that preserves the public `Host` header and supports WebSockets and streaming. See [Web access](../configuration/#web-access).

### Role split

The compose file is sectioned by role:

- **Controller stack**: `init-repo-controller`, `init-perms-controller`, `controller`.
- **Shared init**: `init-config-perms`.
- **Agent stack**: `init-perms-agent`, `agent`.

Start a single role by naming its main service. Compose starts that role's initialization dependencies automatically:

```bash
docker compose up -d controller
docker compose up -d agent
```

Run `docker compose up -d` for the all-in-one topology. A standalone Agent must use a Controller URL reachable from its container. Each Agent node needs its own Docker socket access.

For a split deployment, install the Controller first. Copy the generated Agent node token from `config/config.yaml` into the prompt on the corresponding Agent node. The Controller initialization container may change that file's owner to UID `65532`, so reading it later can require `sudo`.

## Images

Release images are published to Forgejo, GHCR, and Docker Hub:

| Component | Forgejo | GHCR | Docker Hub |
|-----------|---------|------|------------|
| CLI | `forgejo.alexma.top/alexma233/composia-cli` | `ghcr.io/alexma233/composia-cli` | `alexma233/composia-cli` |
| Controller | `forgejo.alexma.top/alexma233/composia-controller` | `ghcr.io/alexma233/composia-controller` | `alexma233/composia-controller` |
| Agent | `forgejo.alexma.top/alexma233/composia-agent` | `ghcr.io/alexma233/composia-agent` | `alexma233/composia-agent` |

Canary images are published only to Forgejo and GHCR.

## Common checks

- Controller cannot start: verify `config.yaml` exists under `COMPOSIA_CONFIG_DIR` and that required controller paths exist or can be created.
- Agent cannot use Docker: verify `DOCKER_SOCK_GID` matches `/var/run/docker.sock` on the host.
- Web sign-in fails: use a key configured with `web_login: true`. For remote access, verify the browser is using HTTPS and the proxy preserves the public `Host`.
