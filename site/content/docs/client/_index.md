---
title: "Client"
date: '2026-05-26T00:00:00+08:00'
weight: 20
---

Ways to interact with Composia:

- **Web UI** — browser-based dashboard for managing services, nodes, tasks, backups, and settings. Open `http://localhost:7001` after starting the stack.
- **CLI** — `composia` command-line tool for scripting and terminal workflows. Install via [package managers](/docs/installation/package-managers/) or download from the [releases page](https://forgejo.alexma.top/alexma233/composia/releases).

Both the web UI and CLI talk to the same [controller API](/docs/developer-guide/api/controller-reference/).

## Following a service operation

```bash
composia service my-app up --detach
composia task list --service my-app
composia task list --actionable
composia task get "$operation_id"
composia task wait --follow --timeout 20m "$operation_id"
```

`RunServiceAction.attempts[]` contains the admitted targets. Save their shared `operation_id`. `task list` shows one row per operation. `--actionable` ignores history pagination and includes active work, validation gates, eligible failed operations and available migration recovery actions. A node filter selects operations that include that node; it does not change the scope of actions or retries.

`task get` shows rounds, counts and attempt IDs. In `--json` output, `attempts` is ordered by round and admission. Each attempt has a target, its `steps`, and its `executions` (including expired offers). A step can include a `delegated` attempt. `task logs` accepts the operation ID for combined logs or an `attempt_id` to inspect individual work. Historical links still resolve to their operation. `service my-app up` follows the operation by default. `--wait` and `--follow` return nonzero on failure (including partial failure), cancellation, timeout or `awaiting_confirmation`; they never resolve a gate. A client timeout does not cancel the operation. Query `task get` again before taking action.

When `retry.enabled` is true, `composia task run-again --wait "$operation_id"` retries only failed targets. Earlier attempts and successful nodes are retained. A newer superseding action, changed service configuration or lost eligibility can prevent retry; unrelated Git commits alone do not. Start a new action instead of rerunning a successful operation. For a lost execution, reconcile the actual outcome before using `task fail-lost` with its **execution** ID.

See [configuration state](/docs/guide/service/#desired-and-applied-configuration), [restore validation](/docs/guide/backups/#restore), and [migration recovery](/docs/guide/migrate/#failure-recovery).
