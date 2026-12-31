const { test, expect } = require("../support/test");
const { unique, createModel, createMQTTDevice, openDevice, launchTask } = require("../support/anchor");

test.describe("Device inventory", () => {
  test("INV-1 an operator finds, tags and deletes devices", async ({ page, stack }) => {
    const modelName = unique("inventory-model");
    const modelID = await createModel(page, { name: modelName, protocol: "mqtt" });
    const prefix = unique("inventory");
    const [first, second, third] = [`${prefix}-a`, `${prefix}-b`, `${prefix}-c`];
    const [indoor, beta] = [unique("indoor"), unique("beta")];
    await createMQTTDevice(page, { id: first, modelID, password: "device-password", tags: indoor });
    await createMQTTDevice(page, { id: second, modelID, password: "device-password", tags: indoor });
    await createMQTTDevice(page, { id: third, modelID, password: "device-password" });
    const rows = page.locator(".device-inventory-card tbody tr", { has: page.locator("[name=device_id]") });

    await page.goto("/devices");
    await page.locator("#device-filter-search").fill(prefix);
    await page.getByRole("button", { name: "Apply filters" }).click();
    await expect(rows).toHaveCount(3);

    await page.getByLabel(`Select device ${second}`).check();
    await page.getByLabel(`Select device ${third}`).check();
    await page.locator("#bulk-tag-input").fill(beta);
    await page.getByRole("button", { name: "Add tag" }).click();
    await expect(rows.filter({ hasText: beta })).toHaveCount(2);

    await page.goto(`/devices?tag=${indoor}&tag=${beta}`);
    await expect(rows, "devices must match all tags").toHaveCount(1);
    await expect(rows).toContainText(second);

    await page.goto(`/devices?model_id=${modelID}`);
    page.once("dialog", (dialog) => dialog.accept());
    await rows.filter({ hasText: first }).getByRole("button", { name: "Delete" }).click();
    await expect(page.getByRole("heading", { name: "Devices", level: 1 })).toBeVisible();
    expect((await page.request.get(`/devices/${first}`)).status()).toBe(404);
    const login = await stack.mqttPublish({ username: first, password: "device-password", topic: `dev/1/${first}/data`, payload: { ghost: 1 } });
    expect(login.ok, "a deleted device cannot connect").toBe(false);

    await launchTask(page, second, "read", { read: "battery.percent" });
    page.once("dialog", (dialog) => dialog.accept());
    await page.getByRole("button", { name: "Delete device" }).click();
    await expect(page.getByText("it has task history"), "history is never erased").toBeVisible();
    await openDevice(page, second);
  });

  test("INV-2 a device ID already in use is refused", async ({ page }) => {
    const modelID = await createModel(page, { name: unique("duplicate-model"), protocol: "mqtt" });
    const id = unique("duplicate");
    await createMQTTDevice(page, { id, modelID, password: "device-password" });
    await page.goto("/devices/new");
    await page.locator("[name=device_id]").fill(id);
    await page.locator("[name=device_model_id]").selectOption(String(modelID));
    await page.locator("[name=mqtt_username]").fill(unique("other"));
    await page.locator("[name=mqtt_password]").fill("another-password");
    await page.getByRole("button", { name: "Create device" }).click();
    await expect(page.getByText("already in use")).toBeVisible();
  });
});
