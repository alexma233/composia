import { expect, test } from "@playwright/test";

import { expectHeading, login } from "./helpers";
import { zhHans } from "../src/lib/i18n/messages/zh-hans";

test("task filters update and reset the URL", async ({ page }) => {
  await login(page, "/tasks");

  await expectHeading(page, "Task history");

  await page.getByRole("button", { name: /Filter/ }).click();
  await page.getByRole("button", { name: "All statuses" }).click();

  const searchInput = page.getByPlaceholder("Search statuses...");
  await searchInput.fill("Running");
  await searchInput.press("ArrowDown");
  await searchInput.press("Enter");

  await page.getByRole("button", { name: "Apply" }).click();

  await expect(page).toHaveURL("/tasks?status=running");

  await page.getByRole("button", { name: /Filter/ }).click();
  await page
    .getByRole("dialog", { name: "Filter" })
    .getByRole("button", { name: "Reset" })
    .click();

  await expect(page).toHaveURL("/tasks");
});

for (const path of ["/tasks", "/backups"]) {
  test(`${path} searches localized statuses and discards unapplied changes`, async ({
    page,
  }) => {
    await login(page, path);
    await page.evaluate(() =>
      localStorage.setItem("composia.locale", "zh-Hans"),
    );
    await page.reload();

    const filter = page.getByRole("button", {
      name: zhHans.common.filter,
      exact: true,
    });
    await filter.click();
    const statuses = page.getByRole("button", {
      name: zhHans.tasks.filters.allStatuses,
    });
    await statuses.click();
    const search = page.getByPlaceholder(
      zhHans.tasks.filters.searchStatusPlaceholder,
    );
    await search.fill(zhHans.status.running);
    const running = page.getByRole("option", {
      name: zhHans.status.running,
      exact: true,
    });
    await expect(running).toHaveAttribute("aria-checked", "false");
    await expect(running.locator("svg")).toHaveCSS("opacity", "0");
    await running.click();
    await expect(running).toHaveAttribute("aria-checked", "true");
    await expect(running.locator("svg")).toHaveCSS("opacity", "1");
    await page.keyboard.press("Escape");
    await expect(search).toBeHidden();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toBeHidden();

    await expect(page).toHaveURL(path);
    await filter.click();
    await expect(statuses).toBeVisible();
  });
}

test("filter actions stay reachable on a short screen", async ({ page }) => {
  await login(page, "/tasks?status=running");
  await page.setViewportSize({ width: 568, height: 320 });
  await page.getByRole("button", { name: /Filter/ }).click();
  const dialog = page.getByRole("dialog", { name: "Filter" });
  const reset = dialog.getByRole("button", { name: "Reset" });
  await reset.scrollIntoViewIfNeeded();
  await expect(dialog).toBeInViewport({ ratio: 1 });
  await expect(reset).toBeInViewport({ ratio: 1 });
  await reset.click();
  await expect(page).toHaveURL("/tasks");
});

test("paging uses applied filters, not a dismissed draft", async ({ page }) => {
  const tasks = Array.from({ length: 21 }, (_, i) => ({
    operationId: `task-${i}`,
    type: "TASK_TYPE_DEPLOY",
    status: "TASK_STATUS_SUCCEEDED",
  }));
  await page.route("**/ListOperations", (route) => {
    const { page, pageSize, actionableOnly, excludeType } = route
      .request()
      .postDataJSON();
    if (actionableOnly) {
      expect(excludeType).toEqual(["TASK_TYPE_BACKUP"]);
      return route.fulfill({
        json: {
          operations: [
            {
              operationId: "old-operation",
              type: "TASK_TYPE_DEPLOY",
              status: "TASK_STATUS_FAILED",
              retry: { enabled: true },
              totalCount: 3,
              failedCount: 1,
              succeededCount: 2,
            },
          ],
        },
      });
    }
    return route.fulfill({
      json: {
        operations: tasks.slice((page - 1) * pageSize, page * pageSize),
        totalCount: tasks.length,
      },
    });
  });
  await login(page, "/tasks?excludeType=backup");
  await page.getByRole("button", { name: /Filter/ }).click();
  await page.getByRole("button", { name: "All statuses" }).click();
  await page.getByRole("option", { name: "Failed", exact: true }).click();
  await page.keyboard.press("Escape");
  await expect(page.getByPlaceholder("Search statuses...")).toBeHidden();
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).toBeHidden();

  await page.getByRole("button", { name: "Next", exact: true }).click();
  await expect(page).toHaveURL("/tasks?page=2&excludeType=backup");
  await expect(page.getByText("task-20", { exact: true })).toBeVisible();
  await expect(page.getByText("old-operation", { exact: true })).toBeVisible();
  await expect(page.getByText("Partial failure")).toBeVisible();
  await expect(
    page.getByText("3 nodes · 2 succeeded · 1 failed"),
  ).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL("/tasks?excludeType=backup");
  await expect(page.getByText("task-0", { exact: true })).toBeVisible();
});
