import { defineConfig, devices } from "@playwright/test";

// The tests fake the control plane's API in the browser, so the web service
// only serves the built dashboard, with its real headers.
export default defineConfig({
  testDir: "e2e",
  use: { baseURL: "http://127.0.0.1:4173", ...devices["Desktop Chrome"] },
  webServer: {
    command: "node server/main.ts",
    env: { FREELANE_SERVER_URL: "http://127.0.0.1:9", FREELANE_LISTEN: "127.0.0.1:4173" },
    url: "http://127.0.0.1:4173",
    reuseExistingServer: !process.env.CI,
  },
});
