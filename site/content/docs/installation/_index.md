---
title: "Installation"
date: '2026-05-26T00:00:00+08:00'
weight: 10
---

Composia has three runtime binaries and images:

| Component | Purpose |
|-----------|---------|
| `composia-controller` | Runs the API, Web UI, task queue, desired-state Git repository, and controller-side integrations. |
| `composia-agent` | Runs on each Docker node and executes Docker Compose operations. |
| `composia` | CLI for terminals, scripts, and automation. |

## Upgrading existing installations

Upgrade the controller, all agents, and the CLI together. Whenever possible, wait until no tasks are queued or running before upgrading.

The agent requires bidirectional HTTP/2 streaming on `/api/agent/*` for heartbeats and task delivery. There is no polling fallback. If you use a reverse proxy, preserve HTTP/2 on every hop. For example, Caddy can use `reverse_proxy /api/agent/* h2c://controller:7001` on a trusted internal network. Keep the existing Web UI and WebSocket routes.

## Choose a method

| Method | Best for |
|--------|----------|
| [Docker Compose](docker-compose/) | Fast all-in-one deployment with controller, local agent, and web UI. |
| [Package Managers and Binaries](package-managers/) | Non-container installs, OS packages, Nix, AUR, and manual archives. |
| [Configuration](configuration/) | Config files, Web access, age key setup, and full global config reference. |

[Migrate from the Standalone Web UI](/docs/installation/migrate-web/)

For source builds, see [Developer Guide: Source Build](/docs/developer-guide/source-build/).
