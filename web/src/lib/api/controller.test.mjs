import { assertEquals } from "jsr:@std/assert@1.0.19/equals";
import {
  listNodeVolumes,
  loadBackupDetail,
  loadNodes,
  loadNodeDetail,
  loadServiceWorkspace,
  loadServiceInstance,
  loadServiceInstances,
  loadTaskDetail,
  loadTaskLists,
  restoreBackup,
  resolveTaskConfirmation,
  resumeMigrationSource,
  runServiceAction,
  runTaskAgain,
} from "./controller.ts";
import { taskRecoveryActions } from "../capabilities.ts";

Deno.test("node RPCs keep both field spellings, detail fallback and slow volume sizes", async () => {
  const original = globalThis.fetch;
  const node = {
    is_online: true,
    actions: { caddy_sync: { enabled: true }, rusticMaintenance: { reason_code: "CAPABILITY_REASON_CODE_NODE_DISABLED" } },
  };
  globalThis.fetch = async (path, init) => {
    if (path.endsWith("ListNodes")) return Response.json({ nodes: [{ node_id: "main", ...node }] });
    if (path.endsWith("GetNode")) return Response.json({ node });
    assertEquals(path, "/api/controller/composia.controller.v1.DockerQueryService/ListNodeVolumes");
    assertEquals(init.headers["Connect-Timeout-Ms"], "310000");
    assertEquals(JSON.parse(init.body), {
      nodeId: "main", page: 2, pageSize: 0, search: "", sortBy: "", sortDesc: false, includeSizes: true,
    });
    return Response.json({ volumes: [{ size_known: true }, {}], total_count: 2 });
  };
  try {
    const [summary] = await loadNodes();
    assertEquals(await loadNodeDetail("main"), summary);
    assertEquals(summary.displayName, "main");
    assertEquals(summary.actions.caddySync.enabled, true);
    assertEquals(summary.actions.rusticMaintenance.reasonCode, "node_disabled");
    const volumes = await listNodeVolumes("main", { page: 2, includeSizes: true });
    assertEquals(volumes.totalCount, 2);
    assertEquals(volumes.items.map((v) => v.sizeBytes), [0, null]);
  } finally {
    globalThis.fetch = original;
  }
});

Deno.test("loadTaskLists pins actionable operations independently of filtered history", async () => {
  const original = globalThis.fetch;
  const requests = [];
  const failed = {
    operationId: "old",
    status: "TASK_STATUS_FAILED",
    totalCount: 3,
    failedCount: 1,
    succeededCount: 2,
    retry: { enabled: true },
  };
  globalThis.fetch = async (_, init) => {
    const body = JSON.parse(init.body);
    requests.push(body);
    if (body.actionableOnly) return Response.json({ operations: [failed] });
    if (body.page === 3) return new Response(null, { status: 503 });
    return Response.json({ operations: [failed, { operationId: "other" }], totalCount: 50 });
  };
  try {
    const filter = { nodeId: ["edge"], excludeType: ["backup"] };
    const { tasks, totalCount, actionable } = await loadTaskLists(2, filter);
    assertEquals(requests.map((body) => body.page), [2, 1]);
    for (const body of requests) {
      assertEquals(body.node_id, ["edge"]);
      assertEquals(body.exclude_type, ["TASK_TYPE_BACKUP"]);
    }
    assertEquals(tasks.map((task) => task.taskId), ["other"]);
    assertEquals(totalCount, 50);
    assertEquals(actionable[0].status, "failed");
    assertEquals(actionable[0].retry.enabled, true);
    assertEquals(actionable[0].succeededCount, 2);
    const unavailable = await loadTaskLists(3, filter);
    assertEquals(unavailable.tasks, undefined);
    assertEquals(unavailable.actionable, actionable);
  } finally {
    globalThis.fetch = original;
  }
});

Deno.test("operation history keeps attempts, delegated steps and grants distinct", async () => {
  const original = globalThis.fetch;
  const operationId = "batch";
  const actions = ["a", "b"].map((attemptId) => ({ attemptId, operationId }));
  const attempts = [
    { attemptId: "a", nodeId: "main", latest: true, status: "TASK_STATUS_SUCCEEDED" },
    { attemptId: "b", nodeId: "edge", status: "TASK_STATUS_FAILED", steps: [{
      stepName: "TASK_STEP_NAME_BACKUP",
      delegated: { attemptId: "child", steps: [{ stepName: "TASK_STEP_NAME_PULL" }] },
    }] },
    { attemptId: "b2", nodeId: "edge", round: 2, latest: true, status: "TASK_STATUS_SUCCEEDED",
      executions: [{ executionId: "old", state: "EXECUTION_STATE_EXPIRED" }, { executionId: "new", state: "EXECUTION_STATE_COMPLETED" }] },
  ];
  globalThis.fetch = async (url, init) => {
    const body = JSON.parse(init.body);
    if (url.endsWith("RunServiceAction")) {
      assertEquals(body.nodeIds, body.action === 1 ? [] : ["edge"]);
      return Response.json({ attempts: actions });
    }
    if (url.endsWith("OperationService/RetryOperation")) {
      assertEquals(body.operationId, operationId);
      return Response.json({ operationId });
    }
    assertEquals(url.endsWith("OperationService/GetOperation"), true);
    return Response.json({ operationId, attempts, round: 2 });
  };
  try {
    const result = await runServiceAction("app", "deploy");
    for (const action of ["restart", "backup", "stop"]) {
      await runServiceAction("app", action, { nodeIds: ["edge"] });
    }
    assertEquals(result.tasks.map(({ taskId, operationId }) => ({ attemptId: taskId, operationId })), actions);
    const retry = await runTaskAgain(result.tasks[0].operationId);
    const detail = await loadTaskDetail(retry.operationId);
    assertEquals(detail.nodes[1].attempts.map((a) => a.attemptId), ["b", "b2"]);
    assertEquals(detail.nodes[1].attempts[1].executions.map((e) => e.state), ["expired", "completed"]);
    const failed = await loadTaskDetail("b");
    assertEquals(failed.status, "failed");
    assertEquals(failed.steps[0].delegated.attemptId, "child");
    assertEquals((await loadTaskDetail("child")).steps[0].stepName, "pull");
    assertEquals(failed.retry.enabled, false);
  } finally {
    globalThis.fetch = original;
  }
});

Deno.test("list and container detail preserve version state independently of runtime", async () => {
  const original = globalThis.fetch;
  const instance = {
    nodeId: "edge",
    runtimeStatus: "running",
    version: { status: "pending_deploy", appliedRevision: "saved", appliedFingerprint: "a", desiredFingerprint: "b" },
    actions: { restart: { enabled: true }, imageCheck: { enabled: true }, update: {} },
  };
  globalThis.fetch = async () => Response.json({ instance, instances: [instance, { nodeId: "legacy" }] });
  try {
    const [summary, legacy] = await loadServiceInstances("app");
    const detail = await loadServiceInstance("app", "edge", true);
    assertEquals(summary.version, instance.version);
    assertEquals(detail.version, summary.version);
    assertEquals(detail.actions.update.enabled, false);
    assertEquals(detail.actions.restart.enabled, true);
    assertEquals(detail.actions.imageCheck.enabled, true);
    assertEquals(legacy.version.status, "unknown");
    assertEquals(legacy.actions.update.enabled, false);
  } finally {
    globalThis.fetch = original;
  }
});

Deno.test("restore selection preserves pinned versions, compatible batch choices and explicit modes", async () => {
  const original = globalThis.fetch;
  const target = {
    nodeId: "existing", appliedRevision: "new", appliedFingerprint: "new-files", modeRequired: true,
    modes: ["data_only", "backup_config"],
    additionalItems: [{ backupId: "batch:media", dataName: "media", modes: ["backup_config"] }],
  };
  const selection = { nodeId: "existing", mode: "backup_config", additionalBackupIds: ["batch:media"] };
  globalThis.fetch = async (url, init) => {
    if (url.endsWith("GetBackup")) return Response.json({
      sourceRevision: "old", sourceFingerprint: "old-files", sourceStrategy: "files.copy",
      restoreTargets: [target, { nodeId: "new", modes: ["backup_config"] }],
    });
    assertEquals(JSON.parse(init.body), { backupId: "batch:app", ...selection });
    return Response.json({ attemptId: "restore", operationId: "restore" });
  };
  try {
    const backup = await loadBackupDetail("batch:app");
    assertEquals(backup.sourceRevision, "old");
    assertEquals(backup.sourceFingerprint, "old-files");
    assertEquals(backup.sourceStrategy, "files.copy");
    assertEquals(backup.restoreTargets[0], target);
    assertEquals(backup.restoreTargets[1].appliedRevision, "");
    assertEquals(backup.restoreTargets[1].additionalItems, []);
    assertEquals((await restoreBackup(backup.backupId, selection)).taskId, "restore");
  } finally {
    globalThis.fetch = original;
  }
});

Deno.test("restore recovery follows the durable phase, including startup failure and interrupted cleanup", async () => {
  const original = globalThis.fetch;
  const decisions = [];
  globalThis.fetch = async (url, init) => {
    const body = JSON.parse(init.body);
    if (url.endsWith("GetOperation")) return Response.json({
      operationId: body.id, type: "TASK_TYPE_RESTORE", status: "TASK_STATUS_AWAITING_CONFIRMATION",
      errorSummary: "startup failed", restore: {
        mode: "data_only", phase: "switched", action: "apply", targets: { vol: "switched" },
        backupIds: ["first", "second"], sourceRevision: "old", previousRevision: "new",
      },
    });
    decisions.push(body.decision);
    return Response.json({ operationId: body.operationId });
  };
  try {
    const task = await loadTaskDetail("restore");
    assertEquals(task.restore.backupIds, ["first", "second"]);
    assertEquals(task.restore.targets.vol, "switched");
    assertEquals(taskRecoveryActions(task), ["rollback", "approve"]);
    for (const decision of taskRecoveryActions(task)) await resolveTaskConfirmation(task.taskId, decision);
    assertEquals(decisions, ["TASK_CONFIRMATION_DECISION_ROLLBACK", "TASK_CONFIRMATION_DECISION_APPROVE"]);
    for (const [phase, action, expected] of [
      ["cutover", "apply", ["rollback"]], ["cleaning", "confirm", ["approve"]],
      ["cleaning", "rollback", ["rollback"]], ["switched", "migration", []], ["switched", "import", []],
    ]) {
      assertEquals(taskRecoveryActions({ ...task, restore: { phase, action } }), expected);
    }
    assertEquals(taskRecoveryActions({ ...task, status: "running" }), []);
  } finally {
    globalThis.fetch = original;
  }
});

Deno.test("migration recovery requires explicit capabilities and reconciliation never resumes the source", async () => {
  const original = globalThis.fetch;
  const commands = [];
  globalThis.fetch = async (url, init) => {
    const body = JSON.parse(init.body);
    if (url.endsWith("GetServiceWorkspace")) return Response.json({
      workspace: { actions: { migrateConfigOnly: true, migrate: { enabled: true } } },
    });
    if (url.endsWith("GetOperation")) return Response.json({
      type: "TASK_TYPE_MIGRATE", status: "TASK_STATUS_FAILED", operationId: body.id,
      migration: body.id === "early" ? { resumeSource: { enabled: true } } : {
        sourceGuarded: true, targetMayHaveWrites: true, acknowledgeMigration: { enabled: body.id === "manual" },
      },
    });
    commands.push([url.split("/").at(-1), body]);
    return Response.json({ operationId: body.operationId });
  };
  try {
    assertEquals((await loadServiceWorkspace("app")).actions.migrateConfigOnly, true);
    const early = await loadTaskDetail("early");
    assertEquals(taskRecoveryActions(early), ["resume_source"]);
    assertEquals(taskRecoveryActions({ ...early, status: "awaiting_confirmation" }), []);
    assertEquals(taskRecoveryActions(await loadTaskDetail("locked")), []);
    const manual = await loadTaskDetail("manual");
    assertEquals(manual.migration.sourceGuarded, true);
    assertEquals(taskRecoveryActions(manual), ["acknowledge_migration_reconciled"]);
    await resolveTaskConfirmation(manual.taskId, "acknowledge_migration_reconciled");
    await resumeMigrationSource(early.taskId);
    assertEquals(commands, [
      ["ResolveOperationConfirmation", { operationId: "manual", decision: "TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED", comment: "" }],
      ["CreateMigrationRollback", { operationId: "early", deploySource: true }],
    ]);
  } finally {
    globalThis.fetch = original;
  }
});
