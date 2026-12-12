import { defineConfig } from "@playwright/test";

// One end-to-end test of the most frequent operator workflow, against the real
// Go server serving the built UI (run `npm run build` first).
export default defineConfig({
  testDir: "e2e",
  timeout: 90_000,
  expect: { timeout: 15_000 },
  retries: process.env.CI ? 1 : 0,
  use: {
    baseURL: "http://localhost:8090",
    viewport: { width: 1500, height: 1100 },
    trace: "retain-on-failure",
    // Use a locally installed Chrome when provided; CI installs Playwright's Chromium.
    launchOptions: process.env.PW_CHROME ? { executablePath: process.env.PW_CHROME } : {},
  },
  webServer: {
    command: "go run ./cmd/server",
    cwd: "../backend",
    url: "http://localhost:8090/api/v1/readyz", // ready once plans are seeded
    timeout: 120_000,
    reuseExistingServer: false,
    env: {
      ADDR: ":8090",
      TLE_SOURCE: "demo", // deterministic and offline; CelesTrak is the default otherwise
      STATIC_DIR: "../frontend/dist",
      SIM_SPEED: "1",
      SIM_UPLINK_FAIL_RATE: "0",
      SIM_PAYLOAD_FAIL_RATE: "0",
    },
  },
});
