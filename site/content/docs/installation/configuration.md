---
title: "Configuration"
date: '2026-05-26T00:00:00+08:00'
weight: 40
---

This page covers installation-level configuration: controller config, agent config, Web access, and age key setup.

Service definitions live in `composia-meta.yaml`. See [Service Guide](/docs/guide/service/) for that file.

## Config file shape

The controller and agent use the same YAML file format. A file may contain either section or both:

```yaml
controller:
  # controller settings

agent:
  # agent settings
```

At least one of `controller` or `agent` must be present.

When the same config file contains both sections, the local agent is treated as the built-in node:

- `agent.node_id` must be `main`.
- `controller.nodes` must include an entry with `id: main`.
- `controller.repo_dir` and `agent.repo_dir` must not be the same path.

Set `controller.remote_config.enabled` to `true` only when you want the authenticated CLI and Web UI to edit the whitelist-only controller configuration projection. The controller configuration directory must be writable by the controller process; the default Docker Compose deployment mounts it writable for this opt-in feature.

The editor exposes a fake YAML document, not the full configuration. Omitted editable fields keep their current values, while unknown fields, YAML aliases, merge keys, node additions/removals, and all secret or credential fields are rejected. Updates use a file revision and an atomic replacement; a successful response means the new configuration passed validation and a reload was queued. The controller switches to the new configuration only after validating it and updating the node and service indexes together. A rejected edit restores the previous file unless it was edited again. Reload keeps the listener, database, and workers running. Revoked credentials lose their active streams and terminals. Changes to the listen address or storage paths still require a restart.

## Full config template

This template shows every supported installation-level key. It is a shape reference, not a copy-paste default. Remove sections you do not use, remove empty list items, and use either inline values or `_file` values for each secret-like field.

```yaml {filename="config.yaml"}
controller:
  listen_addr: ":7001"
  repo_dir: "/data/repo-controller"
  state_dir: "/data/state-controller"
  log_dir: "/data/logs"

  # The Web UI and CLI fake-YAML editor is disabled unless explicitly enabled.
  remote_config:
    enabled: false

  access_tokens:
    - name: "web"
      token: "REPLACE_WITH_WEB_ACCESS_TOKEN"
      token_file: ""
      enabled: true
      web_login: true
      comment: "Web UI access token"

  nodes:
    - id: "main"
      display_name: "Main"
      enabled: true
      public_ipv4: ""
      public_ipv6: ""
      token: "REPLACE_WITH_MAIN_AGENT_TOKEN"
      token_file: ""

  git:
    remote_url: ""
    branch: "main"
    pull_interval: ""
    local_first: true
    author_name: "Composia"
    author_email: "composia@example.com"
    auth:
      username: ""
      token: ""
      token_file: ""

  backup:
    default_schedule: ""

  updates:
    default_check_schedule: ""
    auto_apply: false
    backup_before_update: true
    digest_pin: false
    semver:
      default_allow:
        - patch
        - minor
    forge_auth:
      github:
        url: "https://github.com"
        token: ""
        token_file: ""
        api_url: "https://api.github.com"
      gitlab:
        url: "https://gitlab.com"
        token: ""
        token_file: ""
        api_url: "https://gitlab.com/api/v4"
      forgejo:
        url: "https://forgejo.example.com"
        token: ""
        token_file: ""
        api_url: ""

  auto_deploy:
    infra: false
    services: false

  dns:
    cloudflare:
      api_token: ""
      api_token_file: ""
      zones: []
    alidns:
      access_key_id: ""
      access_key_id_file: ""
      access_key_secret: ""
      access_key_secret_file: ""
      security_token: ""
      security_token_file: ""
      region_id: ""
      zones: []
    dnspod:
      secret_id: ""
      secret_id_file: ""
      secret_key: ""
      secret_key_file: ""
      session_token: ""
      session_token_file: ""
      region: ""
      zones: []
    route53:
      access_key_id: ""
      access_key_id_file: ""
      secret_access_key: ""
      secret_access_key_file: ""
      session_token: ""
      session_token_file: ""
      region: ""
      profile: ""
      hosted_zone_id: ""
      zones: []
    huaweicloud:
      access_key_id: ""
      access_key_id_file: ""
      secret_access_key: ""
      secret_access_key_file: ""
      region_id: ""
      zones: []

  cloudflare_tunnel:
    account_id: ""
    api_token: ""
    api_token_file: ""
    tunnels:
      edge:
        tunnel_id: ""
        fallback_service: "http_status:404"
    nodes:
      main:
        tunnel: edge

  rustic:
    main_nodes:
      - "main"
    maintenance:
      forget_schedule: ""
      prune_schedule: ""

  secrets:
    provider: age
    identity_file: "/app/configs/age-identity.key"
    recipient_file: ""
    armor: true

  notifications:
    alertmanager:
      enabled: true
      listen_path: "/api/v1/alerts"
    smtp:
      enabled: false
      host: ""
      port: 587
      encryption: starttls
      username: ""
      password: ""
      password_file: ""
      from: ""
      to: []
      on: []
      task_sources: []
    telegram:
      enabled: false
      bot_token: ""
      bot_token_file: ""
      chat_id: ""
      on: []
      task_sources: []

agent:
  controller_addr: "http://controller:7001"
  controller_grpc: false
  controller_headers:
    - name: ""
      value: ""
      value_file: ""
  node_id: "main"
  token: "REPLACE_WITH_MAIN_AGENT_TOKEN"
  token_file: ""
  repo_dir: "/data/repo-agent"
  state_dir: "/data/state-agent"
  caddy:
    generated_dir: ""
```

Do not keep empty list items such as `controller_headers` with an empty `name`. They are shown only to document the supported object shape.

The web access token and main agent token must be different.

## Age key setup

`controller.secrets` is optional. Configure it only if you use Composia-managed encrypted secrets.

When `controller.secrets` is configured, `identity_file` is required. `recipient_file` is optional. If it is omitted, Composia derives the recipient from the private key.

Generate a private key:

```bash
age-keygen -o age-identity.key
```

Optional recipient file:

```bash
age-keygen -y age-identity.key > age-recipients.txt
```

Use the private key in config:

```yaml
secrets:
  provider: age
  identity_file: "/app/configs/age-identity.key"
```

Or use both files:

```yaml
secrets:
  provider: age
  identity_file: "/app/configs/age-identity.key"
  recipient_file: "/app/configs/age-recipients.txt"
```

`armor` is optional and defaults to `true`.

## Controller config reference

### Required keys

| Key | Type | Description |
|-----|------|-------------|
| `listen_addr` | `string` | Controller listen address, for example `":7001"` or `"127.0.0.1:7001"`. |
| `repo_dir` | `string` | Desired-state Git repository path. |
| `state_dir` | `string` | Controller state path. |
| `log_dir` | `string` | Task log directory. |
| `nodes` | `[]object` | Configured agent nodes. The key must be present, even if empty. |

### Optional top-level keys

| Key | Type | Description |
|-----|------|-------------|
| `access_tokens` | `[]object` | API tokens for web UI, CLI, and external clients. |
| `backup` | `object` | Global backup defaults. |
| `git` | `object` | Desired-state repository remote sync. |
| `notifications` | `object` | Alertmanager, SMTP, and Telegram notifications. |
| `dns` | `object` | DNS provider credentials. |
| `cloudflare_tunnel` | `object` | Cloudflare Tunnel integration. See the [Cloudflare Tunnel guide](/docs/guide/cloudflare-tunnel/). |
| `rustic` | `object` | Rustic maintenance settings. |
| `secrets` | `object` | Age encryption settings. |
| `updates` | `object` | Image update defaults and forge API auth. |
| `auto_deploy` | `object` | Global auto-deploy toggles. |
| `remote_config` | `object` | Opt-in access to edit the whitelist-only controller config projection remotely. |

### `nodes[]`

| Key | Type | Required | Description |
|-----|------|----------|-------------|
| `id` | `string` | Yes | Unique node ID. |
| `display_name` | `string` | No | Name shown in UI. |
| `enabled` | `bool` | No | Disable a node without removing it. |
| `public_ipv4` | `string` | No | Public IPv4 used by DNS workflows. |
| `public_ipv6` | `string` | No | Public IPv6 used by DNS workflows. |
| `token` | `string` | Yes* | Agent auth token. |
| `token_file` | `string` | No | Read the token from a file. |

*Use either `token` or `token_file`, not both.

### `access_tokens[]`

| Key | Type | Required | Description |
|-----|------|----------|-------------|
| `name` | `string` | Yes | Token name. |
| `token` | `string` | Yes* | Token value. |
| `token_file` | `string` | No | Read the token from a file. |
| `enabled` | `bool` | No | Disable a token without removing it. |
| `web_login` | `bool` | No | Allows this key to sign in to the Web UI. Defaults to `false`. Use a dedicated key. |
| `comment` | `string` | No | Administrative note. |

Access tokens must not duplicate node tokens or other access tokens.

### `git`

| Key | Type | Required | Description |
|-----|------|----------|-------------|
| `remote_url` | `string` | No | Git remote URL. |
| `branch` | `string` | No | Branch to sync. |
| `pull_interval` | `string` | Cond. | Required when `remote_url` is set. |
| `local_first` | `bool` | No | Defaults to `true`: save and commit locally without waiting for the remote. Set to `false` to sync before writes and push before returning. |
| `author_name` | `string` | No | Commit author name for controller writes. |
| `author_email` | `string` | No | Commit author email. |
| `auth.username` | `string` | No | Git username. |
| `auth.token` | `string` | No | Git token. |
| `auth.token_file` | `string` | No | Read Git token from a file. |

In local-first mode, `pull_interval` controls background pull and push retries. Manual repository sync also pushes local commits. Remote outages do not block local editing or deployment; committed changes survive controller restarts. Network operations do not hold the working-tree lock. Writes report `pending_sync` until their commit is pushed. Diverged histories stop synchronization and require manual reconciliation; Composia never rebases, force-pushes, or discards local commits automatically.

### `secrets`

This whole section is optional. If the section is present, these rules apply:

| Key | Type | Required | Description |
|-----|------|----------|-------------|
| `provider` | `string` | Yes | Must be `age`. |
| `identity_file` | `string` | Yes | Age private key path. |
| `recipient_file` | `string` | No | Age recipient file path. If omitted, recipient is derived from `identity_file`. |
| `armor` | `bool` | No | ASCII armor encrypted output. Defaults to `true`. |

### `backup`

| Key | Type | Description |
|-----|------|-------------|
| `default_schedule` | `string` | Default cron schedule for service backups. |

### `updates`

| Key | Type | Description |
|-----|------|-------------|
| `default_check_schedule` | `string` | Default cron schedule for image update checks. |
| `auto_apply` | `bool` | Apply updates automatically by default. |
| `backup_before_update` | `bool` | Back up data before applying updates. |
| `digest_pin` | `bool` | Pin images by digest. |
| `semver.default_allow` | `[]string` | Allowed semver bump levels: `patch`, `minor`, `major`. |
| `forge_auth.github` | `object` or `[]object` | GitHub API auth. |
| `forge_auth.gitlab` | `object` or `[]object` | GitLab API auth. |
| `forge_auth.forgejo` | `object` or `[]object` | Forgejo API auth. |

Each forge auth entry supports:

| Key | Type | Description |
|-----|------|-------------|
| `url` | `string` | Forge website base URL. Defaults to `https://github.com` for GitHub and `https://gitlab.com` for GitLab; Forgejo has no default. It identifies an instance when multiple forges of the same type are configured. |
| `token` | `string` | API token. |
| `token_file` | `string` | Read the API token from a file; cannot be used together with `token`. |
| `api_url` | `string` | API base URL override. GitHub.com defaults to `https://api.github.com`; GHES, GitLab, and Forgejo use `/api/v3`, `/api/v4`, and `/api/v1` under `url`, respectively. |

### `auto_deploy`

| Key | Type | Description |
|-----|------|-------------|
| `infra` | `bool` | Auto-deploy infrastructure services after Git changes. |
| `services` | `bool` | Auto-deploy regular services after Git changes. |

### `dns`

| Provider key | Credential keys | Common keys |
|--------------|-----------------|-------------|
| `cloudflare` | `api_token`, `api_token_file` | `zones` |
| `alidns` | `access_key_id`, `access_key_id_file`, `access_key_secret`, `access_key_secret_file`, `security_token`, `security_token_file`, `region_id` | `zones` |
| `dnspod` | `secret_id`, `secret_id_file`, `secret_key`, `secret_key_file`, `session_token`, `session_token_file`, `region` | `zones` |
| `route53` | `access_key_id`, `access_key_id_file`, `secret_access_key`, `secret_access_key_file`, `session_token`, `session_token_file`, `region`, `profile`, `hosted_zone_id` | `zones` |
| `huaweicloud` | `access_key_id`, `access_key_id_file`, `secret_access_key`, `secret_access_key_file`, `region_id` | `zones` |

### `rustic`

| Key | Type | Description |
|-----|------|-------------|
| `main_nodes` | `[]string` | Node IDs that run Rustic operations. Each must reference `controller.nodes`. |
| `maintenance.forget_schedule` | `string` | Cron schedule for `rustic forget`. |
| `maintenance.prune_schedule` | `string` | Cron schedule for `rustic prune`. |

### `notifications.alertmanager`

| Key | Type | Description |
|-----|------|-------------|
| `enabled` | `bool` | Enabled by default when section exists. |
| `listen_path` | `string` | Webhook path. Defaults to `/api/v1/alerts`. Must start with `/`. |

### `notifications.smtp`

| Key | Type | Required when enabled | Description |
|-----|------|-----------------------|-------------|
| `enabled` | `bool` | No | Enabled by default when section exists. |
| `host` | `string` | Yes | SMTP host. |
| `port` | `int` | Yes | SMTP port, 1 to 65535. |
| `encryption` | `string` | No | `none`, `starttls`, or `ssl_tls`. Defaults to `starttls`. |
| `username` | `string` | No | SMTP username. |
| `password` | `string` | No | SMTP password. |
| `password_file` | `string` | No | Read password from a file. |
| `from` | `string` | Yes | Sender address. |
| `to` | `[]string` | Yes | Recipient list. |
| `on` | `[]string` | No | Notification event filters. |
| `task_sources` | `[]string` | No | Task source filters: `web`, `cli`, `others`, `schedule`, `system`, `auto_deploy`. |

### `notifications.telegram`

| Key | Type | Required when enabled | Description |
|-----|------|-----------------------|-------------|
| `enabled` | `bool` | No | Enabled by default when section exists. |
| `bot_token` | `string` | Yes* | Telegram bot token. |
| `bot_token_file` | `string` | No | Read bot token from a file. |
| `chat_id` | `string` | Yes | Target chat ID. |
| `on` | `[]string` | No | Notification event filters. |
| `task_sources` | `[]string` | No | Task source filters. |

## Agent config reference

| Key | Type | Required | Description |
|-----|------|----------|-------------|
| `controller_addr` | `string` | Yes | Controller URL reachable from the agent. |
| `controller_grpc` | `bool` | No | Use gRPC instead of Connect over HTTP. |
| `controller_headers` | `[]object` | No | Extra HTTP headers sent to the controller. |
| `node_id` | `string` | Yes | This agent's node ID. Must match `controller.nodes[].id`. |
| `token` | `string` | Yes* | Node token matching the controller config. |
| `token_file` | `string` | No | Read node token from a file. |
| `repo_dir` | `string` | Yes | Agent service repository path. |
| `state_dir` | `string` | Yes | Agent state directory. |
| `caddy` | `object` | No | Agent-side Caddy settings. |

*Use either `token` or `token_file`, not both.

### `controller_headers[]`

| Key | Type | Required | Description |
|-----|------|----------|-------------|
| `name` | `string` | Yes | HTTP header name. Header names are deduplicated case-insensitively. |
| `value` | `string` | Yes* | Header value. |
| `value_file` | `string` | No | Read header value from a file. |

### `caddy`

| Key | Type | Description |
|-----|------|-------------|
| `generated_dir` | `string` | Generated Caddy config directory. Defaults to `<state_dir>/caddy/generated`. |

## Web access

The Controller serves the Web UI on the same listener as its API. Add a dedicated key under `controller.access_tokens` with `web_login: true` and use it on the sign-in page. Keep separate Bearer tokens for the CLI and automation. Controller sessions last 24 hours and are cleared on process restart.

Plain HTTP is only supported on loopback (`http://localhost:7001`). For remote access, terminate HTTPS at a reverse proxy. Preserve the public `Host` and browser `Origin`, forward WebSocket upgrades, and allow streaming responses. No separate Web environment file is needed.

[Migrate from the Standalone Web UI](/docs/installation/migrate-web/)

## Inline values and `_file` values

Many secret-like fields support both inline values and file references. Examples:

- `token` / `token_file`
- `password` / `password_file`
- `api_token` / `api_token_file`
- `value` / `value_file`

Use one form only. If both are set, startup fails.
