import { expect, test, type Page, type Route } from "@playwright/test";
import { submitLoginForm } from "./helpers";

const api = "**/api/controller/**";
const workspace = {
  folder: "demo",
  serviceName: "demo",
  hasMeta: true,
  isDeclared: true,
  actions: {
    restart: { enabled: true },
    imageCheck: { enabled: true },
    update: { enabled: true },
  },
};
const head = (
  headRevision: string,
  syncStatus = "local_only",
  lastSyncError = "",
) => ({
  headRevision,
  branch: "main",
  cleanWorktree: true,
  syncStatus,
  lastSyncError,
});
const filePaths = (paths: string[]) => ({
  entries: paths.map((name) => ({
    name,
    path: `demo/${name}`,
    isDir: false,
    size: 8,
  })),
});
const fail = (
  route: Route,
  status: number,
  code: string,
  message = "private controller detail",
) => route.fulfill({ status, json: { code, message } });
const unavailable = (route: Route) => fail(route, 503, "unavailable");

async function mockController(
  page: Page,
  routes: Record<string, (route: Route) => Promise<void>> = {},
) {
  await page.route(api, async (route) => {
    const method = new URL(route.request().url()).pathname.split("/").at(-1)!;
    if (routes[method]) return routes[method](route);
    const replies: Record<string, object> = {
      session: { name: "review-test" },
      GetCapabilities: {},
      GetSystemStatus: {
        version: "test",
        serviceCount: 7,
        runningServiceCount: 3,
        configuredNodeCount: 2,
        onlineNodeCount: 1,
      },
      GetCurrentConfig: {},
      ListRepoCommits: {},
      GetRepoHead: head("base-revision"),
      GetServiceWorkspace: { workspace },
      ListServiceWorkspaces: { workspaces: [workspace] },
      ListRepoFiles: filePaths(["docker-compose.yaml", "unopened.txt"]),
      GetRepoFile: { content: "# original" },
      ListOperations: { operations: [], totalCount: 0 },
      ListBackups: { backups: [], totalCount: 0 },
      ListServiceInstances: {},
      GetServiceImageUpdateChecks: {},
    };
    if (!(method in replies))
      throw new Error(`Unmocked controller procedure: ${method}`);
    return route.fulfill({ json: replies[method] });
  });
}

function gate() {
  let release!: () => void;
  const wait = new Promise<void>((resolve) => (release = resolve));
  return { wait, release };
}

function editor(page: Page) {
  return page
    .getByRole("region", { name: "Code editor" })
    .locator(".cm-content");
}

async function edit(page: Page, text: string) {
  await editor(page).click();
  await page.keyboard.press("Control+a");
  await page.keyboard.insertText(text);
}

const saveButton = (page: Page) =>
  page.getByRole("button", { name: "Save", exact: true });

async function chooseOperation(page: Page, name: string) {
  await page.getByRole("button", { name: "Operations", exact: true }).click();
  await page.getByRole("menuitem", { name, exact: true }).click();
}

async function fileAction(page: Page, path: string, name: string) {
  await page
    .getByRole("button", { name: "Actions for " + path, exact: true })
    .click();
  await page.getByRole("menuitem", { name, exact: true }).click();
}

async function expectRevision(page: Page, revision: string) {
  await page.getByTitle("Version information").click();
  await expect(
    page.getByRole("dialog").getByText(revision, { exact: true }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toHaveCount(0);
}

async function createPath(
  page: Page,
  kind: "New file" | "New folder",
  name: string,
) {
  await page.getByRole("button", { name: kind, exact: true }).click();
  await page.getByRole("textbox", { name: kind, exact: true }).fill(name);
  await page.getByRole("button", { name: "Create", exact: true }).click();
}

test("New file uses create-only for both open and unopened paths and fails closed on old controllers", async ({
  page,
}) => {
  const paths: string[] = [];
  let upserts = 0;
  await mockController(page, {
    CreateRepoFile: (route) => {
      const { path } = route.request().postDataJSON();
      paths.push(path);
      return path.endsWith("unsupported.txt")
        ? fail(route, 501, "unimplemented")
        : fail(route, 400, "failed_precondition", "repo path already exists");
    },
    UpdateRepoFile: (route) => {
      upserts++;
      return unavailable(route);
    },
  });
  await page.goto("/services/demo");
  await expect(editor(page)).toContainText("# original");
  await createPath(page, "New file", "docker-compose.yaml");
  const error = page.getByText(
    "That path already exists. Choose a different name.",
  );
  await expect(error).toBeVisible();
  const path = page.getByRole("textbox", { name: "New file", exact: true });
  await path.fill("unopened.txt");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect
    .poll(() => paths)
    .toEqual(["demo/docker-compose.yaml", "demo/unopened.txt"]);
  await expect(error).toBeVisible();
  await path.fill("unsupported.txt");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByText(/does not support safe creation/)).toBeVisible();
  expect(upserts).toBe(0);
  await expect(editor(page)).toContainText("# original");
});

test("Create service sends one scaffold RPC and preserves folder input after a rejection", async ({
  page,
}) => {
  const creates: object[] = [];
  await mockController(page, {
    CreateRepoServiceFolder: (route) => {
      const body = route.request().postDataJSON();
      creates.push(body);
      return body.path === "demo"
        ? fail(route, 400, "failed_precondition", "repo path already exists")
        : route.fulfill({ json: { commitId: "scaffold-revision" } });
    },
    GetServiceWorkspace: (route) =>
      route.fulfill({ json: { workspace: { folder: "new-demo" } } }),
    ListRepoFiles: (route) => route.fulfill({ json: { entries: [] } }),
  });
  await page.goto("/services");
  await page.getByRole("button", { name: "Create service" }).click();
  const folder = page.getByLabel("Folder name");
  await folder.fill("demo");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(
    page.getByText("That path already exists. Choose a different name."),
  ).toBeVisible();
  await expect(folder).toHaveValue("demo");
  await folder.fill("new-demo");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page).toHaveURL("/services/new-demo");
  expect(creates).toEqual([
    { path: "demo", baseRevision: "base-revision" },
    { path: "new-demo", baseRevision: "base-revision" },
  ]);
});

test("Workspace saves its submitted snapshot and tree retry does not replay the write", async ({
  page,
}) => {
  const pending = gate();
  const writes: { content: string; baseRevision: string }[] = [];
  let treeReads = 0;
  let breakTree = false;
  await mockController(page, {
    ListRepoFiles: (route) => {
      treeReads++;
      return breakTree
        ? unavailable(route)
        : route.fulfill({ json: filePaths(["docker-compose.yaml"]) });
    },
    UpdateRepoFile: async (route) => {
      writes.push(route.request().postDataJSON());
      if (writes.length === 1) {
        await pending.wait;
        breakTree = true;
      }
      await route.fulfill({
        json: { commitId: `commit-${writes.length}`, syncStatus: "local_only" },
      });
    },
  });
  await page.goto("/services/demo");
  await edit(page, "# submitted");
  await saveButton(page).click();
  await expect.poll(() => writes.length).toBe(1);
  await edit(page, "# newer draft");
  await page.keyboard.press("Control+s");
  await expect(saveButton(page)).toBeDisabled();
  pending.release();
  await expect(
    page.getByText(/Changes were committed, but the file tree/),
  ).toBeVisible();
  await expectRevision(page, "commit-1");
  await expect(editor(page)).toContainText("# newer draft");
  await expect(saveButton(page)).toBeEnabled();
  breakTree = false;
  const beforeRetry = treeReads;
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(
    page.getByText(/Changes were committed, but the file tree/),
  ).toHaveCount(0);
  expect(treeReads).toBeGreaterThan(beforeRetry);
  expect(writes).toHaveLength(1);
  await saveButton(page).click();
  await expect
    .poll(() =>
      writes.map(({ content, baseRevision }) => [content, baseRevision]),
    )
    .toEqual([
      ["# submitted", "base-revision"],
      ["# newer draft", "commit-1"],
    ]);
});

test("Workspace create, mkdir, move and remove stay committed when tree reads fail", async ({
  page,
}) => {
  let breakTree = false;
  const writes: string[] = [];
  const commit = (method: string, route: Route) => {
    writes.push(method);
    expect(route.request().postDataJSON().baseRevision).toBe(
      writes.length === 1 ? "base-revision" : `revision-${writes.length - 1}`,
    );
    breakTree = true;
    return route.fulfill({
      json: { commitId: `revision-${writes.length}`, syncStatus: "local_only" },
    });
  };
  await mockController(page, {
    ListRepoFiles: (route) =>
      breakTree
        ? unavailable(route)
        : route.fulfill({
            json: filePaths(["docker-compose.yaml", "added.txt"]),
          }),
    CreateRepoFile: (route) => commit("file", route),
    CreateRepoDirectory: (route) => commit("directory", route),
    MoveRepoPath: (route) => commit("move", route),
    DeleteRepoPath: (route) => commit("remove", route),
  });
  await page.goto("/services/demo");
  await createPath(page, "New file", "added.txt");
  await expectRevision(page, "revision-1");
  await expect(
    page.getByText(/Changes were committed, but the file tree/),
  ).toBeVisible();
  await createPath(page, "New folder", "snippets");
  await expectRevision(page, "revision-2");
  await fileAction(page, "added.txt", "Rename");
  await page.getByRole("textbox", { name: "Rename" }).fill("moved");
  await page.getByRole("button", { name: "Apply", exact: true }).click();
  await expectRevision(page, "revision-3");
  await fileAction(page, "docker-compose.yaml", "Delete");
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  await expectRevision(page, "revision-4");
  expect(writes).toEqual(["file", "directory", "move", "remove"]);
});

test("A pending folder deletion locks only its editors and unlocks them on failure", async ({
  page,
}) => {
  const pending = gate();
  await mockController(page, {
    ListRepoFiles: (route) =>
      route.fulfill({
        json: {
          entries: [
            ...filePaths(["outside.txt"]).entries,
            { name: "dir", path: "demo/dir", isDir: true },
            { name: "file.txt", path: "demo/dir/file.txt" },
          ],
        },
      }),
    DeleteRepoPath: async (route) => {
      await pending.wait;
      return unavailable(route);
    },
  });
  await page.goto("/services/demo?file=dir/file.txt");
  await fileAction(page, "outside.txt", "Open in right pane");
  const panes = editor(page);
  await expect(panes).toHaveCount(2);
  await fileAction(page, "dir", "Delete");
  await page.getByRole("button", { name: "Delete", exact: true }).click();
  try {
    await expect(panes.first()).toHaveAttribute("contenteditable", "false");
    await panes.last().click();
    await page.keyboard.insertText("outside draft");
    await expect(panes.last()).toContainText("outside draft");
  } finally {
    pending.release();
  }
  await expect(panes.first()).toHaveAttribute("contenteditable", "true");
  await expect(panes.first()).toHaveText("# original");
});

test("Single view keeps the only right-hand file and restores its cursor after a tab switch", async ({
  page,
}) => {
  await mockController(page, {
    GetRepoFile: (route) =>
      route.fulfill({ json: { content: "# line\n".repeat(200) + "last" } }),
  });
  await page.goto("/services/demo");
  await page.getByRole("button", { name: "Close docker-compose.yaml" }).click();
  await fileAction(page, "unopened.txt", "Open in right pane");
  await editor(page).waitFor();
  await page.getByRole("button", { name: "Single view" }).click();
  await expect(editor(page)).toHaveAccessibleName("Code editor: unopened.txt");
  await editor(page).press("Control+End");
  await page.keyboard.insertText(" A");
  await expect(editor(page)).toContainText("last A");
  const tree = page.locator("aside");
  await tree
    .getByRole("button", { name: "docker-compose.yaml", exact: true })
    .click();
  await expect(editor(page)).toHaveAccessibleName(
    "Code editor: docker-compose.yaml",
  );
  await tree.getByRole("button", { name: /^unopened\.txt/ }).click();
  await expect(editor(page)).toBeFocused();
  await page.keyboard.insertText(" B");
  await expect(editor(page)).toContainText("last A B");
});

test("Split editors keep distinct files, scroll positions and save targets", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1366, height: 768 });
  const writes: string[] = [];
  await mockController(page, {
    ListRepoFiles: (route) =>
      route.fulfill({
        json: filePaths(["docker-compose.yaml", "notes.txt", "third.txt"]),
      }),
    GetRepoFile: (route) => {
      const { path } = route.request().postDataJSON();
      return route.fulfill({
        json: { content: ("# " + path + "\n").repeat(180) },
      });
    },
    UpdateRepoFile: (route) => {
      writes.push(route.request().postDataJSON().path);
      return route.fulfill({ json: { commitId: "saved-right" } });
    },
  });
  await page.goto("/services/demo");
  const tree = page.locator("aside");
  const panes = page.locator(".cm-scroller");
  const positions = () =>
    panes.evaluateAll((els) => els.map((el) => el.scrollTop));
  await fileAction(page, "notes.txt", "Open in right pane");
  await expect(panes).toHaveCount(2);
  await expect(editor(page).last()).toHaveAccessibleName(
    "Code editor: notes.txt",
  );
  await expect(editor(page).first()).toContainText("docker-compose.yaml");
  await expect(editor(page).last()).toContainText("notes.txt");
  await editor(page).last().locator(".cm-line").first().click();
  await page.keyboard.insertText("# draft ");
  await expect(saveButton(page).first()).toBeDisabled();
  await expect(saveButton(page).last()).toBeEnabled();
  await saveButton(page).last().click();
  await expect.poll(() => writes).toEqual(["demo/notes.txt"]);
  await panes.last().hover();
  await page.mouse.wheel(0, 300);
  await expect.poll(async () => (await positions())[1]).toBeGreaterThan(0);
  const [, right] = await positions();
  await panes.first().hover();
  await page.mouse.wheel(0, 240);
  await expect.poll(async () => (await positions())[0]).toBeGreaterThan(0);
  expect((await positions())[1]).toBe(right);
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
  await tree.getByRole("button", { name: "notes.txt", exact: true }).click();
  await expect(editor(page).last()).toBeFocused();
  await tree.getByRole("button", { name: "third.txt", exact: true }).click();
  await expect(editor(page).first()).toContainText("third.txt");
  await expect(editor(page).last()).toContainText("notes.txt");
  await page.getByRole("button", { name: "Tasks & backups" }).click();
  await expect(
    page.getByRole("heading", { name: "Recent backups" }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(
    page.getByRole("heading", { name: "Recent backups" }),
  ).toHaveCount(0);
  expect((await positions())[1]).toBe(right);
});

test("Mobile file actions filter paths without opening the target or losing the current draft", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const reads: string[] = [];
  const deletes: string[] = [];
  await mockController(page, {
    ListRepoFiles: (route) =>
      route.fulfill({
        json: {
          entries: [
            ...filePaths(["docker-compose.yaml", "other.txt"]).entries,
            { name: "html", path: "demo/html", isDir: true },
            { name: "index.html", path: "demo/html/index.html", isDir: false },
          ],
        },
      }),
    GetRepoFile: (route) => {
      reads.push(route.request().postDataJSON().path);
      return route.fulfill({ json: { content: "# original" } });
    },
    DeleteRepoPath: (route) => {
      deletes.push(route.request().postDataJSON().path);
      return route.fulfill({ json: { commitId: "deleted-index" } });
    },
  });
  await page.goto("/services/demo?file=docker-compose.yaml");
  await edit(page, "# retained");
  const dialog = page.getByRole("dialog");
  const files = page.getByRole("button", { name: /^docker-compose\.yaml/ });
  await files.click();
  const search = dialog.getByRole("textbox", { name: "Search files or paths" });
  await search.fill("HTML/INDEX");
  await expect(
    dialog.getByRole("button", { name: "html", exact: true }),
  ).toBeVisible();
  await expect(dialog.getByText("other.txt")).toHaveCount(0);
  await fileAction(page, "html/index.html", "Rename");
  await expect(dialog.getByRole("textbox", { name: "Rename" })).toHaveValue(
    "html/index.html",
  );
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await fileAction(page, "html/index.html", "Delete");
  await expect(dialog.getByText("Delete html/index.html?")).toBeVisible();
  expect(deletes).toEqual([]);
  await dialog.getByRole("button", { name: "Delete", exact: true }).click();
  await expect.poll(() => deletes).toEqual(["demo/html/index.html"]);
  expect(reads).toEqual(["demo/docker-compose.yaml"]);
  await dialog.getByRole("button", { name: "New file", exact: true }).click();
  await expect(dialog.getByRole("textbox", { name: "New file" })).toBeVisible();
  const bounds = (await dialog.boundingBox())!;
  expect(Math.abs(bounds.y * 2 + bounds.height - 844)).toBeLessThan(2);
  await page.keyboard.press("Escape");
  await expect(editor(page)).toHaveText("# retained");
});

test("Mobile switching restores the file's own scroll position and draft", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await mockController(page, {
    GetRepoFile: (route) =>
      route.fulfill({ json: { content: "# line\n".repeat(200) } }),
  });
  await page.goto("/services/demo");
  const scroller = page.locator(".cm-scroller");
  await editor(page).locator(".cm-line").first().click();
  await page.keyboard.insertText("# mobile draft");
  await scroller.evaluate((el) => (el.scrollTop = 450));
  const offset = () => scroller.evaluate((el) => el.scrollTop);
  await expect.poll(offset).toBeGreaterThan(350);
  const files = page.getByRole("dialog", { name: "Files" });
  await page.getByRole("button", { name: /^docker-compose\.yaml/ }).click();
  await files
    .getByRole("button", { name: "unopened.txt", exact: true })
    .click();
  await expect(files).toHaveCount(0);
  await expect.poll(offset).toBe(0);
  await page.getByRole("button", { name: "unopened.txt", exact: true }).click();
  await files.getByRole("button", { name: /^docker-compose\.yaml/ }).click();
  await expect(files).toHaveCount(0);
  await expect.poll(offset).toBeGreaterThan(350);
  await expect(saveButton(page)).toBeEnabled();
  await scroller.evaluate((el) => (el.scrollTop = 0));
  await expect(editor(page)).toContainText("mobile draft");
});

test("Mobile can reopen a conflicting draft when its path becomes a directory", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  let replaced = false;
  await mockController(page, {
    ListRepoFiles: (route) =>
      route.fulfill({
        json: {
          entries: [
            { path: "demo/notes", name: "notes", isDir: replaced },
            ...filePaths(["other.txt"]).entries,
          ],
        },
      }),
    GetRepoHead: (route) =>
      route.fulfill({ json: head(replaced ? "next" : "base") }),
    UpdateRepoFile: (route) => {
      replaced = true;
      return fail(
        route,
        412,
        "failed_precondition",
        'base_revision "base" does not match current HEAD "next"',
      );
    },
  });
  await page.goto("/services/demo?file=notes");
  await edit(page, "my draft");
  await saveButton(page).click();
  await page.getByRole("button", { name: "Load latest revision" }).click();
  const review = page.getByRole("button", { name: "Use latest as base" });
  await expect(review).toBeVisible();
  const dialog = page.getByRole("dialog");
  await page.getByRole("button", { name: /^notes/ }).click();
  await dialog.getByRole("button", { name: "other.txt", exact: true }).click();
  await page.getByRole("button", { name: "other.txt", exact: true }).click();
  const draft = dialog.getByRole("button", { name: "notes *", exact: true });
  await expect(draft).toBeVisible();
  expect(
    await draft.evaluate((button) => button.scrollWidth <= button.clientWidth),
  ).toBe(true);
  await draft.click();
  await expect(editor(page)).toHaveText("my draft");
  await expect(review).toBeVisible();
});

test("One activity panel links directly to both task and backup details", async ({
  page,
}) => {
  await mockController(page, {
    ListOperations: (route) =>
      route.fulfill({
        json: {
          operations: [
            {
              operationId: "live",
              status: "TASK_STATUS_RUNNING",
              type: "TASK_TYPE_BACKUP",
            },
          ],
        },
      }),
    ListBackups: (route) =>
      route.fulfill({
        json: {
          backups: [
            { backupId: "one", dataName: "uploads", status: "succeeded" },
          ],
        },
      }),
  });
  await page.goto("/services/demo");
  await page.getByRole("button", { name: "Tasks & backups" }).click();
  await expect(page.locator('a[href="/tasks/live"]')).toBeVisible();
  await expect(page.locator('a[href="/backups/one"]')).toBeVisible();
});

test("Workspace stale revision requires reviewing latest contents without losing the draft", async ({
  page,
}) => {
  let changed = false;
  const writes: { content: string; baseRevision: string }[] = [];
  await mockController(page, {
    GetRepoHead: (route) =>
      route.fulfill({ json: head(changed ? "external" : "base-revision") }),
    GetRepoFile: (route) =>
      route.fulfill({
        json: { content: changed ? "# external change" : "# original" },
      }),
    UpdateRepoFile: (route) => {
      const body = route.request().postDataJSON();
      writes.push(body);
      changed = true;
      return writes.length === 1
        ? fail(
            route,
            400,
            "failed_precondition",
            'base_revision "base-revision" does not match current HEAD "external"',
          )
        : route.fulfill({ json: { commitId: "reconciled" } });
    },
  });
  await page.goto("/services/demo");
  await edit(page, "# draft");
  await saveButton(page).click();
  await expect(page.getByText(/base revision is out of date/)).toBeVisible();
  await page.getByRole("button", { name: "Load latest revision" }).click();
  await expect(
    page.getByText("# external change", { exact: true }),
  ).toBeVisible();
  await expect(editor(page)).toContainText("# draft");
  await expect(saveButton(page)).toBeDisabled();
  expect(writes).toHaveLength(1);
  await page.getByRole("button", { name: "Use latest as base" }).click();
  await saveButton(page).click();
  await expect.poll(() => writes.at(-1)?.baseRevision).toBe("external");
  expect(writes.at(-1)?.content).toBe("# draft");
});

test("Config saves preserve newer YAML and distinguish validation, conflict, and temporary failure", async ({
  page,
}) => {
  const pending = gate();
  const writes: { yaml: string; baseRevision: string }[] = [];
  let latest = false;
  await mockController(page, {
    GetEditableConfig: (route) =>
      route.fulfill({
        json: latest
          ? { yaml: "external: true", revision: "external" }
          : { yaml: "original: true", revision: "config-0" },
      }),
    UpdateEditableConfig: async (route) => {
      writes.push(route.request().postDataJSON());
      switch (writes.length) {
        case 1:
          await pending.wait;
          return route.fulfill({ json: { revision: "config-1" } });
        case 2:
          return fail(route, 400, "invalid_argument");
        case 3:
          return unavailable(route);
        case 4:
          latest = true;
          return fail(
            route,
            400,
            "failed_precondition",
            'base_revision "config-1" does not match current config revision "external"',
          );
        default:
          return route.fulfill({ json: { revision: "config-2" } });
      }
    },
  });
  await page.goto("/settings");
  await page.getByRole("button", { name: "Edit config" }).click();
  const dialog = page.getByRole("dialog", { name: "Edit controller config" });
  const save = dialog.getByRole("button", { name: "Save config" });
  await edit(page, "submitted: true");
  await save.click();
  await expect.poll(() => writes.length).toBe(1);
  await edit(page, "newer: true");
  await page.keyboard.press("Control+s");
  pending.release();
  await expect(save).toBeEnabled();
  await expect(dialog).toBeVisible();
  await expect(editor(page)).toContainText("newer: true");
  expect(writes).toEqual([
    { yaml: "submitted: true", baseRevision: "config-0" },
  ]);
  await save.click();
  await expect(dialog.getByText(/input is invalid/)).toBeVisible();
  await expect(dialog.getByText("private controller detail")).toHaveCount(0);
  await save.click();
  await expect(
    dialog.getByText(/operation could not be confirmed/),
  ).toBeVisible();
  await save.click();
  await expect(dialog.getByText(/base revision is out of date/)).toBeVisible();
  await expect(save).toBeDisabled();
  await dialog.getByRole("button", { name: "Load latest revision" }).click();
  await expect(
    dialog.getByText("external: true", { exact: true }),
  ).toBeVisible();
  await expect(editor(page)).toContainText("newer: true");
  await dialog.getByRole("button", { name: "Use latest as base" }).click();
  await save.click();
  await expect(dialog).toHaveCount(0);
  expect(writes.slice(1)).toEqual([
    ...Array.from({ length: 3 }, () => ({
      yaml: "newer: true",
      baseRevision: "config-1",
    })),
    { yaml: "newer: true", baseRevision: "external" },
  ]);
});

test("Settings shows pending sync and the latest status and revision without backend error text", async ({
  page,
}) => {
  let current = head("base-revision");
  await mockController(page, {
    GetRepoHead: (route) => route.fulfill({ json: current }),
    SyncRepo: (route) => {
      current = head("newer-revision", "push_failed", "newer sync problem");
      return route.fulfill({ json: head("sync-response", "pending_sync") });
    },
  });
  await page.goto("/settings");
  await page.getByRole("button", { name: "Sync Repo", exact: true }).click();
  await expect(
    page.getByText("Repository sync is still pending."),
  ).toBeVisible();
  await expect(page.getByText("Repo synced successfully")).toHaveCount(0);
  await expect(page.getByText("newer-revision", { exact: true })).toBeVisible();
  await expect(page.getByText("Push failed", { exact: true })).toBeVisible();
  await expect(
    page.getByText("Last sync error", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("newer sync problem")).toHaveCount(0);
});

function logFrame(flags: number, value: object) {
  const json = Buffer.from(JSON.stringify(value));
  const prefix = Buffer.alloc(5);
  prefix[0] = flags;
  prefix.writeUInt32BE(json.length, 1);
  return Buffer.concat([prefix, json]);
}

test("Task detail recovers from initial and transient 503s, and retains streamed logs", async ({
  page,
}) => {
  let reads = 0;
  let streams = 0;
  const recovery = gate();
  await page.clock.install();
  await mockController(page, {
    GetOperation: async (route) => {
      reads++;
      if (reads === 1 || reads === 3) return unavailable(route);
      if (reads >= 4) await recovery.wait;
      const { id: taskId } = route.request().postDataJSON();
      return route.fulfill({
        json: {
          operationId: taskId,
          type: "TASK_TYPE_DEPLOY",
          status: reads < 4 ? "TASK_STATUS_RUNNING" : "TASK_STATUS_SUCCEEDED",
        },
      });
    },
    TailOperationLogs: (route) => {
      streams++;
      return route.fulfill({
        contentType: "application/connect+json",
        body: Buffer.concat([
          logFrame(0, { content: "one saved log line\n" }),
          logFrame(2, {}),
        ]),
      });
    },
  });
  await page.goto("/tasks/recovering-task");
  await expect(
    page.getByText(/Task status is temporarily unavailable/),
  ).toBeVisible();
  await expect(page.getByText("Running", { exact: true })).toBeVisible();
  await expect(page.getByRole("log")).toContainText("one saved log line");
  await expect(
    page.getByText(/Task status is temporarily unavailable/),
  ).toBeVisible();
  await expect(page.getByText("Running", { exact: true })).toBeVisible();
  await expect(page.getByRole("log")).toContainText("one saved log line");
  recovery.release();
  await expect(page.getByText("Succeeded", { exact: true })).toBeVisible();
  expect(streams).toBe(1);
  const settledReads = reads;
  await page.clock.fastForward(10_000);
  expect(reads).toBe(settledReads);
});

test("Task detail clears the previous task and stops polling a missing task", async ({
  page,
}) => {
  let missingReads = 0;
  await page.clock.install();
  await mockController(page, {
    GetOperation: (route) => {
      const { id: taskId } = route.request().postDataJSON();
      if (taskId === "missing-task") {
        missingReads++;
        return fail(route, 404, "not_found");
      }
      return route.fulfill({
        json: {
          type: "TASK_TYPE_DEPLOY",
          serviceName: "demo",
          operationId: "missing-task",
          status: "TASK_STATUS_FAILED",
        },
      });
    },
    TailOperationLogs: (route) =>
      route.fulfill({
        contentType: "application/connect+json",
        body: Buffer.concat([
          logFrame(0, { content: "old task log\n" }),
          logFrame(2, {}),
        ]),
      }),
  });
  await page.goto("/tasks/old-task");
  await expect(page.getByText("Completed", { exact: true })).toBeVisible();
  await expect(page.getByRole("log")).toContainText("old task log");
  await page.getByRole("link", { name: "Operation" }).click();
  await expect(page).toHaveURL("/tasks/missing-task");
  await expect(
    page.getByText("Task not found.", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("log")).not.toContainText("old task log");
  await page.clock.fastForward(10_000);
  expect(missingReads).toBe(1);
});

test("Dashboard isolates its panels, and backup detail remains visible without node choices", async ({
  page,
}) => {
  await mockController(page, {
    GetSystemStatus: unavailable,
    ListOperations: unavailable,
    ListBackups: (route) =>
      route.fulfill({ json: { totalCount: 17, backups: [] } }),
    GetBackup: (route) =>
      route.fulfill({
        json: {
          backupId: "demo-backup",
          serviceName: "demo",
          dataName: "database",
          status: "succeeded",
          artifactRef: "snapshot-1",
          actions: { restore: { enabled: true } },
        },
      }),
    ListNodes: unavailable,
  });
  await page.goto("/");
  await expect(
    page.getByRole("link", { name: "Services Unknown" }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "Nodes Unknown" })).toBeVisible();
  await expect(page.getByText("17", { exact: true })).toBeVisible();
  await expect(page.getByText("Load failed", { exact: true })).toBeVisible();
  await page.goto("/backups/demo-backup");
  await expect(page.getByText("snapshot-1", { exact: true })).toBeVisible();
  await expect(
    page
      .getByRole("status")
      .filter({ hasText: /Restore targets could not be loaded/ }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Restore", exact: true }),
  ).toBeDisabled();
});

test("Restore lists only controller-approved targets, including new instances", async ({
  page,
}) => {
  await mockController(page, {
    GetBackup: (route) =>
      route.fulfill({
        json: {
          backupId: "snapshot",
          serviceName: "demo",
          nodeId: "main",
          status: "succeeded",
          artifactRef: "abc123",
          actions: { restore: { enabled: true } },
          sourceStrategy: "files.copy",
          sourceRevision: "applied",
          sourceFingerprint: "source-fingerprint",
          restoreTargets: [{ nodeId: "edge", modes: ["backup_config"] }],
        },
      }),
  });
  await page.goto("/backups/snapshot");
  await expect(
    page.getByRole("button", { name: "Restore", exact: true }),
  ).toBeDisabled();
  await page.locator("#restore-target-node").click();
  await expect(page.getByRole("option")).toHaveCount(1);
  await page.getByRole("option", { name: /edge/ }).click();
  await expect(
    page.getByText(/New target · no applied configuration/),
  ).toBeVisible();
  await expect(page.getByText(/Unselected data is not restored/)).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Restore", exact: true }),
  ).toBeEnabled();
});

test("Restore requires a mismatch choice and clears items when the mode changes", async ({
  page,
}) => {
  await mockController(page, {
    GetBackup: (route) =>
      route.fulfill({
        json: {
          backupId: "batch:app",
          serviceName: "demo",
          nodeId: "main",
          dataName: "app",
          status: "succeeded",
          artifactRef: "snapshot",
          sourceStrategy: "files.copy",
          sourceRevision: "v1",
          sourceFingerprint: "old",
          actions: { restore: { enabled: true } },
          restoreTargets: [
            {
              nodeId: "main",
              appliedRevision: "v2",
              appliedFingerprint: "new",
              modeRequired: true,
              modes: ["data_only", "backup_config"],
              additionalItems: [
                {
                  backupId: "batch:media",
                  dataName: "media",
                  modes: ["backup_config"],
                },
              ],
            },
          ],
        },
      }),
  });
  await page.goto("/backups/batch:app");
  const restore = page.getByRole("button", { name: "Restore", exact: true });
  await expect(restore).toBeDisabled();
  await page.locator("#restore-mode").click();
  await page.getByRole("option", { name: /Apply backup/ }).click();
  await expect(restore).toBeEnabled();
  await page.locator("#restore-items").click();
  await page.getByRole("option", { name: "media" }).click();
  await page.keyboard.press("Escape");
  await expect(page.locator("#restore-items")).toHaveText("media");
  await page.locator("#restore-mode").click();
  await page.getByRole("option", { name: /Data only/ }).click();
  await expect(page.locator("#restore-items")).toHaveCount(0);
  await restore.click();
  await expect(page.getByRole("dialog")).not.toContainText("media");
});

test("Dashboard shows omitted system counters as zero after a successful status read", async ({
  page,
}) => {
  await mockController(page, {
    GetSystemStatus: (route) =>
      route.fulfill({ json: { version: "test", configuredNodeCount: "2" } }),
    ListOperations: unavailable,
  });
  await page.goto("/");
  await expect(
    page.getByRole("link", { name: "Services 0/0 running" }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Nodes 0/2 online" }),
  ).toBeVisible();
  await expect(page.getByText("Load failed", { exact: true })).toBeVisible();
});

test("Login identifies only 401 as invalid credentials and retains the key for retry", async ({
  page,
}) => {
  let status = 401;
  await mockController(page, {
    session: (route) => {
      if (route.request().method() === "GET")
        return route.fulfill({ status: 401 });
      if (status === 0) return route.abort("failed");
      return route.fulfill({ status });
    },
  });
  await page.goto("/login");
  await submitLoginForm(page, "mock-key");
  const alert = page.getByRole("alert");
  await expect(alert).toContainText("Check your Web API key");
  for (const [reply, message] of [
    [403, "Sign-in is not permitted"],
    [503, "Sign-in is temporarily unavailable"],
    [0, "Sign-in is temporarily unavailable"],
  ] as const) {
    status = reply;
    const attempt = page.waitForRequest("**/api/controller/session");
    await page.getByRole("button", { name: "Sign in" }).click();
    expect((await attempt).postDataJSON().key).toBe("mock-key");
    await expect(alert).toContainText(message);
    await expect(alert).not.toContainText("Check your Web API key");
  }
});

test("Container action distinguishes failed and cancelled terminal tasks", async ({
  page,
}) => {
  let calls = 0;
  await mockController(page, {
    InspectNodeContainer: (route) =>
      route.fulfill({
        json: {
          rawJson: JSON.stringify({
            Id: "container",
            Name: "/example",
            State: { Status: "running" },
          }),
        },
      }),
    RunContainerAction: (route) =>
      route.fulfill({
        json: { operationId: `task-${++calls}`, status: "TASK_STATUS_PENDING" },
      }),
    GetOperation: (route) => {
      const { id: taskId } = route.request().postDataJSON();
      return route.fulfill({
        json: {
          operationId: taskId,
          status:
            taskId === "task-1"
              ? "TASK_STATUS_FAILED"
              : "TASK_STATUS_CANCELLED",
          errorSummary: "The container is not running.",
        },
      });
    },
  });
  await page.goto("/nodes/main/docker/containers/container");
  await page.getByRole("button", { name: "Restart", exact: true }).click();
  await expect(page.getByText("Restart queued: task-1")).toBeVisible();
  await expect(page.getByText("Container action failed.")).toBeVisible();
  await expect(page.getByText("The container is not running.")).toHaveCount(0);
  await expect(page.getByRole("link", { name: "View task" })).toHaveAttribute(
    "href",
    "/tasks/task-1",
  );
  await page.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(page.getByText("Container action was cancelled.")).toBeVisible();
  await expect(page.getByRole("link", { name: "View task" })).toHaveAttribute(
    "href",
    "/tasks/task-2",
  );
});

test("Config-only workspaces hide unsupported operations and keep the viewer separate", async ({
  page,
}) => {
  await mockController(page, {
    GetServiceWorkspace: (route) =>
      route.fulfill({
        json: {
          workspace: {
            ...workspace,
            nodes: ["main", "edge"],
            actions: { restart: {}, imageCheck: {} },
          },
        },
      }),
  });
  await page.goto("/services/demo");
  await page.getByRole("button", { name: "Operations" }).click();
  await expect(
    page.getByRole("menuitem", { name: "Restart (Down + Up)" }),
  ).toHaveCount(0);
  await page.getByRole("menuitem", { name: "Deploy (Up)" }).click();
  await expect(page.getByText("main, edge", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Deploy (Up)", exact: true }),
  ).toBeEnabled();
  await page.keyboard.press("Escape");
  await chooseOperation(page, "Update (Pull + Up)");
  await expect(page.getByRole("button", { name: "Check now" })).toHaveCount(0);
  await page.keyboard.press("Escape");
  await chooseOperation(page, "More actions");
  await expect(
    page.getByRole("button", { name: "Rename folder" }),
  ).toBeVisible();
});

test("The instance viewer does not change service action scope or update eligibility", async ({
  page,
}) => {
  const nodes = ["main", "edge"];
  const instances = nodes.map((nodeId) => ({
    nodeId,
    isDeclared: true,
    actions: workspace.actions,
    version: {
      status: nodeId === "main" ? "up_to_date" : "pending_deploy",
      appliedRevision: "installed",
    },
  }));
  await mockController(page, {
    GetServiceWorkspace: (route) =>
      route.fulfill({
        json: {
          workspace: {
            ...workspace,
            nodes,
            actions: { ...workspace.actions, update: {} },
          },
        },
      }),
    ListServiceInstances: (route) => route.fulfill({ json: { instances } }),
    GetServiceInstance: (route) =>
      route.fulfill({
        json: {
          instance: instances.find(
            ({ nodeId }) => nodeId === route.request().postDataJSON().nodeId,
          ),
        },
      }),
    RunServiceAction: (route) => {
      expect(route.request().postDataJSON().nodeIds ?? []).toEqual([]);
      return route.fulfill({
        json: {
          attempts: nodes.map((taskId) => ({
            operationId: "restart-both",
            attemptId: taskId,
            status: "TASK_STATUS_PENDING",
          })),
        },
      });
    },
  });
  await page.goto("/services/demo");
  await page
    .getByRole("button", { name: "Pending deploy", exact: true })
    .click();
  const versions = page.getByRole("dialog", { name: "Version information" });
  await expect(versions).toContainText("base-revision");
  await versions.getByRole("button", { name: /edge/ }).click();
  await expect(page.getByRole("dialog", { name: "edge" })).toContainText(
    "Applied revision",
  );
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Instances", exact: true }).click();
  await expect(page.getByText("Applied revision", { exact: true })).toHaveCount(
    0,
  );
  await page.getByRole("button", { name: /main/ }).click();
  await expect(
    page.getByRole("dialog").getByText("Up to date", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("installed", { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await chooseOperation(page, "Update (Pull + Up)");
  await expect(
    page.getByRole("button", { name: "Update (Pull + Up)", exact: true }),
  ).toBeDisabled();
  await page.keyboard.press("Escape");
  await chooseOperation(page, "Restart (Down + Up)");
  await expect(page.getByText("main, edge", { exact: true })).toBeVisible();
  await page
    .getByRole("button", { name: "Restart (Down + Up)", exact: true })
    .click();
  await expect(page.locator('a[href="/tasks/restart-both"]')).toHaveCount(1);
});

test("The version badge ignores historical instances without hiding them", async ({
  page,
}) => {
  await mockController(page, {
    GetServiceWorkspace: (route) =>
      route.fulfill({ json: { workspace: { ...workspace, nodes: ["main"] } } }),
    ListServiceInstances: (route) =>
      route.fulfill({
        json: {
          instances: [
            {
              nodeId: "main",
              isDeclared: true,
              version: { status: "up_to_date" },
            },
            {
              nodeId: "old",
              isDeclared: false,
              version: { status: "pending_deploy" },
            },
          ],
        },
      }),
  });
  await page.goto("/services/demo");
  const badge = page.getByTitle("Version information");
  await expect(badge).toHaveText("Up to date");
  await badge.click();
  await expect(
    page.getByRole("dialog").getByRole("button", { name: /old/ }),
  ).toContainText("Pending deploy");
});

test("A stale deploy never falls back to the latest revision", async ({
  page,
}) => {
  const deployments: string[] = [];
  await mockController(page, {
    RunServiceAction: (route) => {
      deployments.push(route.request().postDataJSON().baseRevision);
      return fail(
        route,
        412,
        "failed_precondition",
        'base_revision "base-revision" does not match current HEAD "external"',
      );
    },
  });
  await page.goto("/services/demo");
  await chooseOperation(page, "Deploy (Up)");
  const deploy = page.getByRole("button", { name: "Deploy (Up)", exact: true });
  await deploy.click();
  await expect(
    page.getByRole("button", { name: "Load latest revision" }),
  ).toBeVisible();
  await chooseOperation(page, "Deploy (Up)");
  await expect(deploy).toBeDisabled();
  expect(deployments).toEqual(["base-revision"]);
});

for (const change of ["nodes", "serviceName"] as const) {
  test(`Saving meta requires confirmation before deploying changed ${change}`, async ({
    page,
  }) => {
    const target = { ...workspace, nodes: ["main"] };
    const deployments: unknown[] = [];
    let writes = 0;
    await mockController(page, {
      ListRepoFiles: (route) =>
        route.fulfill({ json: filePaths(["composia-meta.yaml"]) }),
      GetServiceWorkspace: (route) =>
        route.fulfill({ json: { workspace: target } }),
      UpdateRepoFile: (route) => {
        writes++;
        if (change === "nodes") target.nodes = ["prod"];
        else target.serviceName = "renamed";
        return route.fulfill({ json: { commitId: "saved-meta" } });
      },
      RunServiceAction: (route) => {
        deployments.push(route.request().postDataJSON());
        return route.fulfill({
          json: {
            attempts: [{ attemptId: "deploy", status: "TASK_STATUS_PENDING" }],
          },
        });
      },
    });
    await page.goto("/services/demo");
    await edit(
      page,
      change === "nodes"
        ? "name: demo\nnodes: [prod]"
        : "name: renamed\nnodes: [main]",
    );
    await chooseOperation(page, "Deploy (Up)");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("main");
    await dialog.getByRole("button", { name: "Save all and deploy" }).click();
    await expect(dialog).toContainText("The service or target nodes changed");
    await expect(dialog).toContainText(change === "nodes" ? "prod" : "renamed");
    expect(deployments).toEqual([]);
    await dialog.getByRole("button", { name: "Deploy (Up)" }).click();
    await expect.poll(() => deployments.length).toBe(1);
    expect(deployments[0]).toMatchObject({
      serviceName: target.serviceName,
      nodeIds: target.nodes,
      baseRevision: "saved-meta",
    });
    expect(writes).toBe(1);
  });
}

test("Deploy keeps drafts, cancels, or saves the entire workspace in one commit", async ({
  page,
}) => {
  const writes: unknown[] = [];
  const deployments: string[] = [];
  await mockController(page, {
    UpdateRepoFile: (route) => {
      writes.push(route.request().postDataJSON());
      return writes.length === 1
        ? unavailable(route)
        : route.fulfill({ json: { commitId: "saved-all" } });
    },
    RunServiceAction: (route) => {
      deployments.push(route.request().postDataJSON().baseRevision);
      return route.fulfill({
        json: {
          attempts: [
            {
              attemptId: `deploy-${deployments.length}`,
              status: "TASK_STATUS_PENDING",
            },
          ],
        },
      });
    },
  });
  await page.goto("/services/demo?file=docker-compose.yaml");
  await edit(page, "# compose");
  await page.getByRole("button", { name: "unopened.txt", exact: true }).click();
  await expect(editor(page)).toHaveText("# original");
  await edit(page, "draft");
  const dialog = page.getByRole("dialog");
  await chooseOperation(page, "Deploy (Up)");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  expect(deployments).toEqual([]);
  await chooseOperation(page, "Deploy (Up)");
  await dialog.getByRole("button", { name: "Deploy saved version" }).click();
  await expect.poll(() => deployments).toEqual(["base-revision"]);
  await expect(saveButton(page)).toBeEnabled();
  expect(writes).toHaveLength(0);
  await chooseOperation(page, "Deploy (Up)");
  await dialog.getByRole("button", { name: "Save all and deploy" }).click();
  await expect.poll(() => writes.length).toBe(1);
  await expect(saveButton(page)).toBeEnabled();
  expect(deployments).toEqual(["base-revision"]);
  await chooseOperation(page, "Deploy (Up)");
  await dialog.getByRole("button", { name: "Save all and deploy" }).click();
  await expect.poll(() => deployments).toEqual(["base-revision", "saved-all"]);
  expect(writes[1]).toMatchObject({
    baseRevision: "base-revision",
    files: [
      { path: "demo/docker-compose.yaml", content: "# compose" },
      { path: "demo/unopened.txt", content: "draft" },
    ],
  });
  await expect(saveButton(page)).toBeDisabled();
});

test("Manual image update rejects malformed input without enqueuing and accepts valid and blank input", async ({
  page,
}) => {
  const updates: object[][] = [];
  await mockController(page, {
    RunServiceAction: (route) => {
      updates.push(route.request().postDataJSON().imageUpdates ?? []);
      return route.fulfill({
        json: {
          attempts: [
            {
              attemptId: `task-${updates.length}`,
              status: "TASK_STATUS_PENDING",
            },
          ],
        },
      });
    },
  });
  await page.goto("/services/demo");
  await chooseOperation(page, "Update (Pull + Up)");
  const tag = page.getByRole("textbox", { name: "name=tag" });
  const update = page.getByRole("button", {
    name: "Update (Pull + Up)",
    exact: true,
  });
  await tag.fill("api");
  await update.click();
  await expect(
    page.getByText(/Enter one image name and a valid Docker tag/),
  ).toBeVisible();
  expect(updates).toHaveLength(0);
  await tag.fill("api=2.0-rc1");
  await update.click();
  await expect.poll(() => updates.length).toBe(1);
  await chooseOperation(page, "Update (Pull + Up)");
  await tag.fill(" ");
  await update.click();
  await expect
    .poll(() => updates)
    .toEqual([[{ imageName: "api", targetTag: "2.0-rc1" }], []]);
});

async function navigateInApp(page: Page, path: string) {
  await page.evaluate((href) => {
    const link = document.createElement("a");
    link.href = href;
    document.body.append(link);
    link.click();
    link.remove();
  }, path);
  await expect(page).toHaveURL(path);
}

const proxyFailure = (route: Route) =>
  route.fulfill({
    status: 503,
    contentType: "text/html",
    body: "<html><body>private proxy body</body></html>",
  });

test("A late service poll cannot change B's workbench or save target", async ({
  page,
}) => {
  const started = gate();
  const pending = gate();
  let hold = false;
  const writes: unknown[] = [];
  await page.clock.install();
  await mockController(page, {
    GetServiceWorkspace: async (route) => {
      const { folder } = route.request().postDataJSON();
      if (hold && folder === "alpha") {
        started.release();
        await pending.wait;
      }
      return route.fulfill({
        json: { workspace: { ...workspace, folder, serviceName: folder } },
      });
    },
    ListRepoFiles: (route) =>
      route.fulfill({
        json: {
          entries: [
            {
              name: "demo.txt",
              path: `${route.request().postDataJSON().path}/demo.txt`,
            },
          ],
        },
      }),
    GetRepoFile: (route) =>
      route.fulfill({ json: { content: route.request().postDataJSON().path } }),
    UpdateRepoFile: (route) => {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ json: { commitId: "saved-beta" } });
    },
  });
  try {
    await page.goto("/services/alpha");
    await expect(editor(page)).toHaveText("alpha/demo.txt");
    hold = true;
    await page.clock.fastForward(30_500);
    await started.wait;
    await navigateInApp(page, "/services/beta");
    await expect(editor(page)).toHaveText("beta/demo.txt");
    const oldPoll = page.waitForResponse(
      (response) =>
        response.url().endsWith("/ListRepoFiles") &&
        response.request().postDataJSON().path === "alpha",
    );
    pending.release();
    await oldPoll;
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("beta");
    await edit(page, "draft for beta");
    await saveButton(page).click();
    await expect
      .poll(() => writes)
      .toEqual([
        expect.objectContaining({
          path: "beta/demo.txt",
          content: "draft for beta",
        }),
      ]);
    await expect(saveButton(page)).toBeDisabled();
    await edit(page, "draft survives same-route refresh");
    await navigateInApp(page, "/services/beta?file=demo.txt");
    await expect(editor(page)).toHaveText("draft survives same-route refresh");
  } finally {
    pending.release();
  }
});

test("Service detail preserves loaded panels and retries a failed initial file", async ({
  page,
}) => {
  let fileUnavailable = true;
  let backupsUnavailable = true;
  await page.clock.install();
  await mockController(page, {
    ListBackups: (route) =>
      backupsUnavailable
        ? proxyFailure(route)
        : route.fulfill({
            json: {
              backups: [
                {
                  backupId: "backup-one",
                  serviceName: "demo",
                  dataName: "data",
                  status: "succeeded",
                },
              ],
              totalCount: 1,
            },
          }),
    GetRepoFile: (route) =>
      fileUnavailable
        ? proxyFailure(route)
        : route.fulfill({ json: { content: "restored file" } }),
  });
  await page.goto("/services/demo");
  await page.getByRole("button", { name: "Tasks & backups" }).click();
  const backups = page
    .locator("section")
    .filter({
      has: page.getByRole("heading", { name: "Recent backups", exact: true }),
    })
    .last();
  await expect(backups).toContainText("Load failed");
  await expect(backups).not.toContainText("No backups loaded");
  await expect(page.getByText(/Add.*composia-meta/i)).toHaveCount(0);
  await expect(
    page.getByText("Failed to open file.", { exact: false }),
  ).toBeVisible();
  await expect(page.getByText("private proxy body")).toHaveCount(0);
  fileUnavailable = false;
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(editor(page)).toHaveText("restored file");
  await edit(page, "my draft");
  backupsUnavailable = false;
  await page.clock.fastForward(30_500);
  await expect(backups.locator('a[href="/backups/backup-one"]')).toBeVisible();
  backupsUnavailable = true;
  await page.clock.fastForward(30_500);
  await expect(backups).toContainText("Load failed");
  await expect(backups.locator('a[href="/backups/backup-one"]')).toBeVisible();
  await expect(editor(page)).toHaveText("my draft");
});

test("A clean encrypted tab does not block reconciliation of another file", async ({
  page,
}) => {
  let revision = "base-revision";
  const writes: unknown[] = [];
  await mockController(page, {
    GetRepoHead: (route) => route.fulfill({ json: head(revision) }),
    ListRepoFiles: (route) =>
      route.fulfill({ json: filePaths(["docker-compose.yaml", "secret.enc"]) }),
    UpdateRepoFile: (route) => {
      writes.push(route.request().postDataJSON());
      if (writes.length > 1)
        return route.fulfill({ json: { commitId: "saved" } });
      revision = "new-revision";
      return fail(
        route,
        400,
        "failed_precondition",
        'base_revision "base-revision" does not match current HEAD "new-revision"',
      );
    },
  });
  await page.goto("/services/demo");
  await expect(editor(page)).toBeVisible();
  await page.getByRole("button", { name: /^secret\.enc/ }).click();
  await expect(page.getByText("Encrypted file is unavailable")).toBeVisible();
  await page
    .getByRole("group", { name: "Editor", exact: true })
    .getByRole("button", { name: "docker-compose.yaml", exact: true })
    .click();
  await edit(page, "# my draft");
  await saveButton(page).click();
  await page.getByRole("button", { name: "Load latest revision" }).click();
  await expect(saveButton(page)).toBeEnabled();
  await expect(editor(page)).toHaveText("# my draft");
  await saveButton(page).click();
  await expect
    .poll(() => writes[1])
    .toMatchObject({ baseRevision: "new-revision", content: "# my draft" });
});

test("Reconciliation keeps an unreadable encrypted draft dirty", async ({
  page,
}) => {
  let revision = "base-revision";
  let secretsEnabled = true;
  let writes = 0;
  await mockController(page, {
    GetRepoHead: (route) => route.fulfill({ json: head(revision) }),
    ListRepoFiles: (route) =>
      route.fulfill({ json: filePaths(["secret.enc"]) }),
    GetCapabilities: (route) =>
      route.fulfill({
        json: { global: { secrets: { enabled: secretsEnabled } } },
      }),
    UpdateRepoFile: (route) => {
      writes++;
      revision = "new-revision";
      secretsEnabled = false;
      return fail(
        route,
        400,
        "failed_precondition",
        'base_revision "base-revision" does not match current HEAD "new-revision"',
      );
    },
  });
  await page.goto("/services/demo");
  await expect(editor(page)).toBeVisible();
  await edit(page, "unsaved encrypted data");
  await saveButton(page).click();
  await page.getByRole("button", { name: "Load latest revision" }).click();
  await expect(
    page.getByText(/The operation could not be confirmed/),
  ).toBeVisible();
  await expect(editor(page)).toHaveText("unsaved encrypted data");
  await expect(saveButton(page)).toBeDisabled();
  expect(writes).toBe(1);
});

test("Session failure keeps the protected URL and retries before mounting content", async ({
  page,
}) => {
  let attempts = 0;
  let tasksRequested = 0;
  await mockController(page, {
    session: (route) => {
      attempts++;
      if (attempts === 1) return proxyFailure(route);
      if (attempts === 2) return route.abort("failed");
      return route.fulfill({ json: { name: "review-test" } });
    },
    ListNodes: (route) => route.fulfill({ json: {} }),
    ListServices: (route) => route.fulfill({ json: {} }),
    ListOperations: (route) => {
      tasksRequested++;
      return route.fulfill({ json: {} });
    },
  });
  const url = "/tasks?nodeId=main";
  const error = page.getByText("Cannot reach the controller.", {
    exact: false,
  });
  await page.goto(url);
  for (let attempt = 1; attempt <= 2; attempt++) {
    await expect(error).toBeVisible();
    await expect(page).toHaveURL(url);
    await expect(page.locator("#main-content")).toHaveCount(0);
    expect(tasksRequested).toBe(0);
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    await expect.poll(() => attempts).toBe(attempt + 1);
  }
  await expect(
    page.getByRole("heading", { name: "Task history", exact: true }),
  ).toBeVisible();
  await expect(page).toHaveURL(url);
  expect(tasksRequested).toBe(2);
});

test("Task and backup results survive failed filter lookups and keep URL filters", async ({
  page,
}) => {
  let primaryFailed = false;
  let optionsPending = gate();
  await mockController(page, {
    ListServices: async (route) => {
      await optionsPending.wait;
      return proxyFailure(route);
    },
    ListNodes: (route) =>
      fail(route, 503, "unavailable", "private option detail"),
    ListOperations: (route) => {
      expect(route.request().postDataJSON()).toMatchObject({
        nodeId: ["main"],
        serviceName: ["demo"],
      });
      if (route.request().postDataJSON().actionableOnly)
        return route.fulfill({ json: {} });
      return primaryFailed
        ? proxyFailure(route)
        : route.fulfill({
            json: {
              totalCount: 1,
              operations: [
                {
                  operationId: "shown-task",
                  serviceName: "demo",
                  type: "TASK_TYPE_DEPLOY",
                  status: "TASK_STATUS_SUCCEEDED",
                },
              ],
            },
          });
    },
    ListBackups: (route) => {
      expect(route.request().postDataJSON()).toMatchObject({
        nodeId: ["main"],
        serviceName: ["demo"],
      });
      return primaryFailed
        ? proxyFailure(route)
        : route.fulfill({
            json: {
              totalCount: 1,
              backups: [
                {
                  backupId: "shown-backup",
                  serviceName: "demo",
                  dataName: "data",
                  status: "succeeded",
                },
              ],
            },
          });
    },
  });
  for (const [group, id] of [
    ["tasks", "shown-task"],
    ["backups", "shown-backup"],
  ]) {
    primaryFailed = false;
    optionsPending = gate();
    const url = `/${group}?nodeId=main&serviceName=demo`;
    await page.goto(url);
    try {
      await expect(page.locator(`a[href="/${group}/${id}"]`)).toBeVisible();
    } finally {
      optionsPending.release();
    }
    await expect(
      page.getByText(/Some filter options could not be loaded/),
    ).toBeVisible();
    await expect(page).toHaveURL(url);
    primaryFailed = true;
    await page.reload();
    await expect(page.getByText("Load failed", { exact: true })).toBeVisible();
    await expect(
      page.locator("[data-slot=badge]").filter({ hasText: /^0$/ }),
    ).toHaveCount(0);
    await expect(
      page.getByText(/private proxy body|private option detail/),
    ).toHaveCount(0);
    await expect(page).toHaveURL(url);
  }
});

test("Only eligible failures retry within the operation and retain per-node attempts", async ({
  page,
}) => {
  let retried = false;
  const streams: string[] = [];
  const first = {
    attemptId: "main-1",
    nodeId: "main",
    status: "TASK_STATUS_SUCCEEDED",
    round: 1,
    latest: true,
  };
  const failed = {
    attemptId: "edge-1",
    nodeId: "edge",
    status: "TASK_STATUS_FAILED",
    round: 1,
    executions: [
      { executionId: "expired-grant", state: "EXECUTION_STATE_EXPIRED" },
    ],
  };
  const retry = {
    attemptId: "edge-2",
    nodeId: "edge",
    status: "TASK_STATUS_SUCCEEDED",
    round: 2,
    latest: true,
  };
  await mockController(page, {
    GetOperation: (route) =>
      route.fulfill({
        json: {
          operationId: "deploy-all",
          serviceName: "demo",
          type: "TASK_TYPE_DEPLOY",
          totalCount: 2,
          round: retried ? 2 : 1,
          status: retried ? "TASK_STATUS_SUCCEEDED" : "TASK_STATUS_FAILED",
          retry: { enabled: !retried },
          succeededCount: retried ? 2 : 1,
          failedCount: retried ? 0 : 1,
          attempts: retried
            ? [first, failed, retry]
            : [first, { ...failed, latest: true }],
        },
      }),
    RetryOperation: (route) => {
      expect(route.request().postDataJSON()).toEqual({
        operationId: "deploy-all",
      });
      retried = true;
      return route.fulfill({
        json: { operationId: "deploy-all", status: "TASK_STATUS_RUNNING" },
      });
    },
    TailOperationLogs: (route) => {
      streams.push(route.request().postDataBuffer()!.toString());
      return route.fulfill({
        contentType: "application/connect+json",
        body: logFrame(2, {}),
      });
    },
  });
  await page.goto("/tasks/deploy-all");
  await expect(page.getByText("Partial failure")).toBeVisible();
  await expect(page.getByText("Completed", { exact: true })).toBeVisible();
  const button = page.getByRole("button", { name: "Retry failed targets" });
  await button.click();
  await expect(page).toHaveURL("/tasks/deploy-all");
  await expect(page.getByRole("link", { name: /edge-2/ })).toBeVisible();
  await expect(page.getByRole("link", { name: /main-1/ })).toHaveCount(1);
  await expect(button).toHaveCount(0);
  await expect
    .poll(() => streams.filter((body) => body.includes("deploy-all")).length)
    .toBe(2);
  await page.getByRole("link", { name: /edge-1/ }).click();
  await expect(page).toHaveURL("/tasks/edge-1");
  await expect(page.getByText("Offer expired")).toBeVisible();
  await expect(button).toHaveCount(0);
  await expect.poll(() => streams.at(-1)).toContain("edge-1");
});

test("Node prune confirms exact commands and announces queue acceptance independently of task refresh", async ({
  page,
}) => {
  const targets: string[] = [];
  const firstSubmission = gate();
  const firstRefresh = gate();
  await mockController(page, {
    GetNode: (route) =>
      route.fulfill({ json: { node: { nodeId: "main", isOnline: true } } }),
    GetNodeDockerStats: (route) => route.fulfill({ json: { stats: {} } }),
    ListOperations: async (route) => {
      if (!targets.length) return route.fulfill({ json: {} });
      await firstRefresh.wait;
      return proxyFailure(route);
    },
    PruneNodeDocker: async (route) => {
      const { nodeId, target } = route.request().postDataJSON();
      expect(nodeId).toBe("main");
      targets.push(target);
      await firstSubmission.wait;
      return route.fulfill({ json: { operationId: `queued-${target}` } });
    },
  });
  await page.goto("/nodes/main");
  try {
    const imagePrune = page.getByRole("button", {
      name: "docker image prune -a",
      exact: true,
    });
    await imagePrune.click();
    const imageDialog = page.getByRole("dialog");
    await expect(imageDialog).toContainText(
      "On main, docker image prune -a -f removes all images unused by containers",
    );
    expect(targets).toEqual([]);
    await imageDialog
      .getByRole("button", { name: "Cancel", exact: true })
      .click();
    await expect(imageDialog).toHaveCount(0);
    expect(targets).toEqual([]);
    const prune = page.getByRole("button", {
      name: "docker system prune",
      exact: true,
    });
    await prune.click();
    await expect(page.getByRole("dialog")).toContainText(
      "docker system prune -f",
    );
    await expect(page.getByRole("dialog")).not.toContainText(/unused volumes/);
    await page.getByRole("button", { name: "Run prune" }).click();
    await expect(prune).toBeDisabled();
    await expect.poll(() => targets).toEqual(["system"]);
    firstSubmission.release();
    await expect(page.getByRole("link", { name: "View task" })).toHaveAttribute(
      "href",
      "/tasks/queued-system",
    );
    await expect(page.getByText("Action queued.")).toBeVisible();
    firstRefresh.release();
    await expect(page.getByText("Load failed", { exact: true })).toBeVisible();
    await expect(page.getByRole("link", { name: "View task" })).toHaveAttribute(
      "href",
      "/tasks/queued-system",
    );

    await page.getByRole("button", { name: /docker system prune —/ }).click();
    await page
      .getByRole("menuitem", { name: "docker system prune -a", exact: true })
      .click();
    await page
      .getByRole("button", { name: "docker system prune -a", exact: true })
      .click();
    await expect(page.getByRole("dialog")).toContainText(
      "docker system prune -a -f",
    );
    await page.getByRole("button", { name: "Run prune" }).click();
    await expect.poll(() => targets).toEqual(["system", "system_all"]);
    await page
      .getByRole("button", { name: /docker system prune -a —/ })
      .click();
    await page
      .getByRole("menuitem", {
        name: "docker system prune -a --volumes",
        exact: true,
      })
      .click();
    await page
      .getByRole("button", {
        name: "docker system prune -a --volumes",
        exact: true,
      })
      .click();
    await expect(page.getByRole("dialog")).toContainText(
      "docker system prune -a --volumes -f",
    );
    await expect(page.getByRole("dialog")).toContainText(
      "permanently delete data",
    );
    await page.getByRole("button", { name: "Run prune" }).click();
    await expect
      .poll(() => targets)
      .toEqual(["system", "system_all", "system_all_volumes"]);
    await imagePrune.click();
    await page.getByRole("button", { name: "Run prune" }).click();
    await expect
      .poll(() => targets)
      .toEqual(["system", "system_all", "system_all_volumes", "images_all"]);
  } finally {
    firstSubmission.release();
    firstRefresh.release();
  }
});

test("Volume list distinguishes unknown measurements from confirmed zero", async ({
  page,
}) => {
  await mockController(page, {
    ListNodeVolumes: (route) => {
      expect(route.request().postDataJSON().includeSizes).toBe(true);
      return route.fulfill({
        json: {
          totalCount: 3,
          volumes: [
            { name: "legacy", sizeBytes: "0", inUse: false },
            { name: "confirmed", sizeKnown: true, usageKnown: true },
            {
              name: "unknown-size",
              sizeBytes: "-1",
              sizeKnown: true,
              usageKnown: true,
            },
          ],
        },
      });
    },
  });
  await page.goto("/nodes/main/docker/volumes?showSizes=true");
  const legacy = page.getByRole("row").filter({ hasText: "legacy" });
  await expect(legacy.getByText("Unavailable", { exact: true })).toHaveCount(2);
  const zero = page.getByRole("row").filter({ hasText: "confirmed" });
  await expect(zero).toContainText("0 B");
  await expect(zero).toContainText("Unused");
  await expect(
    page.getByRole("row").filter({ hasText: "unknown-size" }),
  ).toContainText("Unavailable");
});

const containerUrl = (node: string, container: string) =>
  `/nodes/${node}/docker/containers/${container}?tab=terminal`;

test("Container navigation invalidates delayed and active terminal sessions", async ({
  page,
}) => {
  const started = gate();
  const pending = gate();
  const opened: string[] = [];
  const closed: string[] = [];
  const input: { path: string; text: string }[] = [];
  const requested: string[] = [];
  await mockController(page, {
    InspectNodeContainer: (route) => {
      const { containerId } = route.request().postDataJSON();
      return route.fulfill({
        json: {
          rawJson: JSON.stringify({
            Id: containerId,
            Name: `/${containerId}`,
            State: { Status: "running" },
          }),
        },
      });
    },
    OpenContainerExec: async (route) => {
      const { nodeId, containerId } = route.request().postDataJSON();
      const id = `${nodeId}-${containerId}`;
      requested.push(id);
      if (id === "main-alpha") {
        started.release();
        await pending.wait;
      }
      return route.fulfill({
        json: {
          sessionId: `session-${id}`,
          websocketPath: `/mock-terminal/${id}`,
        },
      });
    },
  });
  await page.routeWebSocket("**/mock-terminal/**", (socket) => {
    const path = new URL(socket.url()).pathname;
    opened.push(path);
    socket.onClose(() => closed.push(path));
    socket.onMessage((message) => {
      if (typeof message !== "string")
        input.push({ path, text: message.toString() });
    });
    socket.send(Buffer.from(`output for ${path}\r\n`));
  });
  const terminal = page.getByRole("group", { name: "Terminal", exact: true });
  const connect = page.getByRole("button", { name: "Connect", exact: true });
  try {
    await page.goto(containerUrl("main", "alpha"));
    await connect.click();
    await started.wait;
    await navigateInApp(page, containerUrl("main", "beta"));
    await connect.click();
    await expect(terminal).toContainText("output for /mock-terminal/main-beta");
    const late = page.waitForResponse(
      (response) =>
        response.url().endsWith("/OpenContainerExec") &&
        response.request().postDataJSON().containerId === "alpha",
    );
    pending.release();
    await late;
    await terminal.getByRole("textbox").focus();
    await page.keyboard.insertText("beta-only");
    await expect
      .poll(() => input)
      .toEqual([{ path: "/mock-terminal/main-beta", text: "beta-only" }]);
    expect(opened).toEqual(["/mock-terminal/main-beta"]);

    await navigateInApp(page, containerUrl("other", "beta"));
    await expect.poll(() => closed).toEqual(["/mock-terminal/main-beta"]);
    await expect(terminal).not.toContainText("main-beta");
    await connect.click();
    await expect(terminal).toContainText(
      "output for /mock-terminal/other-beta",
    );
    await terminal.getByRole("textbox").focus();
    await page.keyboard.insertText("other-only");
    await expect
      .poll(() => input.at(-1))
      .toEqual({ path: "/mock-terminal/other-beta", text: "other-only" });
    expect(requested).toEqual(["main-alpha", "main-beta", "other-beta"]);
  } finally {
    pending.release();
  }
});

test("Container logs restart on route changes and reject old streams", async ({
  page,
}) => {
  const lateStarted = gate();
  const pending = gate();
  const requested: string[] = [];
  await mockController(page, {
    InspectNodeContainer: (route) => {
      const { containerId } = route.request().postDataJSON();
      return route.fulfill({
        json: {
          rawJson: JSON.stringify({ Id: containerId, Name: `/${containerId}` }),
        },
      });
    },
    GetContainerLogs: async (route) => {
      const body = route.request().postDataBuffer()!;
      const size = body.readUInt32BE(1);
      const { containerId } = JSON.parse(body.subarray(5, 5 + size).toString());
      requested.push(containerId);
      if (containerId === "late") {
        lateStarted.release();
        await pending.wait;
      }
      await route.fulfill({
        contentType: "application/connect+json",
        body: Buffer.concat([
          logFrame(0, { content: `logs for ${containerId}\n` }),
          logFrame(2, {}),
        ]),
      });
    },
  });
  const url = (id: string) => `/nodes/main/docker/containers/${id}?tab=logs`;
  const terminal = page.getByRole("group", { name: "Terminal", exact: true });
  try {
    await page.goto(url("first"));
    await expect(terminal).toContainText("logs for first");
    await navigateInApp(page, url("late"));
    await lateStarted.wait;
    await expect(terminal).not.toContainText("logs for first");
    await navigateInApp(page, url("current"));
    await expect(terminal).toContainText("logs for current");
    pending.release();
    await expect(terminal).not.toContainText("logs for late");
    expect(requested).toEqual(["first", "late", "current"]);
  } finally {
    pending.release();
  }
});

test("Log stream and action failures never display transport or backend response text", async ({
  page,
}) => {
  await mockController(page, {
    InspectNodeContainer: (route) =>
      route.fulfill({
        json: {
          rawJson: JSON.stringify({
            Id: "container",
            Name: "/example",
            State: { Status: "running" },
          }),
        },
      }),
    GetContainerLogs: proxyFailure,
    RunContainerAction: (route) =>
      fail(route, 503, "unavailable", "private action detail"),
    GetOperation: (route) =>
      route.fulfill({
        json: {
          operationId: "failed",
          type: "TASK_TYPE_DEPLOY",
          status: "TASK_STATUS_FAILED",
        },
      }),
    TailOperationLogs: (route) =>
      route.fulfill({
        contentType: "application/connect+json",
        body: Buffer.concat([
          logFrame(0, { content: "actual task output\n" }),
          logFrame(2, {
            error: { code: "internal", message: "private stream detail" },
          }),
        ]),
      }),
  });
  await page.goto("/nodes/main/docker/containers/container?tab=logs");
  await expect(
    page.getByText("Failed to load logs", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Restart", exact: true }).click();
  await expect(page.getByText(/Failed to Restart container/)).toBeVisible();
  await expect(
    page.getByText(/private proxy body|private action detail/),
  ).toHaveCount(0);
  await navigateInApp(page, "/tasks/failed");
  await expect(
    page.getByText("Log stream failed", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("log")).toContainText("actual task output");
  await expect(page.getByText("private stream detail")).toHaveCount(0);
});

test("Failed editor import is recoverable in both panes", async ({ page }) => {
  let unavailable = true;
  await page.route("**/_app/immutable/chunks/*.js", async (route) => {
    if (!unavailable) return route.continue();
    const response = await route.fetch();
    const source = await response.text();
    if (
      source.includes("h-full min-h-0 overflow-hidden rounded-xl") &&
      source.includes("codeEditor")
    ) {
      return route.abort("failed");
    }
    return route.fulfill({ response });
  });
  await mockController(page);
  await page.goto("/services/demo");
  const failure = page.getByText("The editor could not be loaded.");
  await expect(failure).toHaveCount(1);
  await fileAction(page, "unopened.txt", "Open in right pane");
  await expect(failure).toHaveCount(2);
  unavailable = false;
  await page
    .getByRole("button", { name: "Refresh", exact: true })
    .last()
    .click();
  await expect(editor(page)).toHaveCount(2);
  await expect(editor(page).first()).toHaveText("# original");
  await expect(editor(page).last()).toHaveText("# original");
});

test.describe("touch and keyboard disabled reasons", () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });

  test("shows specific Cloudflare reasons without queueing the disabled action", async ({
    page,
  }) => {
    let queued = 0;
    await mockController(page, {
      GetServiceWorkspace: (route) => {
        const { folder } = route.request().postDataJSON();
        const reasonCode =
          folder === "demo"
            ? "CAPABILITY_REASON_CODE_MISSING_CLOUDFLARE_TUNNEL_INTEGRATION"
            : "CAPABILITY_REASON_CODE_SERVICE_NOT_CLOUDFLARE_TUNNEL_MANAGED";
        return route.fulfill({
          json: {
            workspace: {
              ...workspace,
              folder,
              actions: { cloudflareTunnelSync: { enabled: false, reasonCode } },
            },
          },
        });
      },
      ListRepoFiles: (route) => route.fulfill({ json: {} }),
      RunServiceAction: (route) => {
        queued++;
        return route.fulfill({ json: {} });
      },
    });
    const button = page.getByRole("button", {
      name: "Sync Cloudflare Tunnel",
      exact: true,
    });
    await page.goto("/services/demo");
    await chooseOperation(page, "More actions");
    await expect(button).toBeDisabled();
    await button.scrollIntoViewIfNeeded();
    const rect = (await button.boundingBox())!;
    await page.touchscreen.tap(
      rect.x + rect.width / 2,
      rect.y + rect.height / 2,
    );
    await expect(page.getByRole("dialog").last()).toContainText(
      "Cloudflare Tunnel integration is not configured.",
    );
    await page.keyboard.press("Escape");
    await navigateInApp(page, "/services/other");
    await chooseOperation(page, "More actions");
    await button.focus();
    await expect(button).toHaveAccessibleDescription(
      "This service is not managed by Cloudflare Tunnel.",
    );
    await page.keyboard.press("Enter");
    await expect(page.getByRole("dialog").last()).toContainText(
      "This service is not managed by Cloudflare Tunnel.",
    );
    expect(queued).toBe(0);
  });
});

for (const selectFolder of [false, true]) {
  test(`A delayed file read cannot replace the selected ${selectFolder ? "folder" : "tab"} or the confirmed delete target`, async ({
    page,
  }) => {
    const started = gate();
    const pending = gate();
    const deletes: string[] = [];
    await mockController(page, {
      ListRepoFiles: (route) =>
        route.fulfill({
          json: {
            entries: [
              ...filePaths(["docker-compose.yaml", "unopened.txt"]).entries,
              { path: "demo/snippets", name: "snippets", isDir: true },
            ],
          },
        }),
      GetRepoFile: async (route) => {
        const { path } = route.request().postDataJSON();
        if (path.endsWith("unopened.txt")) {
          started.release();
          await pending.wait;
        }
        return route.fulfill({ json: { content: path } });
      },
      DeleteRepoPath: (route) => {
        deletes.push(route.request().postDataJSON().path);
        return route.fulfill({ json: { commitId: "deleted-revision" } });
      },
    });
    const tabs = page.getByRole("group", { name: "Editor", exact: true });
    try {
      await page.goto("/services/demo");
      await expect(editor(page)).toHaveText("demo/docker-compose.yaml");
      await page
        .getByRole("button", { name: "unopened.txt", exact: true })
        .click();
      await started.wait;
      if (selectFolder)
        await page
          .getByRole("button", { name: "snippets", exact: true })
          .click();
      else
        await tabs
          .getByRole("button", { name: "docker-compose.yaml", exact: true })
          .click();
      await fileAction(
        page,
        selectFolder ? "snippets" : "docker-compose.yaml",
        "Delete",
      );
      const confirmation = selectFolder
        ? "Delete folder snippets?"
        : "Delete docker-compose.yaml?";
      await expect(
        page.getByRole("heading", { name: confirmation }),
      ).toBeVisible();
      expect(deletes).toEqual([]);
      pending.release();
      await expect(
        tabs.getByRole("button", { name: "unopened.txt", exact: true }),
      ).toHaveAttribute("aria-pressed", "false");
      await expect(editor(page)).toHaveText("demo/docker-compose.yaml");
      await page.getByRole("button", { name: "Delete", exact: true }).click();
      await expect
        .poll(() => deletes)
        .toEqual([selectFolder ? "demo/snippets" : "demo/docker-compose.yaml"]);
    } finally {
      pending.release();
    }
  });
}

for (const conflict of [false, true]) {
  test(`Workspace recovers missing HEAD ${conflict ? "with conflict review after an unstable read" : "without losing a draft on unchanged contents"}`, async ({
    page,
  }) => {
    let revision = "";
    let file = "# original";
    let changeDuringRead = conflict;
    let sessionReads = 0;
    const writes: unknown[] = [];
    await mockController(page, {
      session: (route) =>
        ++sessionReads === 1
          ? route.fulfill({ json: { name: "review-test" } })
          : proxyFailure(route),
      GetRepoHead: (route) =>
        revision ? route.fulfill({ json: head(revision) }) : unavailable(route),
      GetRepoFile: (route) => {
        const response = route.fulfill({ json: { content: file } });
        if (revision && changeDuringRead) {
          changeDuringRead = false;
          revision = "concurrent-revision";
          file = "# external change";
        }
        return response;
      },
      UpdateRepoFile: (route) => {
        writes.push(route.request().postDataJSON());
        return route.fulfill({ json: { commitId: "merged" } });
      },
    });
    await page.goto("/services/demo");
    await edit(page, "# offline draft");
    await expect(saveButton(page)).toBeDisabled();
    const refresh = page.getByRole("button", { name: "Refresh", exact: true });
    await refresh.click();
    await expect(refresh).toBeEnabled();
    await expect(editor(page)).toHaveText("# offline draft");
    revision = "recovered-revision";
    await refresh.click();
    if (conflict) {
      await expect(refresh).toBeEnabled();
      await expect(saveButton(page)).toBeDisabled();
      await expect(editor(page)).toHaveText("# offline draft");
      await refresh.click();
      await expect(
        page.getByText("# external change", { exact: true }),
      ).toBeVisible();
      await expect(editor(page)).toHaveText("# offline draft");
      await expect(saveButton(page)).toBeDisabled();
      expect(writes).toEqual([]);
      await page.getByRole("button", { name: "Use latest as base" }).click();
    }
    await expect(refresh).toHaveCount(0);
    await expect(saveButton(page)).toBeEnabled();
    expect(sessionReads).toBe(1);
    expect(writes).toEqual([]);
    await saveButton(page).click();
    await expect
      .poll(() => writes)
      .toEqual([
        expect.objectContaining({
          baseRevision: conflict ? "concurrent-revision" : "recovered-revision",
          content: "# offline draft",
        }),
      ]);
  });
}

test("Workspace retries a failed summary in place without a session read or replaying a saved write", async ({
  page,
}) => {
  let summaryDown = false;
  let sessionReads = 0;
  let headReads = 0;
  let writes = 0;
  await page.clock.install();
  await mockController(page, {
    session: (route) =>
      ++sessionReads === 1
        ? route.fulfill({ json: { name: "review-test" } })
        : proxyFailure(route),
    GetRepoHead: (route) => {
      headReads++;
      return route.fulfill({ json: head("base-revision") });
    },
    GetServiceWorkspace: (route) =>
      summaryDown
        ? proxyFailure(route)
        : route.fulfill({ json: { workspace } }),
    UpdateRepoFile: (route) => {
      writes++;
      return route.fulfill({ json: { commitId: "one-save" } });
    },
  });
  await page.goto("/services/demo");
  await edit(page, "# saved");
  await saveButton(page).click();
  await expectRevision(page, "one-save");
  await edit(page, "# still unsaved");
  summaryDown = true;
  await page.clock.fastForward(31_000);
  await expect(
    page.getByText("Failed to refresh service summary."),
  ).toBeVisible();
  const refresh = page.getByRole("button", { name: "Refresh", exact: true });
  const previousHeadReads = headReads;
  const failed = page.waitForResponse(
    (response) =>
      response.url().endsWith("/GetServiceWorkspace") &&
      response.status() === 503,
  );
  await refresh.click();
  await failed;
  await expect(editor(page)).toHaveText("# still unsaved");
  summaryDown = false;
  await refresh.click();
  await expect(refresh).toHaveCount(0);
  await expect(editor(page)).toHaveText("# still unsaved");
  await expect(saveButton(page)).toBeEnabled();
  expect([sessionReads, headReads, writes]).toEqual([1, previousHeadReads, 1]);
});

for (const config of [false, true]) {
  test(`Logout waits for ${config ? "config" : "workspace"} discard and retains the draft on cancellation or failure`, async ({
    page,
  }) => {
    let deletes = 0;
    let signedOut = false;
    let failLogout = true;
    await mockController(page, {
      session: (route) => {
        if (route.request().method() === "DELETE") {
          deletes++;
          if (failLogout) return unavailable(route);
          signedOut = true;
          return route.fulfill({ status: 204 });
        }
        return signedOut
          ? route.fulfill({ status: 401 })
          : route.fulfill({ json: { name: "review-test" } });
      },
      GetEditableConfig: (route) =>
        route.fulfill({
          json: { yaml: "original: true", revision: "config-0" },
        }),
    });
    const path = config ? "/settings" : "/services/demo";
    await page.goto(path);
    if (config)
      await page
        .getByRole("button", { name: "Edit config", exact: true })
        .click();
    await edit(page, "draft: true");
    const logout = () =>
      config
        ? // The config dialog makes the header inert during normal pointer interaction.
          page
            .locator("header button")
            .filter({ hasText: /^Log out$/ })
            .evaluate((button: HTMLButtonElement) => button.click())
        : page.getByRole("button", { name: "Log out", exact: true }).click();
    const cancel = page
      .getByRole("dialog", { name: "Unsaved changes" })
      .getByRole("button", { name: "Cancel", exact: true });
    const discard = page.getByRole("button", {
      name: "Discard changes",
      exact: true,
    });
    await logout();
    await expect(discard).toBeVisible();
    expect(deletes).toBe(0);
    await cancel.click();
    expect(deletes).toBe(0);
    await expect(page).toHaveURL(path);
    await expect(editor(page)).toHaveText("draft: true");
    await logout();
    await discard.click();
    await expect.poll(() => deletes).toBe(1);
    await expect(page).toHaveURL(path);
    await expect(editor(page)).toHaveText("draft: true");
    await expect(page.getByText("Could not log out. Try again.")).toBeVisible();
    await edit(page, "draft: usable");
    failLogout = false;
    await logout();
    await discard.click();
    await expect(page).toHaveURL("/login");
    expect(deletes).toBe(2);
  });
}

test("A clean logout sends one DELETE and opens sign-in", async ({ page }) => {
  let deletes = 0;
  await mockController(page, {
    session: (route) => {
      if (route.request().method() === "DELETE") {
        deletes++;
        return route.fulfill({ status: 204 });
      }
      return deletes
        ? route.fulfill({ status: 401 })
        : route.fulfill({ json: { name: "review-test" } });
    },
  });
  await page.goto("/services/demo");
  await expect(editor(page)).toHaveText("# original");
  await page.getByRole("button", { name: "Log out", exact: true }).click();
  await expect(page).toHaveURL("/login");
  expect(deletes).toBe(1);
});

test("Repo-backed image update reports queue and commit separately, retries reads only, and reconciles open files", async ({
  page,
}) => {
  let revision = "base-revision";
  let compose = "# compose original";
  let env = "APP_TAG=1";
  let failRead = false;
  const bases: string[] = [];
  await mockController(page, {
    GetRepoHead: (route) => route.fulfill({ json: head(revision) }),
    ListRepoFiles: (route) =>
      route.fulfill({ json: filePaths(["docker-compose.yaml", ".env"]) }),
    GetRepoFile: (route) =>
      failRead
        ? proxyFailure(route)
        : route.fulfill({
            json: {
              content: route.request().postDataJSON().path.endsWith(".env")
                ? env
                : compose,
            },
          }),
    RunServiceAction: (route) => {
      bases.push(route.request().postDataJSON().baseRevision);
      if (bases.length === 1) {
        revision = "image-commit";
        compose = "# compose from image update";
        env = "APP_TAG=2";
        failRead = true;
        return route.fulfill({
          json: {
            attempts: [
              { attemptId: "update-queued", status: "TASK_STATUS_PENDING" },
            ],
            repoWrite: {
              commitId: revision,
              syncStatus: "push_failed",
              pushError: "private push error",
            },
          },
        });
      }
      if (bases.length === 2) {
        revision = "external-commit";
        return fail(
          route,
          400,
          "failed_precondition",
          'base_revision "image-commit" does not match current HEAD "external-commit"',
        );
      }
      return route.fulfill({
        json: {
          attempts: [
            { attemptId: "second-queued", status: "TASK_STATUS_PENDING" },
          ],
        },
      });
    },
  });
  await page.goto("/services/demo?file=docker-compose.yaml");
  await edit(page, "# my compose draft");
  await page.getByRole("button", { name: ".env", exact: true }).click();
  await expect(editor(page)).toHaveText("APP_TAG=1");
  await chooseOperation(page, "Update (Pull + Up)");
  const tag = page.getByRole("textbox", { name: "name=tag" });
  const update = page.getByRole("button", {
    name: "Update (Pull + Up)",
    exact: true,
  });
  await tag.fill("app=2");
  await update.click();
  await expect(page.getByText(/queued as update-queued/)).toBeVisible();
  await expect(
    page.getByText("Image update committed at image-commit. · Push failed"),
  ).toBeVisible();
  await expect(
    page.getByText(
      /private push error|private proxy body|Failed to run Update/,
    ),
  ).toHaveCount(0);
  await expect(
    page.getByText(
      "Changes were committed, but the open files could not be refreshed.",
    ),
  ).toBeVisible();
  await chooseOperation(page, "Update (Pull + Up)");
  await expect(update).toBeDisabled();
  await page.keyboard.press("Escape");
  await expect(editor(page)).toHaveText("APP_TAG=1");
  failRead = false;
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(editor(page)).toHaveText("APP_TAG=2");
  const composeTab = page
    .getByRole("group", { name: "Editor" })
    .getByRole("button", { name: /^docker-compose.yaml/ });
  await composeTab.click();
  await expect(editor(page)).toHaveText("# my compose draft");
  await expect(
    page.getByText("# compose from image update", { exact: true }),
  ).toBeVisible();
  await expect(saveButton(page)).toBeDisabled();
  expect(bases).toEqual(["base-revision"]);
  await page.getByRole("button", { name: "Use latest as base" }).click();
  await chooseOperation(page, "Update (Pull + Up)");
  await tag.fill("app=3");
  await update.click();
  await expect(page.getByText(/base revision is out of date/)).toBeVisible();
  await expect(update).toBeDisabled();
  await page.getByRole("button", { name: "Load latest revision" }).click();
  await expect(update).toBeEnabled();
  await page.keyboard.press("Escape");
  await expect(editor(page)).toHaveText("# my compose draft");
  await chooseOperation(page, "Update (Pull + Up)");
  expect(bases).toEqual(["base-revision", "image-commit"]);
  await update.click();
  await expect
    .poll(() => bases)
    .toEqual(["base-revision", "image-commit", "external-commit"]);
});

test("Image checks report failure, unknown and no change without offering stale candidates", async ({
  page,
}) => {
  const actions: { imageUpdates: unknown[] }[] = [];
  const check = (
    imageName: string,
    checkStatus: string,
    updateAvailable: boolean,
    candidateTag = "stale-tag",
  ) => ({
    imageName,
    checkStatus,
    updateAvailable,
    candidateTag,
    currentTag: "1.0",
    policyType: "semver",
    errorSummary: "private registry error",
  });
  await mockController(page, {
    GetServiceImageUpdateChecks: (route) =>
      route.fulfill({
        json: {
          checks: [
            check("broken-image", "error", true),
            check("unknown-image", "unknown", true),
            check("current-image", "ok", false),
            check("fresh-image", "ok", true, "2.0"),
          ],
        },
      }),
    RunServiceAction: (route) => {
      actions.push(route.request().postDataJSON());
      return route.fulfill({
        json: {
          attempts: [
            {
              attemptId: `task-${actions.length}`,
              status: "TASK_STATUS_PENDING",
            },
          ],
        },
      });
    },
  });
  await page.goto("/services/demo");
  await chooseOperation(page, "Update (Pull + Up)");
  await expect(
    page.getByText("broken-image semver 1.0 · Check failed"),
  ).toBeVisible();
  await expect(
    page.getByText("unknown-image semver 1.0 · Unknown"),
  ).toBeVisible();
  await expect(
    page.getByText("current-image semver 1.0 · No detected updates available"),
  ).toBeVisible();
  await expect(page.getByText(/stale-tag|private registry error/)).toHaveCount(
    0,
  );
  await page.getByRole("button", { name: "Check now" }).click();
  await expect.poll(() => actions.length).toBe(1);
  await expect(
    page.getByRole("checkbox", { name: /^Apply detected:/ }),
  ).toHaveCount(1);
  await page
    .getByRole("checkbox", { name: "Apply detected: fresh-image" })
    .check();
  await page
    .getByRole("button", { name: "Update (Pull + Up)", exact: true })
    .click();
  await expect
    .poll(() => actions[1]?.imageUpdates)
    .toEqual([{ imageName: "fresh-image", useDetected: true }]);
});

test("Service and node lists distinguish an unavailable read from an empty list", async ({
  page,
}) => {
  let services: "loaded" | "empty" | "failed" = "loaded";
  let nodesDown = true;
  let headDown = true;
  const pendingHead = gate();
  await mockController(page, {
    GetRepoHead: async (route) => {
      await pendingHead.wait;
      return headDown
        ? proxyFailure(route)
        : route.fulfill({ json: head("base-revision") });
    },
    ListServiceWorkspaces: (route) =>
      services === "failed"
        ? proxyFailure(route)
        : route.fulfill({
            json: { workspaces: services === "loaded" ? [workspace] : [] },
          }),
    ListNodes: (route) =>
      nodesDown ? proxyFailure(route) : route.fulfill({ json: {} }),
  });
  const zero = page.locator("[data-slot=badge]").filter({ hasText: /^0$/ });
  await page.goto("/services");
  try {
    await expect(
      page.getByRole("link", { name: "demo", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "Create service" }),
    ).toHaveCount(0);
  } finally {
    pendingHead.release();
  }
  await expect(
    page.getByText(
      "Repository revision unavailable. Service creation is disabled.",
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Create service" }),
  ).toHaveCount(0);
  await expect(zero).toHaveCount(0);
  headDown = false;
  services = "failed";
  await page.reload();
  await expect(page.getByText("Load failed", { exact: true })).toBeVisible();
  await expect(zero).toHaveCount(0);
  services = "empty";
  await page.reload();
  await expect(
    page.getByText("No services loaded", { exact: true }),
  ).toBeVisible();
  await expect(zero).toBeVisible();
  await page.goto("/nodes");
  await expect(page.getByText("Load failed", { exact: true })).toBeVisible();
  await expect(zero).toHaveCount(0);
  nodesDown = false;
  await page.reload();
  await expect(
    page.getByText("No nodes loaded", { exact: true }),
  ).toBeVisible();
  await expect(zero).toBeVisible();
});

test("Container removal warns of anonymous volume data loss without submitting on cancel", async ({
  page,
}) => {
  let removes = 0;
  await mockController(page, {
    ListNodeContainers: (route) =>
      route.fulfill({
        json: {
          totalCount: 1,
          containers: [
            {
              id: "container",
              name: "example",
              state: "running",
              image: "nginx:1",
            },
          ],
        },
      }),
    RemoveContainer: (route) => {
      removes++;
      return route.fulfill({ json: { operationId: "remove-container" } });
    },
  });
  await page.goto("/nodes/main/docker/containers");
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(
    "Also remove anonymous volumes for container example? This may delete data.",
  );
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  expect(removes).toBe(0);
});

test("Task and backup errors link to failed steps, logs or the source task without raw summaries", async ({
  page,
}) => {
  await mockController(page, {
    GetOperation: (route) => {
      const { id: taskId } = route.request().postDataJSON();
      return route.fulfill({
        json: {
          operationId: taskId,
          type: "TASK_TYPE_DEPLOY",
          status: "TASK_STATUS_FAILED",
          errorSummary: "private summary",
          attempts: [
            {
              attemptId: "failed-attempt",
              latest: true,
              steps:
                taskId === "failed-step-task"
                  ? [
                      {
                        stepName: "TASK_STEP_NAME_COMPOSE_UP",
                        status: "TASK_STATUS_FAILED",
                      },
                    ]
                  : [],
            },
          ],
        },
      });
    },
    TailOperationLogs: (route) =>
      route.fulfill({
        contentType: "application/connect+json",
        body: logFrame(2, {}),
      }),
    GetBackup: (route) =>
      route.fulfill({
        json: {
          backupId: "backup-failed",
          attemptId: "failed-step-task",
          status: "failed",
          errorSummary: "private summary",
        },
      }),
    ListNodes: (route) => route.fulfill({ json: {} }),
  });
  await page.goto("/backups/backup-failed");
  await expect(page.getByText("private summary")).toHaveCount(0);
  await page.getByRole("link", { name: "Source task", exact: true }).click();
  await expect(page).toHaveURL("/tasks/failed-step-task");
  await page.getByRole("link", { name: "Task steps", exact: true }).click();
  await expect(page).toHaveURL(/#failed-step$/);
  await expect(page.locator("#failed-step")).toContainText("Failed");
  await expect(page.getByText("private summary")).toHaveCount(0);
  await page.goto("/tasks/no-step-task");
  await page.getByRole("link", { name: "Task logs", exact: true }).click();
  await expect(page).toHaveURL(/#task-logs$/);
});

test("Editor lints .env, Compose and metadata in the active locale", async ({
  page,
}) => {
  await page.addInitScript(() => localStorage.setItem("composia.locale", "fr"));
  const files: Record<string, string> = {
    "demo/.env": "OTHER=one\nOTHER=two",
    "demo/docker-compose.yaml":
      'services:\n  app:\n    image: "example:${API_TAG}"',
    "demo/composia-meta.yaml": "name: [",
  };
  await mockController(page, {
    GetRepoHead: (route) =>
      route.fulfill({ json: head("base-revision", "local_only") }),
    ListRepoFiles: (route) =>
      route.fulfill({
        json: filePaths([".env", "docker-compose.yaml", "composia-meta.yaml"]),
      }),
    GetRepoFile: (route) =>
      route.fulfill({
        json: { content: files[route.request().postDataJSON().path] },
      }),
  });
  await page.goto("/services/demo?file=.env");
  await page.getByTitle("Informations de version").click();
  await expect(page.getByRole("dialog")).toContainText(
    "Statut de synchronisation",
  );
  await expect(
    page.getByText("Local uniquement", { exact: true }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await page.locator(".cm-lint-marker-warning").hover();
  await expect(
    page.getByText("Variable d’environnement `OTHER` en double."),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "docker-compose.yaml", exact: true })
    .click();
  await page.locator(".cm-lint-marker-warning").hover();
  await expect(
    page.getByText(/La variable Compose `API_TAG` n’est définie/),
  ).toBeVisible();
  await page
    .getByRole("button", { name: "composia-meta.yaml", exact: true })
    .click();
  await page.locator(".cm-lint-marker-error").hover();
  await expect(page.getByText("Syntaxe YAML non valide.")).toBeVisible();
});
