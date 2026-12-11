import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    // `npm run dev` talks to a local control plane, as the web service does.
    proxy: Object.fromEntries(
      [
        "/freelane.v1.CapacityService",
        "/freelane.v1.FleetService",
        "/freelane.v1.AgentsService",
        "/freelane.v1.SessionService",
        "/auth",
      ].map((path) => [path, process.env.FREELANE_SERVER_URL ?? "http://127.0.0.1:8080"]),
    ),
  },
  test: {
    environment: "jsdom",
    include: ["src/**/*.test.{ts,tsx}", "server/**/*.test.ts"],
  },
});
