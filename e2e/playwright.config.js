const { defineConfig } = require("@playwright/test");

module.exports = defineConfig({
  testDir: "./tests",
  globalSetup: "./support/global-setup.js",
  outputDir: "../build/e2e/results",
  // Each worker runs its own Anchor, broker and CoAP frontend on free ports.
  workers: Number(process.env.ANCHOR_E2E_WORKERS) || 4,
  // A retry would hide an intermittent bug in the product.
  retries: 0,
  forbidOnly: true,
  timeout: 40_000,
  expect: { timeout: 8_000 },
  reporter: [
    ["list"],
    ["html", { outputFolder: "../build/e2e/report", open: "never" }],
    ["json", { outputFile: "../build/e2e/results.json" }],
  ],
  use: {
    channel: process.env.ANCHOR_E2E_BROWSER_CHANNEL || "chrome",
    viewport: { width: 1400, height: 900 },
    actionTimeout: 8_000,
    navigationTimeout: 10_000,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
});
