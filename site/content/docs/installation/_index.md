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

Finish outstanding operations first. Back up the controller database and Git history. Before redeploying, move persistent data out of service directories: Deploy and Update replace those directories **in full**, including untracked files. A backup that lacks recorded configuration provenance cannot be used for managed restore.

Upgrade the controller, every agent and the CLI together. Only agents using execution protocol **5** can claim work. Update API clients to use `OperationService` instead of `TaskService`. The controller migrates SQLite to schema 21 on startup. Unfinished legacy DNS, Caddy, or Cloudflare Tunnel publication work blocks this upgrade. If the migration names a blocking task, let the previous controller and its matching agents drain the queue before trying again. Do not remove pending work from SQLite. Existing attempts, logs, and current grants are retained; previous deliveries that were never recorded cannot be reconstructed. Do not start an older controller on the upgraded database. To revert, restore the pre-upgrade backup.

A restart fails any interrupted update preparation or unfinished migration rather than replaying uncertain writes. A migration with a successful finalization step can finish recording its outcome. Reconcile both nodes before retrying a failed migration.

Existing application state: An older installation with no trusted application record is **Unknown**, even if containers are running. Inspect each instance, review the saved configuration in Git and deliberately Deploy to establish Applied, including for the Rustic service. Do not expect schedules or Restart to reconstruct it. See [Service configuration](/docs/guide/service/#desired-and-applied-configuration).

## Choose a method

| Method | Best for |
|--------|----------|
| [Docker Compose](docker-compose/) | Fast all-in-one deployment with controller, local agent, and web UI. |
| [Package Managers and Binaries](package-managers/) | Non-container installs, OS packages, Nix, AUR, and manual archives. |
| [Configuration](configuration/) | Config files, Web access, age key setup, and full global config reference. |

[Migrate from the Standalone Web UI](/docs/installation/migrate-web/)

For source builds, see [Developer Guide: Source Build](/docs/developer-guide/source-build/).
