import type { BadgeVariant } from "$lib/components/ui/badge";

import type { Dictionary } from "$lib/i18n";

export function formatTimestamp(value: string, locale = currentLocale()) {
  if (!value) {
    return "-";
  }
  const parsed = parseTimestamp(value);
  return parsed
    ? new Intl.DateTimeFormat(locale, dateTimeFormat).format(parsed)
    : value;
}

export function repoSyncStatusLabel(
  status: string | undefined,
  messages: Dictionary,
) {
  const labels = messages.settings.repoSync.statuses;
  return Object.hasOwn(labels, status ?? "")
    ? labels[status as keyof typeof labels]
    : messages.common.unknown;
}

export function restoreModeLabel(mode: string, messages: Dictionary) {
  if (mode === "backup_config") return messages.backups.backupConfig;
  if (mode === "data_only") return messages.backups.dataOnly;
  return messages.backups.chooseMode;
}

export function serviceVersionLabel(status: string, messages: Dictionary) {
  switch (status) {
    case "up_to_date":
      return messages.services.instances.upToDate;
    case "pending_deploy":
      return messages.services.instances.pendingDeploy;
    case "not_deployed":
      return messages.services.instances.notDeployed;
    default:
      return messages.common.unknown;
  }
}

export function taskStatusTone(status: string): BadgeVariant {
  switch (status) {
    case "running":
      return "info";
    case "awaiting_confirmation":
      return "warning";
    case "succeeded":
      return "success";
    case "pending":
      return "secondary";
    case "failed":
      return "destructive";
    default:
      return "secondary";
  }
}

export function taskStatusLabel(status: string, messages: Dictionary) {
  switch (status) {
    case "running":
      return messages.status.running;
    case "succeeded":
      return messages.status.succeeded;
    case "pending":
      return messages.status.pending;
    case "awaiting_confirmation":
      return messages.status.awaitingConfirmation;
    case "failed":
      return messages.status.failed;
    case "cancelled":
      return messages.status.cancelled;
    default:
      return messages.status.unknown;
  }
}

export function enumLabel(
  code: string | null | undefined,
  labels: Record<string, string>,
  fallback: string,
) {
  if (typeof code !== "string" || !/^[a-z]+(_[a-z]+)*$/.test(code))
    return fallback;
  const key = code.replace(/_([a-z])/g, (_, letter: string) =>
    letter.toUpperCase(),
  );
  return Object.hasOwn(labels, key) ? labels[key] : fallback;
}

export function taskTypeLabel(type: string, messages: Dictionary) {
  return enumLabel(type, messages.tasks.types, messages.status.unknown);
}

export function taskStepNameLabel(stepName: string, messages: Dictionary) {
  const steps = messages.tasks.steps;
  return enumLabel(stepName, steps, steps.unspecified);
}

export function runtimeStatusLabel(status: string, messages: Dictionary) {
  switch (status) {
    case "running":
      return messages.status.running;
    case "stopped":
      return messages.status.stopped;
    case "pending":
      return messages.status.pending;
    case "failed":
    case "error":
      return messages.status.failed;
    case "succeeded":
      return messages.status.succeeded;
    case "cancelled":
      return messages.status.cancelled;
    case "online":
      return messages.status.online;
    case "offline":
      return messages.status.offline;
    default:
      return status || messages.status.unknown;
  }
}

export function runtimeStatusTone(status: string): BadgeVariant {
  switch (status) {
    case "running":
      return "info";
    case "succeeded":
      return "success";
    case "stopped":
      return "secondary";
    case "failed":
    case "error":
      return "destructive";
    default:
      return "outline";
  }
}

export function onlineStatusTone(isOnline: boolean): BadgeVariant {
  return isOnline ? "success" : "secondary";
}

export function containerStateTone(state: string): BadgeVariant {
  const s = (state || "").toLowerCase();
  if (s === "running") return "success";
  if (s === "created" || s === "starting") return "info";
  if (s === "paused") return "secondary";
  if (s === "restarting" || s === "unhealthy") return "warning";
  if (s === "exited" || s === "dead" || s === "removing") return "destructive";
  return "secondary";
}

export function isTaskRecent(createdAt: string): boolean {
  const parsed = parseTimestamp(createdAt);
  return parsed ? parsed.getTime() > Date.now() - 86_400_000 : false;
}

export function formatDuration(
  startedAt: string,
  locale = currentLocale(),
): string {
  if (!startedAt) return "-";
  const start = parseTimestamp(startedAt);
  return start ? formatDistance(start, new Date(), locale) : "-";
}

export function formatBytes(bytes: number | string, locale = currentLocale()) {
  const value = Math.max(0, Number(bytes) || 0);
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
  const unitIndex = Math.min(
    Math.floor(Math.log(Math.max(value, 1)) / Math.log(1024)),
    units.length - 1,
  );
  const amount = value / 1024 ** unitIndex;
  return `${new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(amount)} ${units[unitIndex]}`;
}

export function formatShortId(value: string, length = 12) {
  if (!value) {
    return "-";
  }

  return value.length > length ? value.slice(0, length) : value;
}

export function parseJsonList(rawJson: string) {
  if (!rawJson) {
    return null;
  }

  const parsed = JSON.parse(rawJson);
  return Array.isArray(parsed) ? parsed[0] : parsed;
}

export function formatDockerTimestamp(
  timestamp: string,
  locale = currentLocale(),
) {
  if (!timestamp) {
    return "-";
  }

  const parsed = parseDockerTimestamp(timestamp);
  if (!parsed) {
    return timestamp;
  }

  return formatRelativeTime(parsed, new Date(), locale);
}

const dateTimeFormat: Intl.DateTimeFormatOptions = {
  dateStyle: "medium",
  timeStyle: "medium",
};

function currentLocale() {
  if (typeof document !== "undefined" && document.documentElement.lang) {
    return document.documentElement.lang;
  }
  if (typeof navigator !== "undefined") {
    return navigator.languages?.[0] ?? navigator.language;
  }
  return "en-US";
}

function parseTimestamp(value: string): Date | null {
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? null : parsed;
}

function parseDockerTimestamp(value: string): Date | null {
  const cleaned = value.replace(/\s+[+-]\d{4}\s+\w+$/, "");
  return parseTimestamp(cleaned.replace(" ", "T"));
}

function formatDistance(from: Date, to: Date, locale: string) {
  const [amount, unit] = elapsedUnit(from, to);
  return new Intl.NumberFormat(locale, {
    style: "unit",
    unit,
    unitDisplay: "long",
    maximumFractionDigits: 0,
  }).format(amount);
}

function formatRelativeTime(from: Date, to: Date, locale: string) {
  const [amount, unit] = elapsedUnit(from, to);
  const sign = from.getTime() > to.getTime() ? amount : -amount;
  return new Intl.RelativeTimeFormat(locale, { numeric: "auto" }).format(
    sign,
    unit,
  );
}

function elapsedUnit(
  from: Date,
  to: Date,
): [number, Intl.RelativeTimeFormatUnit] {
  const seconds = Math.max(
    0,
    Math.floor(Math.abs(to.getTime() - from.getTime()) / 1000),
  );
  const units: Array<[number, Intl.RelativeTimeFormatUnit]> = [
    [31_536_000, "year"],
    [2_592_000, "month"],
    [604_800, "week"],
    [86_400, "day"],
    [3_600, "hour"],
    [60, "minute"],
    [1, "second"],
  ];
  const [size, unit] = units.find(([size]) => seconds >= size) ?? units.at(-1)!;
  return [Math.floor(seconds / size), unit];
}
