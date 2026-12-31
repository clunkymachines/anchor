const path = require("path");
const { test, expect } = require("../support/test");
const { unique, createModel, createRelease, createAPIToken, openDevice, detail, invite } = require("../support/anchor");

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

  test("REL-3 the Updates counter follows the versions that devices report", async ({ page, request, newVisitor }) => {
    // A personal organisation, because the counter covers a whole organisation.
    const operator = await newVisitor();
    const { personal: organisationID } = await invite(page, operator, unique("operator"));
    const modelName = unique("counter-model");
    const modelID = await createModel(operator, { name: modelName, protocol: "api", organisationID });
    const releaseID = await createRelease(operator, { modelID, modelName, version: "2.0.0", organisationID });
    const headers = { Authorization: `Bearer ${await createAPIToken(operator, unique("counter-token"), organisationID)}` };
    const ids = ["1.0.0", "1.0.0", "2.0.0", ""].map((firmware) => ({ id: unique("counter"), firmware }));
    for (const { id, firmware } of ids) {
      const response = await request.put(`/api/v1/devices/${id}`, { headers, data: { device_model_id: modelID, software_versions: firmware ? { firmware } : {} } });
      expect(response.status()).toBe(200);
    }
    const card = (label) => operator.locator(".kpi-card", { has: operator.locator(`.kpi-label:text-is("${label}")`) }).locator(".kpi-value");
    const openDevices = () => operator.goto(`/devices?organisation_id=${organisationID}`);

    await openDevices();
    await expect(card("Total devices")).toHaveText("4");
    await expect(card("Updates"), "nothing is expected yet").toHaveText("0");

    await operator.goto(`/device-models/${modelID}?organisation_id=${organisationID}`);
    await operator.locator("[name=expected_release_id]").selectOption(String(releaseID));
    await operator.getByRole("button", { name: "Update expected release" }).click();
    await expect(detail(operator, "Model", "Expected release")).toContainText("2.0.0");
    await openDevices();
    await expect(card("Updates"), "two devices report an older version").toHaveText("2");

    await request.post(`/api/v1/devices/${ids[0].id}/check-in`, { headers, data: { data: { firmware: "2.0.0" } } });
    await openDevices();
    await expect(card("Updates"), "one device is now up to date").toHaveText("1");
  });
});
