import { expect, type Page } from "@playwright/test";

const defaultKey = process.env.COMPOSIA_E2E_WEB_KEY ?? "dev-web-key";

export async function submitLoginForm(page: Page, key = defaultKey) {
  await page.getByLabel("API key").fill(key);
  await page.getByRole("button", { name: "Sign in" }).click();
}

export async function login(page: Page, destination = "/") {
  await page.goto(destination);
  await expect(
    page
      .getByRole("button", { name: "Sign in" })
      .or(page.locator("#main-content")),
  ).toBeVisible();

  if (new URL(page.url()).pathname === "/login") {
    await submitLoginForm(page);
  }

  await expect(page.locator("#main-content")).toBeVisible({ timeout: 15_000 });
  await expect(page.locator("[data-app-ready]")).toHaveCount(1);
}

export async function expectHeading(page: Page, name: string) {
  await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
}

export async function expectPageReady(page: Page) {
  // Initial SPA navigation can wait for live Agent data before mounting the page.
  await expect(page.locator("[data-app-ready]")).toHaveCount(1, {
    timeout: 15_000,
  });
  await expect(page.locator(".page-shell[aria-busy='true']")).toHaveCount(0, {
    timeout: 15_000,
  });
}
