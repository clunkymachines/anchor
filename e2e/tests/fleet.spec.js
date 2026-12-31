const { test, expect } = require("../support/test");
const { unique, createModel, createRelease, createAPIToken, openDevice, detail, twin, launchTask, campaignCounts } = require("../support/anchor");

// These scenarios use fleet-sim, the simulator shipped with every release.
test.describe("Tasks and campaigns on a fleet", () => {
  test("TASK-1 read, write and firmware tasks run on a connected device", async ({ page, stack }) => {
    const modelName = unique("task-model");
    const modelID = await createModel(page, { name: modelName, protocol: "mqtt" });
    const releaseID = await createRelease(page, { modelID, modelName, version: "2.0.0" });
    const prefix = `${unique("task")}-`;
    const token = await createAPIToken(page, unique("task-token"));
    await stack.startFleet({ prefix, token, modelID, size: 1, args: ["-task-start-delay", "300ms", "-task-duration-min", "500ms", "-task-duration-max", "600ms"] });
    const device = `${prefix}1`;

    const read = await launchTask(page, device, "read", { read: "battery.percent" });
    await expect(read.status).toHaveText("Success");

    const write = await launchTask(page, device, "write", { write: [{ path: "config.mode", value: "maintenance" }] });
    await expect(write.status).toHaveText("Success");
    await expect(twin(page, "config.mode"), "the device reports the value it received").toHaveText('"maintenance"');

    const refused = await launchTask(page, device, "write", { write: [{ path: "config.unknown", value: 1 }] });
    await expect(refused.status).toHaveText("Failure");
    await expect(refused.row).toContainText("unsupported write path");

    await expect(detail(page, "Device", "Firmware")).toHaveText("1.0.0");
    const fota = await launchTask(page, device, "fota", { releaseID });
    await expect(fota.status, "the open page follows the update").toHaveText("In progress");
    await expect(fota.status).toHaveText("Success");
    await expect(twin(page, "firmware")).toHaveText('"2.0.0"');
    await page.reload();
    await expect(detail(page, "Device", "Firmware")).toHaveText("2.0.0");
    await expect(detail(page, "CVE status", "Release"), "the new version is matched with its release").toContainText("2.0.0");
  });

  test("CAMP-1 a firmware campaign updates a fleet and reports each failure", async ({ page, stack }) => {
    const modelName = unique("campaign-model");
    const modelID = await createModel(page, { name: modelName, protocol: "mqtt" });
    await createRelease(page, { modelID, modelName, version: "3.0.0" });
    const prefix = `${unique("fleet")}-`;
    const token = await createAPIToken(page, unique("fleet-token"));
    // The demo-rollout profile always gives three successes, one failure and one rollback.
    await stack.startFleet({ prefix, token, modelID, size: 5, args: ["-task-profile", "demo-rollout", "-task-start-delay", "100ms", "-task-duration-min", "300ms", "-task-duration-max", "900ms"] });

    await page.goto(`/devices?model_id=${modelID}`);
    await page.getByLabel("Select all devices on this page").check();
    await page.locator("summary", { has: page.locator("[data-campaign-selection-label]") }).click();
    await page.locator("[data-campaign-submit][value=fota]").click();
    await expect(page.locator("[data-campaign-estimate]")).toHaveText("5");
    const campaign = unique("rollout");
    await page.locator("#campaign-create-form [name=name]").fill(campaign);
    await page.getByRole("button", { name: "Start FOTA campaign" }).click();
    await expect(page.getByRole("heading", { name: campaign, level: 1 })).toBeVisible();

    await expect(async () => {
      await page.reload();
      const counts = await campaignCounts(page);
      expect(counts).toMatchObject({ Success: 3, Failure: 2, Queued: 0, Pending: 0, "In progress": 0 });
    }).toPass({ timeout: 20_000 });
    await expect(page.locator("section.card", { has: page.getByRole("heading", { name: "Campaign", exact: true }) }).locator(".card-header .status-pill")).toHaveText("Finished");
    await expect(page.getByRole("row").filter({ hasText: "simulated checksum mismatch" })).toHaveCount(1);
    await expect(page.getByRole("row").filter({ hasText: "Automatic rollback completed to 1.0.0" })).toHaveCount(1);

    await page.goto(`/devices?model_id=${modelID}`);
    await expect(page.getByRole("row").filter({ hasText: "firmware=3.0.0" })).toHaveCount(3);
    await expect(page.getByRole("row").filter({ hasText: "firmware=1.0.0" })).toHaveCount(2);
  });

  test("CAMP-2 a campaign targets a tag, and canceling it stops what has not run", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("offline-model"), protocol: "mqtt" });
    const tag = unique("canary");
    const token = await createAPIToken(page, unique("offline-token"));
    const ids = [1, 2, 3].map((n) => `${tag}-device-${n}`);
    const response = await page.request.post("/api/v1/devices/bulk-upsert", {
      headers: { Authorization: `Bearer ${token}` },
      data: { devices: ids.map((id, i) => ({ id, device_model_id: modelID, mqtt_username: id, mqtt_password: "offline-password", tags: i < 2 ? [tag] : [] })) },
    });
    expect(response.ok()).toBe(true);

    await page.goto("/campaigns");
    await page.locator("summary", { hasText: "Create campaign" }).click();
    await page.getByRole("link", { name: "Read" }).click();
    await page.locator("[name=target_tag]").fill(tag);
    await page.locator("[name=target_model_id]").selectOption(String(modelID));
    await expect(page.locator("[data-campaign-estimate]"), "the estimate follows the filters").toHaveText("2");
    const campaign = unique("audit");
    await page.locator("[name=name]").fill(campaign);
    await page.locator("[name=read_paths]").fill("battery.percent");
    await page.getByRole("button", { name: "Start Read campaign" }).click();
    await expect(page.getByRole("heading", { name: campaign, level: 1 })).toBeVisible();
    expect((await campaignCounts(page)).Pending).toBe(2);
    await expect(page.getByRole("row").filter({ hasText: ids[2] }), "a device without the tag is left out").toHaveCount(0);

    page.once("dialog", (dialog) => dialog.accept());
    await page.getByRole("button", { name: "Cancel campaign" }).click();
    await expect(page.getByRole("button", { name: "Cancel campaign" })).toHaveCount(0);
    expect(await campaignCounts(page)).toMatchObject({ Canceled: 2, Pending: 0 });
    const received = await stack.mqttReceive({ username: ids[0], password: "offline-password", topic: `dev/${stack.organisationID}/${ids[0]}/task`, seconds: 1 });
    expect(received.payload.length, "a canceled task is not delivered").toBe(0);
  });
});
