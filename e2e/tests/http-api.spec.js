const { test, expect } = require("../support/test");
const { unique, createModel, createRelease, createAPIToken, openDevice, detail, twin, launchTask } = require("../support/anchor");

test.describe("HTTP API", () => {
  test("API-1 an application backend creates a device, sends data and runs its tasks", async ({ page, request }) => {
    const modelName = unique("api-model");
    const modelID = await createModel(page, { name: modelName, protocol: "api" });
    const releaseID = await createRelease(page, { modelID, modelName, version: "2.0.0" });
    const headers = { Authorization: `Bearer ${await createAPIToken(page, unique("backend"))}` };
    const id = unique("relay");

    const created = await request.put(`/api/v1/devices/${id}`, { headers, data: { device_model_id: modelID, software_versions: { firmware: "1.0.0" }, tags: ["beta"] } });
    expect(await created.json()).toMatchObject({ id, status: "created", tags: ["beta"] });
    const checkIn = async (data) => {
      const response = await request.post(`/api/v1/devices/${id}/check-in`, { headers, data });
      expect(response.status(), await response.text()).toBe(200);
      return (await response.json()).task;
    };

    await openDevice(page, id);
    expect(await checkIn({ data: { battery: { percent: 82 } } })).toBeNull();
    await expect(twin(page, "battery.percent"), "the page updates without a reload").toHaveText("82");
    await checkIn({ observed_at: "2020-01-01T00:00:00Z", data: { battery: { percent: 5 } } });
    await page.reload();
    await expect(twin(page, "battery.percent"), "an old observation does not replace a newer one").toHaveText("82");

    const write = await launchTask(page, id, "write", { write: [{ path: "interval", value: 60 }] });
    expect(await checkIn({})).toMatchObject({ id: write.id, type: "write", parameters: { values: [{ path: "interval", value: 60 }] } });
    await checkIn({ task_status: { task: write.id, status: "in_progress" } });
    await expect(write.status).toHaveText("In progress");
    await page.waitForTimeout(200); // LIVE-1 covers updates that follow each other closely.
    expect(await checkIn({ task_status: { task: write.id, status: "success", msg: "applied" } })).toBeNull();
    await expect(write.status).toHaveText("Success");

    const fota = await launchTask(page, id, "fota", { releaseID });
    const { parameters } = await checkIn({});
    const firmware = await fetch(parameters.url);
    expect(firmware.status, "the signed URL needs no other credential").toBe(200);
    expect(await firmware.text()).toContain("anchor-sim-firmware:2.0.0");
    const forged = await fetch(parameters.url.replace(/sig=[^&]+/, "sig=AAAAAAAAAAAAAAAAAAAAAA"));
    expect(forged.ok, "a changed signature is refused").toBe(false);
    await checkIn({ data: { firmware: { version: "2.0.0" } }, task_status: { task: fota.id, status: "success" } });
    await expect(fota.status).toHaveText("Success");
    await page.reload();
    await expect(detail(page, "Device", "Firmware")).toHaveText("2.0.0");
  });

  test("API-2 a rotated or disabled token stops working at once", async ({ page, request }) => {
    const modelID = await createModel(page, { name: unique("token-model"), protocol: "api" });
    const name = unique("token");
    const first = await createAPIToken(page, name);
    const id = unique("token-device");
    const upsert = async (token) => (await request.put(`/api/v1/devices/${id}`, { headers: token ? { Authorization: `Bearer ${token}` } : {}, data: { device_model_id: modelID } })).status();
    expect(await upsert(first)).toBe(200);
    expect(await upsert(""), "a request without a token is refused").toBe(401);

    const row = page.getByRole("row").filter({ hasText: name });
    await row.getByRole("button", { name: "Rotate" }).click();
    const second = await page.getByLabel("New token").inputValue();
    expect(second).not.toBe(first);
    expect(await upsert(first), "the previous token is refused").toBe(401);
    expect(await upsert(second)).toBe(200);

    await row.getByRole("button", { name: "Disable" }).click();
    await expect(row.locator(".status-pill")).toHaveText("Disabled");
    expect(await upsert(second), "a disabled token is refused").toBe(401);
  });
});
