import { expect, test } from "@playwright/test";

import { expectHeading, login } from "./helpers";

test.beforeEach(async ({ page }) => {
  await login(page);
});

test("background refresh preserves the open configuration draft", async ({
  page,
}) => {
  await page.goto("/settings");
  await page.getByRole("button", { name: "Edit config" }).click();
  const editor = page.getByRole("dialog").locator(".cm-content");
  await editor.fill("# unsaved configuration draft");
  await page.waitForResponse("**/ListRepoCommits");
  await expect(editor).toHaveText("# unsaved configuration draft");
});

test("top navigation opens the main console pages", async ({ page }) => {
  const nav = page.getByRole("navigation", { name: "Main navigation" });

  await expectHeading(page, "Dashboard");

  const pages = [
    { link: "Services", path: "/services", heading: "Services" },
    { link: "Nodes", path: "/nodes", heading: "Nodes" },
    { link: "Tasks", path: "/tasks", heading: "Task history" },
    { link: "Settings", path: "/settings", heading: "Settings" },
    { link: "Dashboard", path: "/", heading: "Dashboard" },
  ];

  for (const item of pages) {
    await nav.getByRole("link", { name: item.link }).click();
    await expect(page).toHaveURL(item.path);
    await expectHeading(page, item.heading);
  }

  await expect(page.getByRole("link", { name: "Dashboard" })).toBeVisible();
});

test("node details link to the docker containers page", async ({ page }) => {
  await page.goto("/nodes");

  await expectHeading(page, "Nodes");
  await page.getByRole("link", { name: "Main", exact: true }).click();

  await expect(page).toHaveURL("/nodes/main");
  await expectHeading(page, "Main");

  await page.getByRole("link", { name: "Containers" }).click();

  await expect(page).toHaveURL("/nodes/main/docker/containers", {
    timeout: 15_000,
  });
  await expectHeading(page, "Containers");
  await expect(page.getByLabel("Search containers...")).toBeVisible();
});

test("mobile navigation keeps every destination reachable", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  await expect(page.locator("[data-app-ready]")).toHaveCount(1);

  await page.getByRole("button", { name: "Main navigation" }).click();
  const settingsLink = page
    .locator("nav:visible")
    .getByRole("link", { name: "Settings" });

  await expect(settingsLink).toBeVisible();
  await settingsLink.click();

  await expect(page).toHaveURL("/settings");
  await expectHeading(page, "Settings");
  await expect
    .poll(() =>
      page.evaluate(
        () =>
          document.documentElement.scrollWidth <=
          document.documentElement.clientWidth,
      ),
    )
    .toBe(true);
});

test("a long account name does not push navigation off screen", async ({
  page,
}) => {
  const name = "release-automation-europe@example.test".repeat(3);
  await page.route("**/api/controller/session", (route) =>
    route.fulfill({ json: { name } }),
  );
  await page.setViewportSize({ width: 768, height: 900 });
  await page.goto("/tasks");
  await page.getByRole("button", { name: "Main navigation" }).click();
  const menu = page.getByRole("dialog");
  await expect(menu.getByRole("link", { name: "Tasks" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await page.keyboard.press("Escape");
  await expect(menu).toBeHidden();

  await page.setViewportSize({ width: 1024, height: 768 });
  await expect(
    page.getByRole("link", { name: "Composia", exact: true }),
  ).toBeInViewport({ ratio: 1 });
  await expect(page.getByRole("button", { name: "Log out" })).toBeInViewport({
    ratio: 1,
  });
});

test("interactive controls hydrate without nested targets", async ({
  page,
}) => {
  const hydrationWarnings: string[] = [];
  page.on("console", (message) => {
    if (message.text().includes("hydration_mismatch")) {
      hydrationWarnings.push(message.text());
    }
  });

  await page.goto("/nodes/main");
  await expect(
    page.getByRole("button", {
      name: "docker image prune -a — Choose prune command",
    }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", {
      name: "docker system prune -a --volumes — Choose prune command",
    }),
  ).toBeVisible();
  await expect(
    page.locator(
      "button button, a button, button a, [role='button'] button, [role='button'] a",
    ),
  ).toHaveCount(0);

  await page.goto("/nodes/main/docker/containers");
  await expect(
    page.locator(
      "button button, a button, button a, [role='button'] button, [role='button'] a",
    ),
  ).toHaveCount(0);
  expect(hydrationWarnings).toEqual([]);
});

test("service editor has an accessible name", async ({ page }) => {
  await page.goto("/services/host-service");
  await expect(
    page.getByRole("textbox", { name: "Code editor" }),
  ).toBeVisible();
});

test("terminal initializes only after opening the terminal", async ({
  page,
}) => {
  await page.goto("/nodes/main/docker/containers");
  await page
    .locator('a[href^="/nodes/main/docker/containers/"]')
    .first()
    .click();
  await expect(page.getByRole("tab", { name: "Info" })).toBeVisible();
  await expect(page.locator(".wterm")).toHaveCount(0);

  await page.getByRole("tab", { name: "Terminal" }).click();
  await expect(page.locator(".wterm")).toBeVisible();
});

test("locale persists through SPA reloads", async ({ page }) => {
  await page.goto("/settings");
  await expect(page.locator("[data-app-ready]")).toHaveCount(1);
  await page.evaluate(() => localStorage.removeItem("composia.locale"));
  await page.context().addCookies([
    {
      name: "composia.locale",
      value: "zh-Hans",
      url: new URL(page.url()).origin,
    },
  ]);
  await page.reload();
  await expectHeading(page, "设置");
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-Hans");

  await page.getByRole("button", { name: "Français" }).click();
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("lang", "fr");
  await expectHeading(page, "Paramètres");
});
