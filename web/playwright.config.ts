import { defineConfig } from "@playwright/test";

const host = "127.0.0.1";
const port = 4173;
const baseURL = process.env.PLAYWRIGHT_BASE_URL ?? `http://${host}:${port}`;

export default defineConfig({
  testDir: "./e2e",
  // A saturated runner makes navigation and screenshot steps flake on the 30s test timeout.
  retries: 1,
  workers: process.env.CI ? 4 : undefined,
  reporter: process.env.CI ? "list" : "html",
  use: {
    baseURL,
    launchOptions: {
      executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH,
    },
    trace: "retain-on-failure",
  },
  webServer: process.env.PLAYWRIGHT_BASE_URL
    ? undefined
    : {
        command: `deno task build && deno task preview --host ${host} --port ${port}`,
        reuseExistingServer: !process.env.CI,
        timeout: 600_000,
        url: baseURL,
      },
});
