import { defineConfig } from "@playwright/test";
import path from "node:path";
import { fileURLToPath } from "node:url";

// Resolve repo root so webServer commands run from there.
const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "..", "..");

export default defineConfig({
  testDir: "./tests",
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  retries: 1,
  workers: 1,
  reporter: [["list"]],
  use: {
    baseURL: "http://localhost:5173",
    trace: "retain-on-failure",
    video: "retain-on-failure",
    screenshot: "only-on-failure",
  },
  webServer: [
    {
      command: "go run ./cmd/bulk_file_importer db:prepare server",
      cwd: repoRoot,
      url: "http://localhost:3000/up",
      reuseExistingServer: true,
      timeout: 120_000,
      // 別のwebServerにすると、/upの応答を見てワーカーが起動済みと判定され、起動しない。
      env: { RAILS_ENV: "development", SOLID_QUEUE_IN_PUMA: "1" },
    },
    {
      command: "pnpm --dir frontend dev --port 5173",
      cwd: repoRoot,
      url: "http://localhost:5173",
      reuseExistingServer: true,
      timeout: 60_000,
    },
  ],
});
