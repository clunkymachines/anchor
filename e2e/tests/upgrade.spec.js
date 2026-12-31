const { test, expect } = require("../support/test");
const { signIn, detail, twin, firmwareImage } = require("../support/anchor");

const previousTag = process.env.ANCHOR_E2E_PREVIOUS_TAG;

test.describe("Upgrade", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test(`UPG-1 a database from ${previousTag} keeps working after the upgrade`, async ({ page, newStack }) => {
    const stack = newStack("upgrade");
    // The previous release has no callback secret.
    stack.callbackSecret = "";
    await stack.allocatePorts();
    stack.startBroker();
    await stack.startAnchor({ binary: process.env.ANCHOR_E2E_PREVIOUS_BINARY });
    await stack.post("/integrations/mqtt", { enabled: "1", broker_url: stack.mqttURL, client_id: "anchor-ingest", username: stack.brokerUsername, password: stack.brokerPassword, qos: "1" });
    await stack.waitForBrokerConnection();

    await stack.post("/device-models", { organisation_id: "1", name: "legacy-model", expected_heartbeat_seconds: "3600", expected_protocol: "mqtt" });
    const device = { username: "legacy-1", password: "legacy-password" };
    await stack.post("/devices", { organisation_id: "1", device_id: "legacy-1", device_model_id: "1", mqtt_username: device.username, mqtt_password: device.password, tags: "legacy" });
    const release = new FormData();
    const image = firmwareImage("2.0.0");
    release.set("organisation_id", "1");
    release.set("device_model_id", "1");
    release.set("version", "2.0.0");
    release.set("artifact", new Blob([image.buffer]), image.name);
    await stack.post("/releases", release);
    const publish = (payload) => stack.mqttPublish({ ...device, topic: "dev/1/legacy-1/data", payload });
    expect((await publish({ battery: 55, firmware: "1.0.0" })).ok).toBe(true);
    await stack.post("/devices/legacy-1/tasks", { organisation_id: "1", task_type: "fota", release_id: "1", ttl_days: "7" });

    const oldLogLength = stack.anchor.log().length;
    await stack.anchor.stop();
    await stack.startAnchor();
    expect(stack.anchor.log().slice(oldLogLength)).not.toMatch(/level=ERROR/);

    await signIn(page, stack.adminEmail, stack.adminPassword, stack.url);
    await page.goto(`${stack.url}/devices/legacy-1`);
    await expect(twin(page, "battery")).toHaveText("55");
    await expect(detail(page, "Device", "Model")).toHaveText("legacy-model");
    await expect(detail(page, "Device", "Firmware")).toHaveText("1.0.0");
    const task = page.locator("#device-tasks tbody tr").first();
    await expect(task.locator(".status-pill"), "the waiting task is still there").toHaveText("Pending");

    // The integration reconnects by itself and the device keeps its password.
    await expect(async () => {
      expect((await publish({ battery: 54 })).ok).toBe(true);
      await expect(twin(page, "battery")).toHaveText("54", { timeout: 1_000 });
    }).toPass({ timeout: 15_000 });
    const received = await stack.mqttReceive({ ...device, topic: "dev/1/legacy-1/task" });
    const url = received.payload.toString("latin1").match(/http:\/\/[\x21-\x7e]+?sig=[\w-]{22}/)?.[0];
    expect(url, "the waiting task now carries a signed URL").toBeTruthy();
    const firmware = await fetch(url);
    expect(firmware.status).toBe(200);
    expect(Buffer.from(await firmware.arrayBuffer()).equals(image.buffer), "the firmware file is intact").toBe(true);
    await publish({ task: 1, status: "success" });
    await expect(task.locator(".status-pill")).toHaveText("Success");
  });
});
