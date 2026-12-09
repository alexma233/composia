---
title: "Docker Compose"
date: '2026-05-26T00:00:00+08:00'
weight: 20
---

La pile Docker Compose exécute le contrôleur, un agent local et l'interface web à partir du fichier [`docker-compose.yaml`](https://forgejo.alexma.top/alexma233/composia/src/branch/main/docker-compose.yaml) canonique.

[Migrer depuis l’interface web autonome](/docs/installation/migrate-web/)

## Télécharger les fichiers

Vous n'avez pas besoin de cloner tout le dépôt pour une installation Docker Compose. Téléchargez le fichier Compose et le modèle d'environnement :

```bash
curl -LO https://forgejo.alexma.top/alexma233/composia/raw/branch/main/docker-compose.yaml
curl -L https://forgejo.alexma.top/alexma233/composia/raw/branch/main/.env.example -o .env
```

Modifiez `.env` avant de démarrer la pile. Le modèle est groupé par rôle ; pour la pile tout-en-un, conservez tous les groupes. Voir [Configuration](../configuration/) pour la signification de chaque variable.

Trouvez l'ID de groupe du socket Docker sur l'hôte :

```bash
stat -c '%g' /var/run/docker.sock
```

Définissez `DOCKER_SOCK_GID` à cette valeur.

## Chemin du dépôt de l'agent

`COMPOSIA_AGENT_REPO_DIR` est monté comme :

```yaml
- ${COMPOSIA_AGENT_REPO_DIR}:${COMPOSIA_AGENT_REPO_DIR}
```

Le chemin hôte et le chemin conteneur doivent être identiques. L'agent invoque le démon Docker de l'hôte, et le démon Docker de l'hôte résout les montages bind à partir du système de fichiers hôte. Si le dépôt de services est monté à un chemin différent à l'intérieur du conteneur de l'agent, Docker Compose peut générer des chemins hôte qui n'existent pas.

Utilisez le même chemin absolu des deux côtés, par exemple :

```bash
COMPOSIA_AGENT_REPO_DIR=/data/repo-agent
```

Définissez `agent.repo_dir` dans `config.yaml` sur le même chemin absolu.

## `config.yaml` de base

Créez `config.yaml` dans `COMPOSIA_CONFIG_DIR`. Le fichier Docker Compose monte ce répertoire vers `/app/configs`.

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

Générez une clé dédiée avec `openssl rand -hex 32` et renseignez-la dans le champ `token` de l’entrée configurée avec `web_login: true`.

## Démarrage

```bash
docker compose up -d
docker compose ps
```

Ouvrez `http://localhost:7001` sur l’hôte du contrôleur et connectez-vous avec la clé API web. Pour un accès distant, utilisez un proxy inverse HTTPS.

## Séparation des rôles

Le fichier Compose est sectionné par rôle :

- **Pile contrôleur** : `init-repo-controller`, `init-perms-controller`, `controller`.
- **Initialisation partagée** : `init-config-perms`.
- **Pile agent** : `init-perms-agent`, `agent`.

Démarrez `docker compose up -d controller` pour le contrôleur et son interface web, puis `docker compose up -d agent` sur chaque nœud Docker. Chaque agent doit pouvoir accéder à son socket Docker.

## Images

Les images de release sont publiées sur Forgejo, GHCR et Docker Hub :

| Composant | Forgejo | GHCR | Docker Hub |
|-----------|---------|------|------------|
| CLI | `forgejo.alexma.top/alexma233/composia-cli` | `ghcr.io/alexma233/composia-cli` | `alexma233/composia-cli` |
| Contrôleur | `forgejo.alexma.top/alexma233/composia-controller` | `ghcr.io/alexma233/composia-controller` | `alexma233/composia-controller` |
| Agent | `forgejo.alexma.top/alexma233/composia-agent` | `ghcr.io/alexma233/composia-agent` | `alexma233/composia-agent` |

Les images canary sont publiées uniquement sur Forgejo et GHCR.

## Vérifications courantes

- Le contrôleur ne peut pas démarrer : vérifiez que `config.yaml` existe dans `COMPOSIA_CONFIG_DIR` et que les chemins requis du contrôleur existent ou peuvent être créés.
- L'agent ne peut pas utiliser Docker : vérifiez que `DOCKER_SOCK_GID` correspond à `/var/run/docker.sock` sur l'hôte.
- Échec de la connexion web : vérifiez `web_login: true`, HTTPS et l’en-tête public `Host`.
