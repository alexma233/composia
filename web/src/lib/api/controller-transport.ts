import { type DescService, toJson } from "@bufbuild/protobuf";
import { type Timestamp, TimestampSchema } from "@bufbuild/protobuf/wkt";
import {
  Code,
  ConnectError,
  createClient,
  type Transport,
} from "@connectrpc/connect";
import { createMethodUrl } from "@connectrpc/connect/protocol";
import { codeToString } from "@connectrpc/connect/protocol-connect";
import { createConnectTransport } from "@connectrpc/connect-web";

import {
  ControllerRpcError,
  controllerProcedure,
  controllerRpcTimeoutMs,
} from "./controller-rpc.ts";
import { loginPath } from "./session.ts";

const baseUrl = controllerProcedure("");

const controllerFetch: typeof fetch = async (input, init) => {
  const headers = new Headers(init?.headers);
  headers.set("X-Composia-Source", "web");
  const response = await fetch(input, { ...init, headers, cache: "no-store" });
  if (response.status === 401 && typeof window !== "undefined") {
    window.location.replace(loginPath(new URL(window.location.href)));
  }
  return response;
};

const transport: Transport = {
  // Log streams have no deadline; their lifetime is controlled by the caller.
  stream: createConnectTransport({ baseUrl, fetch: controllerFetch }).stream,
  async unary(method, signal, timeoutMs, headers, input, context) {
    // Connect codes don't uniquely identify the HTTP status returned by a controller or proxy.
    let status: number | undefined;
    const rpc = createConnectTransport({
      baseUrl,
      defaultTimeoutMs: controllerRpcTimeoutMs,
      async fetch(url, init) {
        const response = await controllerFetch(url, init);
        if (!response.ok) status = response.status;
        return response;
      },
    });
    try {
      return await rpc.unary(
        method,
        signal,
        timeoutMs,
        headers,
        input,
        context,
      );
    } catch (cause) {
      if (!(cause instanceof ConnectError)) throw cause;
      const procedure = createMethodUrl(baseUrl, method);
      if (cause.code === Code.DeadlineExceeded && !cause.isWireError) {
        throw new ControllerRpcError({
          message: "Controller request timed out.",
          status: 504,
          code: "DEADLINE_EXCEEDED",
          procedure,
          cause,
        });
      }
      if (!status) throw cause;
      const reasonCode = cause.details.length
        ? cause.findDetails(
            (await import("../gen/proto/composia/controller/v1/repo_pb.ts"))
              .EditErrorSchema,
          )[0]?.reasonCode
        : undefined;
      throw new ControllerRpcError({
        message:
          cause.isWireError && cause.rawMessage
            ? cause.rawMessage
            : "Controller request failed.",
        status,
        reasonCode,
        code: cause.isWireError ? codeToString(cause.code) : null,
        procedure,
        cause,
      });
    }
  },
};

export function controllerClient<T extends DescService>(service: T) {
  return createClient(service, transport);
}

// Date would truncate the controller's nanosecond precision.
export function timestamp(value?: Timestamp): string {
  return value ? toJson(TimestampSchema, value) : "";
}
