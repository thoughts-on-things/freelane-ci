import { defineConfig, devices } from "@playwright/test";

// The tests fake freelaned's API, so they only need the built dashboard.
export default defineConfig({
  testDir: "e2e",
  use: { baseURL: "http://127.0.0.1:4173", ...devices["Desktop Chrome"] },
  webServer: {
    command: "npx vite preview --host 127.0.0.1 --port 4173 --strictPort",
    url: "http://127.0.0.1:4173",
    reuseExistingServer: !process.env.CI,
  },
});
