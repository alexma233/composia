import { assert } from "jsr:@std/assert@1.0.19/assert";
import { assertEquals } from "jsr:@std/assert@1.0.19/equals";

import { capabilityReasonMessage } from "./capabilities.ts";
import { de } from "./i18n/messages/de.ts";
import { enUS } from "./i18n/messages/en-us.ts";
import {
  formatBytes,
  formatDockerTimestamp,
  formatDuration,
  repoSyncStatusLabel,
  serviceVersionLabel,
  taskStatusLabel,
  taskStepNameLabel,
  taskTypeLabel,
} from "./presenters.ts";

Deno.test("formats binary byte units", () => {
  assertEquals(formatBytes(0, "en-US"), "0 B");
  assertEquals(formatBytes(1536, "en-US"), "1.5 KiB");
  assertEquals(formatBytes(1536, "de-DE"), "1,5 KiB");
  assertEquals(formatBytes("9007199254740993", "en-US"), "8 PiB");
});

Deno.test("formats elapsed time with locale-aware units", () => {
  const twoMinutesAgo = new Date(Date.now() - 120_000).toISOString();
  assertEquals(formatDuration(twoMinutesAgo, "en-US"), "2 minutes");
});

Deno.test("formats docker timestamps as localized relative time", () => {
  const twoMinutesAgo = new Date(Date.now() - 120_000).toISOString();
  assertEquals(formatDockerTimestamp(twoMinutesAgo, "en-US"), "2 minutes ago");
});

Deno.test(
  "serviceVersionLabel displays controller version states, never raw values",
  () => {
    assertEquals(serviceVersionLabel("up_to_date", enUS), "Up to date");
    assertEquals(serviceVersionLabel("pending_deploy", enUS), "Pending deploy");
    assertEquals(serviceVersionLabel("not_deployed", enUS), "Not deployed");
    assertEquals(serviceVersionLabel("unknown", enUS), "Unknown");
    assertEquals(serviceVersionLabel("other", de), de.common.unknown);
  },
);

Deno.test("formats task enums through i18n labels", () => {
  assertEquals(
    taskTypeLabel("cloudflare_tunnel_sync", enUS),
    "Cloudflare Tunnel sync",
  );
  assertEquals(taskTypeLabel("image_check", enUS), "Image check");
  assertEquals(taskTypeLabel("rustic_init", enUS), "Rustic init");
  assertEquals(taskStepNameLabel("compose_down", enUS), "Compose down");
  assertEquals(taskStatusLabel("TASK_STATUS_FAILED", enUS), "Unknown");
});

Deno.test("localized code lookups only accept known wire values", () => {
  const reasons = de.capabilities.reasons;
  assertEquals(
    capabilityReasonMessage("missing_dns_integration", de),
    reasons.missingDnsIntegration,
  );
  for (const code of [
    undefined,
    "__proto__",
    "constructor",
    "to_string",
    "not_known",
  ]) {
    assertEquals(capabilityReasonMessage(code, de), reasons.unavailable);
    assertEquals(taskStepNameLabel(code, de), de.tasks.steps.unspecified);
    assertEquals(taskTypeLabel(code, de), de.status.unknown);
  }
  assertEquals(taskTypeLabel("imageCheck", de), de.status.unknown);
});

Deno.test("maps concrete backend task types", () => {
  const backendTaskTypes = [
    "deploy",
    "stop",
    "restart",
    "update",
    "backup",
    "restore",
    "migrate",
    "dns_update",
    "caddy_sync",
    "caddy_reload",
    "image_check",
    "prune",
    "rustic_init",
    "rustic_forget",
    "rustic_prune",
    "docker_start",
    "docker_stop",
    "docker_restart",
    "migrate_rollback",
    "docker_remove_container",
    "docker_remove_network",
    "docker_remove_volume",
    "docker_remove_image",
    "cloudflare_tunnel_sync",
  ];

  for (const taskType of backendTaskTypes) {
    assert(taskTypeLabel(taskType, enUS) !== enUS.status.unknown, taskType);
  }
});

Deno.test(
  "localizes known repo sync states and never exposes unknown values",
  () => {
    assertEquals(repoSyncStatusLabel("push_failed", de), "Push fehlgeschlagen");
    assertEquals(repoSyncStatusLabel("local_only", enUS), "Local only");
    for (const status of [
      undefined,
      "private state",
      "__proto__",
      "constructor",
    ]) {
      assertEquals(repoSyncStatusLabel(status, enUS), enUS.common.unknown);
    }
  },
);
