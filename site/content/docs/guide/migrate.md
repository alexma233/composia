---
title: "Migrate"
date: '2026-05-26T00:00:00+08:00'
weight: 45
---

Migration moves one declared Compose instance to a different node. Schedule downtime. It stops the source, starts the target, publishes ingress and commits placement to Git **without a manual approval step**. It never automatically rolls back. Keep both nodes available until the operation finishes.

## Configuration

Use an **Up to date** source and a new target or a stopped, trusted target in the same service directory. The target must not already be declared. `infra.config` is not a running Compose service and cannot migrate. While the migration is active, edits to that service are locked; external changes to its configuration can cause a conflict. Unrelated Git commits are allowed.

- **Configuration only:** If no protected data or migration items are declared, no Rustic installation is required. `migrate_config_only` identifies this case. No persistent data is transferred. Check undeclared dependencies before starting.
- **Data transfer:** If protected data exists, enable at least one `migrate.data` item. Only selected items move; unselected data is not copied or cleared. On both nodes deploy a Rustic provider pointing to the same repository. Each enabled item requires both backup and restore strategies of `files.copy` or `files.copy_after_stop`, with identical includes. PostgreSQL dump/import is not a migration strategy.

Use actual local Docker volume names, not Compose aliases. Target volumes must be empty, exclusive, and use no driver options. Do not use writable bind mounts inside the service directory: Deploy replaces the entire directory. For example:

```yaml
name: my-app
nodes:
  - main

data_protect:
  data:
    - name: uploads
      backup:
        strategy: files.copy
        include:
          - my-app-uploads
      restore:
        strategy: files.copy
        include:
          - my-app-uploads

migrate:
  data:
    - name: uploads
```

| Key | Type | Required | Description |
|-----|------|----------|-------------|
| `name` | `string` | Yes | Must reference a `data_protect.data[].name` with both backup and restore actions. |
| `enabled` | `bool` | No | Enable or disable migration for this item. |

## Execute migration

Select the source and destination on the service page, or use the CLI:

```bash
composia instance get my-app main
composia service my-app migrate --source main --target edge-1 --follow --timeout 30m
composia task get "$operation_id"
```

1. Both agents preflight configuration, Compose and storage before the source stops. Unsafe paths, unexpected files in the target directory, occupied or nonempty selected target volumes and insufficient space can block the move. A preflight may create empty volumes.
2. The source stops. For data moves the controller pins the backup results and restores selected volumes on the target without starting the application or waiting for standalone restore validation.
3. The target deploys with final placement metadata. Readiness is checked before Caddy, DNS and Cloudflare Tunnel publication, as applicable. Configure meaningful health checks; readiness alone does not validate application data.
4. The controller persists `nodes` in Git. The source stays stopped with its data intact. Moving `A+B` to `C+B` does not redeploy B; its saved metadata has changed, so B can show **Pending deploy**.

## Failure recovery

Inspect `composia task get "$operation_id"`, delegated steps, logs, both runtimes, Git and ingress. A CLI timeout does not stop migration. Follow the reported capabilities; do not assume that a failed task left the target unwritable.

- **Resume source** (`migration.resume_source.enabled`): `composia task resume-source --wait "$operation_id"` is only for verified early failure. The previously running source must have stopped and remain unchanged, and target deployment must never have been dispatched. The controller checks the source before resuming and restores ingress after readiness. It does not stop or clean up the target.
- **Retry publication** (`retry.enabled`): `composia task run-again --wait "$operation_id"` rechecks the deployed target and resumes incomplete publication or Git work. It does not repeat transfer, restore or deployment.
- **Possible target writes:** preserve both copies and avoid dual writers. While cutover is unresolved, a durable source guard can prevent starting that service on the source, including Start and Restart through Composia for labeled Docker containers. Stop, investigation, Git editing and eligible publication retries remain possible. To stop the guarded target before Git changes, use the task page or `composia service my-app down --node edge-1`. Editing Git alone does not release the guard. This does not control out-of-band Docker access.
- **Manual reconciliation** (`migration.acknowledge_migration.enabled`): if retaining the source, stop the target, reconcile writes and ingress manually, and verify that Git selects the source and excludes the target. Only then run `composia task acknowledge-migration-reconciled "$operation_id"`. This records the acknowledgment and releases the guard only; it does not copy data, change Git, adjust ingress, start the source or turn the failed migration into a success. An incorrect acknowledgment risks data loss. Otherwise complete a verified cutover to release the guard.

Source resume and reconciliation require explicit confirmation. For noninteractive use, pass `--yes` only after the checks above. The legacy rollback flags for DNS, target stop and target cleanup are unsupported.

## See also

- [Backups](/docs/guide/backups/) — Rustic setup and backup configuration.
- [Service Configuration](/docs/guide/service/) — `data_protect` and `migrate` field reference.
