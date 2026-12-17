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

Schedules follow each instance’s Applied definitions, not pending Git changes. When `schedule` is set, the controller schedules recurring `backup` tasks. The controller's `backup.default_schedule` is used as a fallback if a service entry does not specify its own schedule.

If an instance is busy, the controller retains the latest due backup for each item across restarts. It retries when the instance is available, even outside the scheduled minute. A deferred cold backup can therefore stop the service later than scheduled. Disabling a schedule drops its outstanding request.

## How backup runs

The business service and Rustic provider each need a trusted Applied configuration. They can be pinned to different commits. A pending deployment does not prevent backup. The agent executes these steps:

1. **Render**: fetch task-authenticated runtime parameters into memory and verify every controller-managed persistent file in both the local service and Rustic directories. Missing or divergent configuration fails the task before backup; no bundle is installed and no runtime parameter file is written.
2. **Backup**: for each data item in the runtime config:
   - `files.*`: create an empty staging directory under `data-protect`, add `-v` bind mounts for each include path or volume, then run `docker compose run -v ... rustic backup` with tags identifying the service and data item. No data is copied into the agent state directory.
   - `database.pgdumpall`: run `docker compose exec <service> pg_dumpall`, write the SQL dump to a staging file under `data-protect`, then run `docker compose run rustic backup` on the staging directory.
   - Report the result (snapshot ID) to the controller.
3. The task finishes when all items are backed up.

Backup artifacts are identified by Rustic snapshot IDs. Tags include `composia-service:<name>` and `composia-data:<name>` for later restore and forget operations.

## Restore

### Choose the target and data

```bash
composia backup list --service my-app
composia backup get "$backup_id"
composia backup restore --mode data_only --additional-backup "$other_id" --follow main "$backup_id"
```

`backup get` shows the originating execution, source node, Applied revision and fingerprint, and eligible targets with their modes. Use a node with a verified Applied Rustic provider and access to the snapshots. Old backups without verifiable provenance, unavailable pinned configuration, or an existing target with unknown or drifted files cannot be restored this way. Target eligibility is rechecked at execution. Restore does not change service placement in Git.

In the Web backup details, choose a target and restore mode to see compatible additional file items. `GetBackup` reports the verified `source_strategy` and each eligible target’s `additional_items` with their supported modes. Additional items start unchecked. PostgreSQL imports are single-item only.

Select distinct successful **file** items from the same backup execution, not merely the same operation. Repeat `--additional-backup` or pass comma-separated IDs. Includes must match the selected restore definitions and not overlap. These snapshots are not a transactional consistency group.

- `data_only` keeps the target's Applied configuration. Use compatible definitions and data formats.
- `backup_config` applies the backup's configuration and selected data, not today's Git configuration. New targets use this mode and do not require a previously deployed application. A different Desired configuration can leave the instance pending deploy.

If file backup and target fingerprints differ, explicitly choose an offered mode. **Unselected data is not restored and may be incompatible with the backup configuration.** The CLI asks before overwriting data. Use `--yes` only after checking the target, modes, and backup IDs. It does not approve validation.

### File restore and validation

Plan for downtime, even with `files.copy`. Before stopping the project, the agent checks the configuration, Compose mappings, selected snapshots and target paths, exclusive access and staging capacity. Preflight may create missing volumes. Use ordinary local named Docker volumes without driver options; network, bind-backed and plugin volumes are not supported. Volume operations use `alpine:3.20`. Do not let other processes write to these targets. Service-relative paths cannot overlap managed configuration and are **not** durable across Deploy or Update.

The agent stages and verifies data before switching, protects the previous contents of existing volumes with temporary `--delete-never` Rustic snapshots, and switches entries inside the same mount. Local journals and controller checkpoints track each target. This is not an atomic switch across all files or volumes. A previously running project is brought back up; a new or stopped project is not automatically started. Recovery before startup is limited to verifiable states. Once startup has been attempted, writes may exist even on failure. There is **no automatic rollback** in that case. Preserve staging files and protected snapshots; check the task phase, errors, logs, and actual runtime before acting.

```bash
composia task get "$operation_id"
composia task logs "$operation_id"
```

`--wait` and `--follow` stop with a nonzero exit at `awaiting_confirmation`. This requires operator action, not a new restore. The log stream alone may stay open. There is no validation timeout. You can inspect, stop, read logs and edit Git. Restart and Backup require a fully switched restore and trusted Applied configuration. For a new node, use the task page or specify `--node` explicitly, for example `composia service my-app restart --node edge-1`. Default actions still target only declared nodes. Deploy, Update, another Restore and migration are blocked for the affected instance until resolution.

After verifying the application and data, **choose one**:

- `composia task approve --wait "$operation_id"` accepts the switched state and cleans up the temporary rollback point. Do not approve an unverified startup.
- `composia task rollback --wait "$operation_id"` restores the previous state. **Writes made since restore will be lost.** Save anything you need first. `task reject` is not a restore rollback.

Both decisions require confirmation (`--yes` in noninteractive use). If cleanup fails, inspect the checkpoint and retry the same decision. Do not remove rollback snapshots manually.

### PostgreSQL import

`database.pgdumpall` and `database.pgimport` are a standalone, single-item `pg_dumpall` / `psql` workflow against a running database. Import uses `data_only`, not a configuration switch. Manage roles, destination readiness, compatibility, backups and recovery yourself. There is no managed cluster failover, atomic import, staged file rollback or validation gate. Do not combine a database import with file restore or migration.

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
