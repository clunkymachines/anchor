const path = require("path");
const { test, expect } = require("../support/test");
const { unique, createModel, createRelease, createAPIToken, openDevice, detail } = require("../support/anchor");

const sbom = path.join(__dirname, "../fixtures/mbedtls-vulnerable.spdx");

test.describe("Releases and vulnerabilities", () => {
  test("CVE-1 Anchor finds the CVEs of a release and of the devices that run it", async ({ page, request }) => {
    // The first scan may download the vulnerability database.
    test.setTimeout(180_000);
    const modelName = unique("cve-model");
    const modelID = await createModel(page, { name: modelName, protocol: "api" });
    const releaseID = await createRelease(page, { modelID, modelName, version: "1.0.0", sbom });

    await page.goto(`/releases/${releaseID}`);
    const status = detail(page, "CVE status", "Status");
    await expect(status, "the open page shows the end of the scan").toHaveText(/^Impacted/, { timeout: 150_000 });
    const active = page.locator("section.card", { has: page.getByRole("heading", { name: "Active CVEs" }) }).locator("tbody tr");
    const waived = page.locator("section.card", { has: page.getByRole("heading", { name: "Waived CVEs" }) }).locator("tbody tr");
    const total = Number(await detail(page, "CVE status", "Active CVEs").innerText());
    expect(total).toBeGreaterThan(0);
    await expect(active).toHaveCount(total);
    await expect(active.first()).toContainText("mbedtls");

    const cve = (await active.first().locator("a").innerText()).trim();
    await active.first().locator("[name=note]").fill("Not compiled in");
    await active.first().getByRole("button", { name: "Mark not relevant" }).click();
    await expect(waived.filter({ hasText: cve })).toContainText("Not compiled in");
    await expect(active).toHaveCount(total - 1);
    await expect(detail(page, "CVE status", "Active CVEs")).toHaveText(String(total - 1));

    const token = await createAPIToken(page, unique("cve-token"));
    const id = unique("cve-device");
    await request.put(`/api/v1/devices/${id}`, { headers: { Authorization: `Bearer ${token}` }, data: { device_model_id: modelID, software_versions: { firmware: "1.0.0" } } });
    await openDevice(page, id);
    await expect(detail(page, "CVE status", "Status")).toHaveText(/^Impacted/);
    await expect(detail(page, "CVE status", "Release")).toContainText("1.0.0");
  });

  test("REL-1 a device is only offered the firmware of its model", async ({ page, request }) => {
    const [first, second] = [unique("model-a"), unique("model-b")];
    const firstID = await createModel(page, { name: first, protocol: "api" });
    const secondID = await createModel(page, { name: second, protocol: "api" });
    const releaseID = await createRelease(page, { modelID: firstID, modelName: first, version: "1.1.0" });
    await createRelease(page, { modelID: secondID, modelName: second, version: "9.9.9" });

    await page.goto(`/device-models/${firstID}`);
    const expected = page.locator("[name=expected_release_id]");
    await expected.selectOption(String(releaseID));
    await page.getByRole("button", { name: "Update expected release" }).click();
    await expect(detail(page, "Model", "Expected release")).toContainText("1.1.0");

    const token = await createAPIToken(page, unique("release-token"));
    const id = unique("release-device");
    await request.put(`/api/v1/devices/${id}`, { headers: { Authorization: `Bearer ${token}` }, data: { device_model_id: firstID } });
    await page.goto(`/devices/${id}/tasks/new/fota`);
    const options = page.locator("[name=release_id] option");
    await expect(options).toHaveCount(1);
    await expect(options).toContainText("1.1.0");
  });

  test("REL-2 a device model is only offered its own releases as expected release", async ({ page }) => {
    const [first, second] = [unique("model-c"), unique("model-d")];
    const firstID = await createModel(page, { name: first, protocol: "api" });
    const secondID = await createModel(page, { name: second, protocol: "api" });
    await createRelease(page, { modelID: firstID, modelName: first, version: "1.1.0" });
    await createRelease(page, { modelID: secondID, modelName: second, version: "9.9.9" });
    await page.goto("/device-models/new");
    await expect(page.getByLabel("Name")).toBeVisible();
    await expect(page.locator("[name=expected_release_id]"), "a new model has no release to offer").toHaveCount(0);

    await page.goto(`/device-models/${firstID}`);
    const options = page.locator("[name=expected_release_id] option");
    await expect(options.filter({ hasText: first })).toHaveCount(1);
    await expect(options.filter({ hasText: second }), "releases of another model").toHaveCount(0, { timeout: 1_000 });
  });
});
