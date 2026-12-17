import { Code, ConnectError, createConnectRouter } from "@connectrpc/connect";
import { createFetchHandler } from "@connectrpc/connect/protocol";
import { assert, assertEquals, assertRejects } from "jsr:@std/assert@1.0.19";

import { EditErrorSchema } from "../gen/proto/composia/controller/v1/repo_pb.ts";
import { controllerEditErrorCode } from "./controller-edit-error.ts";
import { DockerCommandService } from "../gen/proto/composia/controller/v1/container_pb.ts";
import {
  ServiceAction,
  ServiceCommandService,
} from "../gen/proto/composia/controller/v1/service_pb.ts";
import {
  CapabilitySchema,
  SystemService,
} from "../gen/proto/composia/controller/v1/system_pb.ts";
import { OperationService } from "../gen/proto/composia/controller/v1/task_pb.ts";
import {
  ControllerRpcError,
  loadSystemStatus,
  runServiceAction,
} from "./controller.ts";
import { controllerClient } from "./controller-transport.ts";
import { streamContainerLogs, streamTaskLogs } from "./log-stream.ts";

const system = controllerClient(SystemService);

Deno.test(
  "Connect-Web sends typed unary requests and open-ended log streams to a Connect router",
  async () => {
    const actions = [];
    const router = createConnectRouter({ requireConnectProtocolHeader: true })
      .rpc(SystemService.method.getSystemStatus, () => ({
        configuredNodeCount: 18446744073709551615n,
        now: { seconds: 1n, nanos: 123456789 },
      }))
      .rpc(ServiceCommandService.method.runServiceAction, (request) => {
        actions.push([request.action, request.backupBeforeUpdate]);
        return { attempts: [{ operationId: "queued" }] };
      })
      .rpc(OperationService.method.tailOperationLogs, async function* ({ id }) {
        yield { content: id };
        yield { content: "done" };
      })
      .rpc(
        DockerCommandService.method.getContainerLogs,
        async function* ({ nodeId, containerId, tail }) {
          yield { content: `${nodeId}/${containerId}:${tail}` };
        },
      );
    const original = globalThis.fetch;
    globalThis.fetch = (path, init) => {
      const handler = router.handlers.find(
        (h) => `/api/controller${h.requestPath}` === path,
      );
      assert(handler, path);
      assertEquals(init.method, "POST");
      assertEquals(init.cache, "no-store");
      assertEquals(init.headers.get("X-Composia-Source"), "web");
      assertEquals(init.headers.get("Connect-Protocol-Version"), "1");
      const unary = handler.method.methodKind === "unary";
      assertEquals(
        init.headers.get("Connect-Timeout-Ms"),
        unary ? "30000" : null,
      );
      assertEquals(
        init.headers.get("Content-Type"),
        unary ? "application/json" : "application/connect+json",
      );
      return createFetchHandler(handler)(
        new Request(`https://controller.test${path}`, init),
      );
    };
    try {
      const status = await loadSystemStatus();
      assertEquals(status.configuredNodeCount, "18446744073709551615");
      assertEquals(status.now, "1970-01-01T00:00:01.123456789Z");
      assertEquals(JSON.parse(JSON.stringify(status)), status);
      for (const backupBeforeUpdate of [undefined, false, true]) {
        const { tasks } = await runServiceAction("app", "update", {
          backupBeforeUpdate,
        });
        assertEquals(tasks[0].taskId, "queued");
      }
      assertEquals(
        actions,
        [undefined, false, true].map((value) => [ServiceAction.UPDATE, value]),
      );
      const { signal } = new AbortController();
      const lines = [];
      for await (const message of streamTaskLogs("op", signal))
        lines.push(message.content);
      for await (const message of streamContainerLogs(
        "node",
        "app",
        "20",
        signal,
      ))
        lines.push(message.content);
      assertEquals(lines, ["op", "done", "node/app:20"]);
    } finally {
      globalThis.fetch = original;
    }
  },
);

Deno.test(
  "controller errors retain the actual HTTP status, unprefixed message, code and Connect details",
  async () => {
    const original = globalThis.fetch;
    const message = 'base_revision "old" does not match current HEAD "new"';
    const {
      handlers: [handler],
    } = createConnectRouter().rpc(SystemService.method.getSystemStatus, () => {
      throw new ConnectError(message, Code.FailedPrecondition, undefined, [
        { desc: CapabilitySchema, value: { enabled: true } },
        { desc: EditErrorSchema, value: { reasonCode: "EDIT_PATH_EXISTS" } },
      ]);
    });
    try {
      globalThis.fetch = (path, init) =>
        createFetchHandler(handler)(
          new Request(`https://controller.test${path}`, init),
        );
      const error = await assertRejects(loadSystemStatus, ControllerRpcError);
      assertEquals(controllerEditErrorCode(error), "EDIT_PATH_EXISTS");
      assertEquals(error.status, 400);
      assertEquals(error.code, "failed_precondition");
      assertEquals(error.message, message);
      assertEquals(
        error.procedure,
        "/api/controller/composia.controller.v1.SystemService/GetSystemStatus",
      );
      assert(error.cause instanceof ConnectError);
      assertEquals(error.cause.findDetails(CapabilitySchema)[0].enabled, true);

      globalThis.fetch = () =>
        Response.json(
          { code: "failed_precondition", message },
          { status: 412 },
        );
      const conflict = await assertRejects(
        loadSystemStatus,
        ControllerRpcError,
      );
      assertEquals(conflict.status, 412);
      assertEquals(conflict.code, "failed_precondition");
      globalThis.fetch = () =>
        new Response("private proxy error", { status: 502 });
      const proxy = await assertRejects(loadSystemStatus, ControllerRpcError);
      assertEquals(proxy.status, 502);
      assertEquals(proxy.code, null);
      assertEquals(proxy.message, "Controller request failed.");
    } finally {
      globalThis.fetch = original;
    }
  },
);

Deno.test(
  "a 401 redirects to sign-in with the current path and query",
  async () => {
    const original = globalThis.fetch;
    let redirect;
    globalThis.window = {
      location: {
        href: "https://controller.test/tasks?nodeId=main#step",
        replace: (path) => (redirect = path),
      },
    };
    globalThis.fetch = () =>
      Response.json({ code: "unauthenticated" }, { status: 401 });
    try {
      const error = await assertRejects(loadSystemStatus, ControllerRpcError);
      assertEquals(error.status, 401);
      assertEquals(redirect, "/login?next=%2Ftasks%3FnodeId%3Dmain");
    } finally {
      delete globalThis.window;
      globalThis.fetch = original;
    }
  },
);

Deno.test(
  "cancellation and deadlines remain active while reading a unary response body",
  async () => {
    const original = globalThis.fetch;
    globalThis.fetch = (_url, { signal }) =>
      new Response(
        new ReadableStream({
          start(controller) {
            signal.addEventListener(
              "abort",
              () => controller.error(signal.reason),
              { once: true },
            );
          },
        }),
        { headers: { "Content-Type": "application/json" } },
      );
    try {
      const request = new AbortController();
      const pending = system.getSystemStatus({}, { signal: request.signal });
      request.abort();
      const canceled = await assertRejects(() => pending, ConnectError);
      assertEquals(canceled.code, Code.Canceled);
      const timeout = await assertRejects(
        () => system.getSystemStatus({}, { timeoutMs: 5 }),
        ControllerRpcError,
      );
      assertEquals(timeout.status, 504);
      assertEquals(timeout.code, "DEADLINE_EXCEEDED");
    } finally {
      globalThis.fetch = original;
    }
  },
);
