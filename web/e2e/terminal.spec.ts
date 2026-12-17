import { expect, test, type Page } from "@playwright/test";

import { login } from "./helpers";

async function openContainer(page: Page) {
  await login(page, "/nodes/main/docker/containers");
  await page
    .locator('a[href^="/nodes/main/docker/containers/"]')
    .first()
    .click();
}

async function selectColumns(page: Page, columns: number) {
  await page.getByRole("combobox", { name: "columns", exact: true }).click();
  await page
    .getByRole("option", { name: String(columns), exact: true })
    .click();
}

test("task logs render ANSI colors in both themes", async ({ page }) => {
  await page.route("**/api/controller/session", (route) =>
    route.fulfill({ json: { name: "operator" } }),
  );
  await page.route("**/GetCapabilities", (route) =>
    route.fulfill({ json: {} }),
  );
  await page.route("**/GetOperation", (route) =>
    route.fulfill({
      json: { type: "TASK_TYPE_DEPLOY", status: "TASK_STATUS_SUCCEEDED" },
    }),
  );
  await page.route("**/TailOperationLogs", (route) => {
    const payload = Buffer.from(
      JSON.stringify({ content: "Container probe \x1b[32mStarted\x1b[0m\n" }),
    );
    const header = Buffer.alloc(5);
    header.writeUInt32BE(payload.length, 1);
    return route.fulfill({
      contentType: "application/connect+json",
      body: Buffer.concat([header, payload, Buffer.from("\x02\0\0\0\x02{}")]),
    });
  });

  await page.emulateMedia({ colorScheme: "light" });
  await page.goto("/tasks/ansi-test");
  const status = page
    .getByRole("group", { name: "Terminal", exact: true })
    .getByText("Started", { exact: true });
  await expect(status).toHaveCSS("color", "rgb(17, 99, 41)");
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(status).toHaveCSS("color", "rgb(126, 231, 135)");
});

test("the browser session can stream logs and open a real terminal", async ({
  page,
}) => {
  await openContainer(page);
  const terminal = page.getByRole("group", { name: "Terminal", exact: true });

  await page.getByRole("tab", { name: "Logs" }).click();
  await expect(terminal).toContainText("composia-e2e-fixture");

  await page.getByRole("tab", { name: "Terminal" }).click();
  // A line-oriented command proves stdin/stdout without racing the shell's prompt negotiation.
  await page.getByRole("combobox", { name: "Shell" }).click();
  await page.getByRole("option", { name: "Custom" }).click();
  await page
    .getByPlaceholder("Enter command...")
    .fill("awk {print(toupper($0));fflush()}");
  const connected = page
    .waitForEvent("websocket", {
      predicate: (socket) =>
        new URL(socket.url()).pathname.startsWith(
          "/api/controller/ws/container-exec/",
        ),
    })
    .then((socket) =>
      socket.waitForEvent("framereceived", {
        predicate: ({ payload }) =>
          typeof payload === "string" && JSON.parse(payload).type === "ready",
      }),
    );
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await connected;
  await terminal.getByRole("textbox").focus();
  await page.keyboard.insertText("terminal-ok");
  await page.keyboard.press("Enter");
  await expect(terminal).toContainText("TERMINAL-OK");
});

test.describe("mobile terminal", () => {
  test.use({
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
  });

  test("logs pan horizontally and keep the reader's place as output arrives", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      const fetch = window.fetch;
      window.fetch = (input, options) => {
        if (!String(input).includes("/GetContainerLogs"))
          return fetch(input, options);
        return Promise.resolve(
          new Response(
            new ReadableStream({
              start(controller) {
                const write = (text: string) => {
                  const payload = new TextEncoder().encode(
                    JSON.stringify({ content: text }),
                  );
                  const frame = new Uint8Array(payload.length + 5);
                  new DataView(frame.buffer).setUint32(1, payload.length);
                  frame.set(payload, 5);
                  controller.enqueue(frame);
                };
                write(
                  [
                    "first",
                    "  last  word",
                    ...Array.from({ length: 120 }, (_, i) => `row-${i}`),
                  ].join("\n"),
                );
                window.addEventListener("test-output", () =>
                  write("\nnew output"),
                );
              },
            }),
            { headers: { "Content-Type": "application/connect+json" } },
          ),
        );
      };
    });
    await openContainer(page);
    await page.getByRole("tab", { name: "Logs" }).click();
    const term = page.getByRole("group", { name: "Terminal", exact: true });
    const offset = () => term.evaluate((el) => el.scrollTop);
    await expect.poll(offset).toBeGreaterThan(0);
    await term.scrollIntoViewIfNeeded();

    const box = (await term.boundingBox())!;
    const client = await page.context().newCDPSession(page);
    const y = box.y + box.height / 2;
    for (const [type, x] of [
      ["touchStart", 0.85],
      ["touchMove", 0.55],
      ["touchMove", 0.15],
    ] as const) {
      await client.send("Input.dispatchTouchEvent", {
        type,
        touchPoints: [{ x: box.x + x * box.width, y }],
      });
    }
    await client.send("Input.dispatchTouchEvent", {
      type: "touchEnd",
      touchPoints: [],
    });
    await expect
      .poll(() => term.evaluate((el) => el.scrollLeft))
      .toBeGreaterThan(0);
    await term.evaluate((el) => el.scrollTo(0, 0));
    const first = term.locator(".term-row").first();
    await expect(first).toHaveText("first");
    await page.evaluate(() => window.dispatchEvent(new Event("test-output")));
    await expect(term.locator(".term-row").last()).toHaveText("new output");
    expect(await offset()).toBe(0);

    const copied = await term.evaluate((el) => {
      const [first, second] = el.querySelectorAll(".term-row");
      const range = document.createRange();
      range.setStart(first, 0);
      range.setEnd(second.firstChild!.firstChild!, 24);
      const selection = document.getSelection()!;
      selection.removeAllRanges();
      selection.addRange(range);
      const clipboardData = new DataTransfer();
      el.dispatchEvent(
        new ClipboardEvent("copy", {
          clipboardData,
          bubbles: true,
          cancelable: true,
        }),
      );
      return clipboardData.getData("text/plain");
    });
    expect(copied).toBe("first\n  last  word");
  });
});

test("a wide viewport does not override the chosen shell width", async ({
  page,
}) => {
  await openContainer(page);
  await page.getByRole("tab", { name: "Terminal" }).click();
  await selectColumns(page, 80);
  const row = page.locator(".wterm .term-row").first();
  await expect.poll(() => row.evaluate((el) => el.textContent.length)).toBe(80);
  const term = page.getByRole("group", { name: "Terminal", exact: true });
  await page.emulateMedia({ colorScheme: "light" });
  await expect(term).toHaveCSS("background-color", "rgb(255, 255, 255)");
  await page.emulateMedia({ colorScheme: "dark" });
  await expect(term).toHaveCSS("background-color", "rgb(13, 17, 23)");

  await page.route("**/OpenContainerExec", (route) =>
    route.fulfill({ json: { websocketPath: "/terminal-test" } }),
  );
  const sizes: number[] = [];
  await page.routeWebSocket("**/terminal-test", (socket) => {
    socket.onMessage((message) => {
      if (typeof message === "string") sizes.push(JSON.parse(message).cols);
    });
  });
  const request = page.waitForRequest("**/OpenContainerExec");
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  expect((await request).postDataJSON().cols).toBe(80);
  await selectColumns(page, 120);
  await expect.poll(() => sizes.at(-1)).toBe(120);
  await expect
    .poll(() => row.evaluate((el) => el.textContent.length))
    .toBe(120);
});
