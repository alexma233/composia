import type { ConnectError } from "@connectrpc/connect";

export const controllerRpcTimeoutMs = 30_000;

export function controllerProcedure(path: string): string {
  return `/api/controller${path}`;
}

export class ControllerRpcError extends Error {
  readonly status: number;
  readonly code: string | null;
  readonly procedure: string;
  readonly reasonCode?: string;
  declare readonly cause?: ConnectError;

  constructor(options: {
    message: string;
    status: number;
    code?: string | null;
    procedure: string;
    cause?: ConnectError;
    reasonCode?: string;
  }) {
    super(options.message, { cause: options.cause });
    this.name = "ControllerRpcError";
    this.status = options.status;
    this.reasonCode = options.reasonCode;
    this.code = options.code ?? null;
    this.procedure = options.procedure;
  }
}
