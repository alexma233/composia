---
title: "Backups"
date: '2026-05-26T00:00:00+08:00'
weight: 40
---

Composia automates backups through Rustic. Backup and restore tasks run on the agent, while the controller generates runtime configuration.

## Architecture

Backups require a Rustic infrastructure service. The repository must declare exactly one service with `infra.rustic`:

```yaml {filename="rustic/composia-meta.yaml"}
name: rustic
nodes:
  - main
infra:
  rustic:
    compose_service: rustic
    profile: default
    data_protect_dir: /data-protect
```

The Rustic compose service is a normal Docker container running the `rustic` binary. It must have a volume that maps the agent's `{StateDir}/data-protect` to the path set in `data_protect_dir`.

## Controller configuration

```yaml
controller:
  backup:
    default_schedule: "0 2 * * *"
  rustic:
    main_nodes:
      - "main"
    maintenance:
      forget_schedule: "0 1 * * Sun"
      prune_schedule: "0 3 * * Sun"
```

| Key | Description |
|-----|-------------|
| `backup.default_schedule` | Default cron schedule for service backups. |
| `rustic.main_nodes` | Node IDs where Rustic operations run. Each must reference a configured node. |
| `rustic.maintenance.forget_schedule` | Cron schedule for `rustic forget`. |
| `rustic.maintenance.prune_schedule` | Cron schedule for `rustic prune`. |

## Service data protection

Define what to back up in `composia-meta.yaml` under `data_protect`:

```yaml
data_protect:
  data:
    - name: db
      backup:
        strategy: database.pgdumpall
        service: postgres
        user: app
      restore:
        strategy: database.pgimport
        service: postgres
        user: app
    - name: uploads
      backup:
        strategy: files.copy_after_stop
        include:
          - my-app-uploads
      restore:
        strategy: files.copy
        include:
          - my-app-uploads
```

### Data strategies

| Strategy | Purpose |
|----------|---------|
| `files.copy` | Bind-mount source paths into the Rustic container for read-only backup. Use for live-readable data. |
| `files.copy_after_stop` | Stop the compose project, bind-mount source paths, back up, then restart. Use for data that must be quiesced. |
| `database.pgdumpall` | Run `pg_dumpall` inside the compose service. Requires `service` to be set. |
| `database.pgimport` | Restore a PostgreSQL dump via `psql`. Requires `service` to be set. |

### Data action fields

| Key | Type | Required for | Description |
|-----|------|-------------|-------------|
| `strategy` | `string` | All | Backup or restore strategy. |
| `service` | `string` | `database.*` | Compose service name. |
| `user` | `string` | `database.*` | PostgreSQL role passed to `pg_dumpall` or `psql`. If omitted, Composia checks the resolved service environment for `PGUSER`, `POSTGRES_USER`, `POSTGRESQL_USERNAME`, then `POSTGRESQL_USER`, in that order. |
| `include` | `[]string` | `files.*` | Paths to include. Service paths (relative to service root, starts with `./` or contains `/`) or Docker volume names (bare name, no path separators). |

### Include path types

Deploy and Update replace the full service directory. Keep persistent data in named Docker volumes or outside the agent repository. For Composia-managed data, use a named volume such as `my-app-uploads` (the actual Docker volume name). Service paths are for replaceable files, not persistent storage.

Paths can reference:

- **Service paths**: files or directories inside the service directory. Bind-mounted read-only into the Rustic container via `-v`.
- **Named volumes**: Docker volume names. Bind-mounted read-only into the Rustic container via `-v` (no temporary container needed).

## Backup schedules

Enable scheduled backups for protected data items:

```yaml
backup:
  data:
    - name: db
      provider: rustic
      enabled: true
      schedule: "0 2 * * *"
    - name: uploads
      enabled: true
      schedule: "0 3 * * Sun"
```

| Key | Type | Required | Description |
|-----|------|----------|-------------|
| `name` | `string` | Yes | Must reference a `data_protect.data[].name` that has a backup action. |
| `provider` | `string` | No | Backup provider name. |
| `enabled` | `bool` | No | Enable or disable this backup. |
| `schedule` | `string` | No | Cron expression. `"none"` disables scheduling while keeping the entry. |

When `schedule` is set, the controller schedules recurring `backup` tasks. The controller's `backup.default_schedule` is used as a fallback if a service entry does not specify its own schedule.

If an instance is busy, the controller retains the latest due backup for each item across restarts. It retries when the instance is available, even outside the scheduled minute. A deferred cold backup can therefore stop the service later than scheduled. Disabling a schedule drops its outstanding request.

## How backup runs

A backup task executes these steps on the agent:

1. **Render**: fetch task-authenticated runtime parameters into memory and verify every controller-managed persistent file in both the local service and Rustic directories. Missing or divergent configuration fails the task before backup; no bundle is installed and no runtime parameter file is written.
2. **Backup**: for each data item in the runtime config:
   - `files.*`: create an empty staging directory under `data-protect`, add `-v` bind mounts for each include path or volume, then run `docker compose run -v ... rustic backup` with tags identifying the service and data item. No data is copied into the agent state directory.
   - `database.pgdumpall`: run `docker compose exec <service> pg_dumpall`, write the SQL dump to a staging file under `data-protect`, then run `docker compose run rustic backup` on the staging directory.
   - Report the result (snapshot ID) to the controller.
3. The task finishes when all items are backed up.

Backup artifacts are identified by Rustic snapshot IDs. Tags include `composia-service:<name>` and `composia-data:<name>` for later restore and forget operations.

## Restore

Trigger a restore through the web UI from the backups page or via CLI:

```bash
composia backup restore --wait --follow --timeout 30m main <backup-id>
```

The first argument is the target node. Use `--wait --follow` to block until the restore finishes and stream task logs.

Select an online node managed by the Rustic service. The application does not have to be declared on that node. Composia creates an undeclared instance record if needed; restoring does not move the service.

The restore process:

1. **Render**: fetch task-authenticated runtime parameters into memory and verify the local service and Rustic files against the task revision. Configuration must be provisioned beforehand; restore does not install bundles or create `.composia-restore.json`.
2. **Restore**: for each item:
   - `files.copy` / `files.copy_after_stop`: clean the restore targets (must exist), create an empty staging directory under `data-protect`, bind-mount each target path or Docker volume into the staging tree, then run `docker compose run -v ... rustic restore <snapshot_id> <staging_dir>`. Restored data is written directly to the target locations — no post-restore copy step.
   - `files.copy_after_stop`: additionally stops the compose project before restore and restarts it after.
   - `database.pgimport`: run `docker compose run rustic restore <snapshot_id>` into a staging directory, then run `docker compose exec <service> psql` with the restored SQL dump.

Restore targets for `files.*` service paths must already exist on the agent (the target file or directory is used to determine the bind-mount semantics). Docker volume targets are cleared before restore.

These preflight checks require matching files, not existing or running containers. A new target node can restore with matching configuration and prepared data targets, without starting the application first. Before the first stop or cleanup, the agent checks all target paths, probes volume mounts and database connections, and checks that Rustic can list each snapshot. Mounting can create a missing named volume. These checks do not verify all snapshot contents. Once cleanup begins, recovery is not atomic: a failure can still leave data partially restored.

## Rustic maintenance

Maintenance tasks use the installed local Rustic infrastructure configuration without downloading or replacing its service directory:

- **`rustic_init`**: runs `docker compose run rustic init` to initialize the Rustic repository. Use once per Rustic setup.
- **`rustic_forget`**: runs `docker compose run rustic forget` with tag filters. Scoped to a service, data item, or repo-wide.
- **`rustic_prune`**: runs `docker compose run rustic prune` to remove unreferenced data.

Trigger maintenance from the web UI or CLI:

```bash
composia rustic init --wait --follow main
composia rustic forget --service my-app --data uploads --yes --wait --follow main
composia rustic prune --yes --wait --follow main
```

Use `--wait --follow` when you want the CLI to wait for the maintenance task and stream logs.

## See also

- [Service Configuration](/docs/guide/service/) — data protection and backup scheduling.
- [Migrate](/docs/guide/migrate/) — move services between nodes with data preserved through backups.
