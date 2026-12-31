const { test, expect } = require("../support/test");
const { unique, createModel, createRelease, createCoAPDevice, openDevice, detail, twin, launchTask } = require("../support/anchor");

test.describe("CoAP over DTLS devices", () => {
  test("COAP-1 a device connects with its key, sends data and survives a network change", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("coap-model"), protocol: "coap" });
    const credential = await createCoAPDevice(page, { id: unique("coap"), modelID });
    expect(credential.psk).toMatch(/^[0-9a-f]{32}$/i);

    const intruder = await stack.startCoAPDevice({ ...credential, psk: "00".repeat(16) });
    expect(intruder.connected, "a wrong key is refused").toBe(false);

    const device = await stack.startCoAPDevice(credential);
    expect(device.connected, device.error).toBe(true);
    await openDevice(page, credential.id);
    expect(await device.send("telemetry", { temperature: 21, location: { floor: "2" } })).toMatchObject({ code: "Changed" });
    await expect(twin(page, "temperature"), "the page updates without a reload").toHaveText("21");
    await expect(twin(page, "location.floor")).toHaveText('"2"');
    expect(await device.send("heartbeat")).toMatchObject({ code: "Changed" });

    await device.send("rebind");
    expect(await device.send("telemetry", { temperature: 22 }), "the session continues from a new address").toMatchObject({ code: "Changed" });
    await expect(twin(page, "temperature")).toHaveText("22");

    await page.reload();
    await expect(detail(page, "Communication", "Association")).toHaveText("Connected");
    await expect(detail(page, "Communication", "DTLS CID")).toHaveText("Yes");
    await expect(detail(page, "Device", "Status")).toHaveText("Connected");
    expect(await page.content(), "the key is never shown again").not.toContain(credential.psk);
  });

  test("COAP-2 read, write and firmware tasks run on a connected device", async ({ page, stack }) => {
    const modelName = unique("coap-task-model");
    const modelID = await createModel(page, { name: modelName, protocol: "coap" });
    const releaseID = await createRelease(page, { modelID, modelName, version: "2.0.0" });
    const credential = await createCoAPDevice(page, { id: unique("coap-task"), modelID });
    const device = await stack.startCoAPDevice(credential);
    await device.send("telemetry", { firmware: "1.0.0" });

    const read = await launchTask(page, credential.id, "read", { read: "/battery" });
    await expect(read.status).toHaveText("Success");
    await expect(page.locator("#telemetry-twin-panel")).toContainText("87");

    const write = await launchTask(page, credential.id, "write", { write: [{ path: "/config/interval", value: 15 }] });
    await expect(write.status).toHaveText("Success");
    const check = await launchTask(page, credential.id, "read", { read: "/config/interval" });
    await expect(check.status).toHaveText("Success");
    await expect(page.locator("#telemetry-twin-panel")).toContainText("15");

    const unknown = await launchTask(page, credential.id, "read", { read: "/missing" });
    await expect(unknown.status).toHaveText("Failure");

    const fota = await launchTask(page, credential.id, "fota", { releaseID });
    const installed = await device.waitForEvent("firmware installed", (event) => event.event === "firmware");
    expect(installed).toMatchObject({ version: "2.0.0", code: "Changed" });
    await expect(fota.status).toHaveText("Success");
    await page.reload();
    await expect(detail(page, "Device", "Firmware")).toHaveText("2.0.0");
  });

  test("COAP-3 a task waits for an offline device", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("coap-offline-model"), protocol: "coap" });
    const credential = await createCoAPDevice(page, { id: unique("coap-offline"), modelID });
    const task = await launchTask(page, credential.id, "read", { read: "/battery" });
    await expect(task.status).toHaveText("Pending");
    const device = await stack.startCoAPDevice(credential);
    expect(device.connected, device.error).toBe(true);
    await device.send("heartbeat");
    await expect(task.status).toHaveText("Success");
  });

  test("COAP-4 disabling a credential cuts off a connected device", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("coap-revoked-model"), protocol: "coap" });
    const credential = await createCoAPDevice(page, { id: unique("coap-revoked"), modelID });
    const device = await stack.startCoAPDevice(credential);
    await device.send("telemetry", { before: 1 });
    await openDevice(page, credential.id);
    await expect(twin(page, "before")).toHaveText("1");

    await page.getByRole("button", { name: "Disable credential" }).click();
    await expect(detail(page, "Communication", "Credential")).toHaveText("Disabled");
    const refused = await device.send("telemetry", { after: 1 });
    expect(refused.code, "the open session is refused").not.toBe("Changed");
    const again = await stack.startCoAPDevice(credential);
    expect(again.connected, "a new handshake is refused").toBe(false);

    await openDevice(page, credential.id);
    await expect(twin(page, "after")).toHaveCount(0);
    await page.getByRole("button", { name: "Enable credential" }).click();
    const back = await stack.startCoAPDevice(credential);
    expect(back.connected, "the device comes back once enabled").toBe(true);
  });
});
