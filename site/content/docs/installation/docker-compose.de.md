---
title: "Docker Compose"
date: '2026-05-26T00:00:00+08:00'
weight: 20
---

Der Docker-Compose-Stack führt den Controller, einen lokalen Agenten und die Web-UI aus der kanonischen [`docker-compose.yaml`](https://forgejo.alexma.top/alexma233/composia/src/branch/main/docker-compose.yaml) aus.

[Migration von der separaten Web-UI](/docs/installation/migrate-web/)

## Dateien herunterladen

Du musst nicht das gesamte Repository für eine Docker-Compose-Installation klonen. Lade die Compose-Datei und die Umgebungsvorlage herunter:

```bash
curl -LO https://forgejo.alexma.top/alexma233/composia/raw/branch/main/docker-compose.yaml
curl -L https://forgejo.alexma.top/alexma233/composia/raw/branch/main/.env.example -o .env
```

Bearbeite `.env` vor dem Start des Stacks. Die Vorlage ist nach Rolle gruppiert; für den All-in-One-Stack behalte alle Gruppen. Siehe [Konfiguration](../configuration/) für die Bedeutung jeder Variable.

Ermittle die Docker-Socket-Gruppen-ID auf dem Host:

```bash
stat -c '%g' /var/run/docker.sock
```

Setze `DOCKER_SOCK_GID` auf diesen Wert.

## Agent-Repository-Pfad

`COMPOSIA_AGENT_REPO_DIR` wird eingebunden als:

```yaml
- ${COMPOSIA_AGENT_REPO_DIR}:${COMPOSIA_AGENT_REPO_DIR}
```

Der Host-Pfad und der Container-Pfad müssen identisch sein. Der Agent ruft den Host-Docker-Daemon auf, und der Host-Docker-Daemon löst Bind-Mounts aus dem Host-Dateisystem auf. Wenn das Dienst-Repository unter einem anderen Pfad im Agent-Container eingebunden ist, kann Docker Compose Host-Pfade generieren, die nicht existieren.

Verwende denselben absoluten Pfad auf beiden Seiten, zum Beispiel:

```bash
COMPOSIA_AGENT_REPO_DIR=/data/repo-agent
```

Setze `agent.repo_dir` in `config.yaml` auf denselben absoluten Pfad.

## Grundlegende `config.yaml`

Erstelle `config.yaml` innerhalb von `COMPOSIA_CONFIG_DIR`. Die Docker-Compose-Datei bindet dieses Verzeichnis unter `/app/configs` ein.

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

Erzeuge einen eigenen API-Schlüssel mit `openssl rand -hex 32` und trage ihn als `token` für den Eintrag mit `web_login: true` ein.

## Start

```bash
docker compose up -d
docker compose ps
```

Öffne `http://localhost:7001` auf dem Controller-Host und melde dich mit dem Web-API-Schlüssel an. Verwende für den Fernzugriff einen HTTPS-Reverse-Proxy.

## Rollenaufteilung

Die Compose-Datei ist nach Rolle gegliedert:

- **Controller-Stack**: `init-repo-controller`, `init-perms-controller`, `controller`.
- **Gemeinsame Initialisierung**: `init-config-perms`.
- **Agent-Stack**: `init-perms-agent`, `agent`.

Starte `docker compose up -d controller` für den Controller inklusive Web-UI und `docker compose up -d agent` auf jedem Docker-Node. Jeder Agent braucht Zugriff auf seinen Docker-Socket.

## Images

Release-Images werden auf Forgejo, GHCR und Docker Hub veröffentlicht:

| Komponente | Forgejo | GHCR | Docker Hub |
|-----------|---------|------|------------|
| CLI | `forgejo.alexma.top/alexma233/composia-cli` | `ghcr.io/alexma233/composia-cli` | `alexma233/composia-cli` |
| Controller | `forgejo.alexma.top/alexma233/composia-controller` | `ghcr.io/alexma233/composia-controller` | `alexma233/composia-controller` |
| Agent | `forgejo.alexma.top/alexma233/composia-agent` | `ghcr.io/alexma233/composia-agent` | `alexma233/composia-agent` |

Canary-Images werden nur auf Forgejo und GHCR veröffentlicht.

## Häufige Prüfungen

- Controller kann nicht starten: Überprüfe, ob `config.yaml` unter `COMPOSIA_CONFIG_DIR` existiert und dass erforderliche Controller-Pfade vorhanden sind oder erstellt werden können.
- Agent kann Docker nicht verwenden: Überprüfe, ob `DOCKER_SOCK_GID` mit `/var/run/docker.sock` auf dem Host übereinstimmt.
- Web-Anmeldung schlägt fehl: Prüfe `web_login: true`, HTTPS und den öffentlichen `Host`-Header.
