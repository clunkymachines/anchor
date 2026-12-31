const { test, expect } = require("../support/test");
const { unique, createModel, createMQTTDevice, openDevice, detail, twin, launchTask } = require("../support/anchor");

const dataTopic = (stack, device) => `dev/${stack.organisationID}/${device.id}/data`;
const taskTopic = (stack, device) => `dev/${stack.organisationID}/${device.id}/task`;

test.describe("MQTT devices", () => {
  test("MQTT-1 telemetry from a new device appears on its open page", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("thermostat"), protocol: "mqtt" });
    const device = await createMQTTDevice(page, { id: unique("mqtt"), modelID, password: "device-password" });
    await openDevice(page, device.id);
    await expect(detail(page, "Device", "Last seen")).toHaveText("Never");

    const sent = await stack.mqttPublish({ ...device, topic: dataTopic(stack, device), payload: { battery: { percent: 87 }, online: true, firmware: "1.4.2" } });
    expect(sent.ok, sent.stderr).toBe(true);
    await expect(twin(page, "battery.percent"), "the page updates without a reload").toHaveText("87");
    await expect(twin(page, "online")).toHaveText("true");

    await stack.mqttPublish({ ...device, topic: dataTopic(stack, device), payload: { battery: { percent: 86 } } });
    await expect(twin(page, "battery.percent")).toHaveText("86");
    await expect(twin(page, "online"), "values missing from a message are kept").toHaveText("true");

    await page.reload();
    await expect(detail(page, "Device", "Status")).toHaveText("Connected");
    await expect(detail(page, "Device", "Firmware")).toHaveText("1.4.2");
  });

  test("MQTT-2 a device cannot act for another one", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("isolated"), protocol: "mqtt" });
    const attacker = await createMQTTDevice(page, { id: unique("attacker"), modelID, password: "attacker-password" });
    const victim = await createMQTTDevice(page, { id: unique("victim"), modelID, password: "victim-password" });

    const badPassword = await stack.mqttPublish({ ...attacker, password: "wrong", topic: dataTopic(stack, attacker), payload: { ok: 1 } });
    expect(badPassword.ok, "a wrong password is refused").toBe(false);

    await stack.mqttPublish({ ...attacker, topic: dataTopic(stack, victim), payload: { forged: 1 } });
    // The victim's own message proves that the forged one had time to arrive.
    await stack.mqttPublish({ ...victim, topic: dataTopic(stack, victim), payload: { genuine: 1 } });
    await openDevice(page, victim.id);
    await expect(twin(page, "genuine")).toHaveText("1");
    await expect(twin(page, "forged"), "forged telemetry is refused").toHaveCount(0);

    for (const topic of [taskTopic(stack, victim), `dev/${stack.organisationID}/+/task`, "#"]) {
      const listening = await stack.mqttReceive({ ...attacker, topic, seconds: 1 });
      expect(listening.stderr, `subscription to ${topic} is refused`).toMatch(/denied|not authorized/i);
    }
  });

  test("MQTT-3 a gateway sends data for another device", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("gateway"), protocol: "mqtt" });
    const gateway = await createMQTTDevice(page, { id: unique("gateway"), modelID, password: "gateway-password", gateway: true });
    const leaf = await createMQTTDevice(page, { id: unique("leaf"), modelID, password: "leaf-password" });

    await stack.mqttPublish({ ...gateway, topic: dataTopic(stack, leaf), payload: { temperature: 21.5 } });
    await openDevice(page, leaf.id);
    await expect(twin(page, "temperature")).toHaveText("21.5");
  });

  test("MQTT-4 a task waits for an offline device, then runs when it connects", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("sleepy"), protocol: "mqtt" });
    const device = await createMQTTDevice(page, { id: unique("sleepy"), modelID, password: "device-password" });
    const task = await launchTask(page, device.id, "read", { read: "battery.percent" });
    await expect(task.status).toHaveText("Pending");

    const received = await stack.mqttReceive({ ...device, topic: taskTopic(stack, device) });
    expect(received.payload.toString("latin1"), "the task is sent again on subscription").toContain("battery.percent");

    const report = (payload) => stack.mqttPublish({ ...device, topic: dataTopic(stack, device), payload: { task: task.id, ...payload } });
    await report({ status: "in_progress", msg: "reading sensor" });
    await expect(task.status).toHaveText("In progress");
    await expect(task.row).toContainText("reading sensor");
    await report({ status: "failure", msg: "sensor unplugged" });
    await expect(task.status).toHaveText("Failure");
    await expect(task.row).toContainText("sensor unplugged");
    await report({ status: "success" });
    await stack.mqttPublish({ ...device, topic: dataTopic(stack, device), payload: { after: 1 } });
    await expect(twin(page, "after")).toHaveText("1");
    await expect(task.status, "a finished task does not change any more").toHaveText("Failure");
  });

  test("MQTT-5 an operator cancels a task before the device takes it", async ({ page, stack }) => {
    const modelID = await createModel(page, { name: unique("cancel"), protocol: "mqtt" });
    const device = await createMQTTDevice(page, { id: unique("cancel"), modelID, password: "device-password" });
    const task = await launchTask(page, device.id, "read", { read: "battery.percent" });
    page.once("dialog", (dialog) => dialog.accept());
    await task.row.getByRole("button", { name: "Cancel" }).click();
    await expect(task.status).toHaveText("Canceled");

    const received = await stack.mqttReceive({ ...device, topic: taskTopic(stack, device), seconds: 1 });
    expect(received.payload.length, "a canceled task is not delivered").toBe(0);
  });
});
