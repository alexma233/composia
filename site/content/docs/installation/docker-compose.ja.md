---
title: "Docker Compose"
date: '2026-05-26T00:00:00+08:00'
weight: 20
---

Docker Compose スタックは、公式の [`docker-compose.yaml`](https://forgejo.alexma.top/alexma233/composia/src/branch/main/docker-compose.yaml) からコントローラー、1 つのローカルエージェント、Web UI を実行します。

[独立した Web UI からの移行](/docs/installation/migrate-web/)

## ファイルのダウンロード

Docker Compose インストールのためにリポジトリ全体をクローンする必要はありません。Compose ファイルと環境テンプレートをダウンロードします:

```bash
curl -LO https://forgejo.alexma.top/alexma233/composia/raw/branch/main/docker-compose.yaml
curl -L https://forgejo.alexma.top/alexma233/composia/raw/branch/main/.env.example -o .env
```

スタックを起動する前に `.env` を編集します。テンプレートはロールごとにグループ化されています。オールインワンスタックの場合はすべてのグループを保持します。各変数の意味については [設定](../configuration/) を参照してください。

ホスト上の Docker ソケットグループ ID を確認します:

```bash
stat -c '%g' /var/run/docker.sock
```

`DOCKER_SOCK_GID` をその値に設定します。

## エージェントリポジトリパス

`COMPOSIA_AGENT_REPO_DIR` は次のようにマウントされます:

```yaml
- ${COMPOSIA_AGENT_REPO_DIR}:${COMPOSIA_AGENT_REPO_DIR}
```

ホストパスとコンテナパスは同じである必要があります。エージェントはホスト Docker デーモンを呼び出し、ホスト Docker デーモンはホストファイルシステムからバインドマウントを解決します。サービスリポジトリがエージェントコンテナ内で異なるパスにマウントされている場合、Docker Compose は存在しないホストパスを生成する可能性があります。

両側で同じ絶対パスを使用してください。例:

```bash
COMPOSIA_AGENT_REPO_DIR=/data/repo-agent
```

`config.yaml` の `agent.repo_dir` に同じ絶対パスを設定します。

## 基本的な `config.yaml`

`COMPOSIA_CONFIG_DIR` 内に `config.yaml` を作成します。Docker Compose ファイルはこのディレクトリを `/app/configs` にマウントします。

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

`openssl rand -hex 32` で専用 API キーを生成し、`web_login: true` のエントリーの `token` に設定します。

## 起動

```bash
docker compose up -d
docker compose ps
```

コントローラーホストで `http://localhost:7001` を開き、Web API キーでサインインします。リモートアクセスには HTTPS リバースプロキシを使用します。

## ロール分割

Compose ファイルはロールごとにセクション分けされています:

- **コントローラースタック**: `init-repo-controller`、`init-perms-controller`、`controller`。
- **共有初期化**: `init-config-perms`。
- **エージェントスタック**: `init-perms-agent`、`agent`。

`docker compose up -d controller` で Web UI を含むコントローラーを起動し、各 Docker ノードで `docker compose up -d agent` を実行します。各エージェントには Docker ソケットへのアクセスが必要です。

## イメージ

リリースイメージは Forgejo、GHCR、Docker Hub に公開されています:

| コンポーネント | Forgejo | GHCR | Docker Hub |
|-----------|---------|------|------------|
| CLI | `forgejo.alexma.top/alexma233/composia-cli` | `ghcr.io/alexma233/composia-cli` | `alexma233/composia-cli` |
| コントローラー | `forgejo.alexma.top/alexma233/composia-controller` | `ghcr.io/alexma233/composia-controller` | `alexma233/composia-controller` |
| エージェント | `forgejo.alexma.top/alexma233/composia-agent` | `ghcr.io/alexma233/composia-agent` | `alexma233/composia-agent` |

Canary イメージは Forgejo と GHCR にのみ公開されています。

## 一般的なチェック

- コントローラーが起動できない: `config.yaml` が `COMPOSIA_CONFIG_DIR` 以下に存在し、必要なコントローラーパスが存在するか作成可能であることを確認します。
- エージェントが Docker を使用できない: `DOCKER_SOCK_GID` がホストの `/var/run/docker.sock` と一致することを確認します。
- Web サインインが失敗する場合は、`web_login: true`、HTTPS、公開 `Host` ヘッダーを確認してください。
