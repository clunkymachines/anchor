const path = require("path");
const { test, expect } = require("../support/test");
const { unique, createModel, createRelease, createMQTTDevice } = require("../support/anchor");
const paths = require("../support/paths");

test("PAGE-1 every page fits the screen on a computer and on a phone", async ({ page, stack }) => {
  const modelName = unique("page-model");
  const modelID = await createModel(page, { name: modelName, protocol: "mqtt" });
  const releaseID = await createRelease(page, { modelID, modelName, version: "1.0.0" });
  const device = await createMQTTDevice(page, { id: unique("page"), modelID, password: "device-password", tags: "beta, factory-floor" });
  await stack.mqttPublish({ ...device, topic: `dev/1/${device.id}/data`, payload: { battery: { percent: 87 }, firmware: "1.0.0" } });
  await stack.post(`/devices/${device.id}/tasks`, { organisation_id: "1", task_type: "read", read_paths: "battery.percent", ttl_days: "7" });
  const campaign = await stack.post("/campaigns", { organisation_id: "1", task_type: "read", target_type: "explicit", device_id: device.id, name: unique("page-campaign"), read_paths: "battery.percent", ttl_days: "7" });

  const pages = {
    devices: "/devices", device: `/devices/${device.id}`, "device-new": "/devices/new", "device-task": `/devices/${device.id}/tasks/new/fota`,
    models: "/device-models", model: `/device-models/${modelID}`, "model-new": "/device-models/new",
    releases: "/releases", release: `/releases/${releaseID}`, "release-new": "/releases/new",
    campaigns: "/campaigns", campaign: campaign.headers.get("location"), "campaign-new": "/campaigns/new?task_type=fota",
    organisations: "/organisations", integrations: "/integrations", settings: "/settings",
  };
  const problems = [];
  for (const [name, url] of Object.entries(pages)) {
    const response = await page.goto(url);
    if (response.status() !== 200) problems.push(`${name}: status ${response.status()}`);
    for (const [screen, width, height] of [["computer", 1400, 900], ["phone", 390, 844]]) {
      await page.setViewportSize({ width, height });
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
      if (overflow > 0) problems.push(`${name}: ${overflow}px wider than the ${screen} screen`);
      // For the release tester, who looks at them.
      await page.screenshot({ animations: "disabled", path: path.join(paths.screens, `${name}-${screen}.png`), fullPage: true });
    }
    await page.setViewportSize({ width: 1400, height: 900 });
    await page.evaluate(() => { document.documentElement.dataset.theme = "dark"; });
    await page.screenshot({ animations: "disabled", path: path.join(paths.screens, `${name}-dark.png`), fullPage: true });
  }
  expect(problems).toEqual([]);
});
