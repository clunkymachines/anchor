const { test, expect } = require("../support/test");
const { unique, createModel, createRelease, createMQTTDevice, createAPIToken, invite } = require("../support/anchor");

test.describe("Organisations", () => {
  test("ORG-1 an invited member works in the organisation without administrator rights", async ({ page, newVisitor }) => {
    const member = await newVisitor();
    const { email, link } = await invite(page, member, unique("member"));
    const modelID = await createModel(page, { name: unique("shared-model"), protocol: "mqtt" });
    const device = await createMQTTDevice(page, { id: unique("shared"), modelID, password: "device-password" });

    await member.goto(`/devices/${device.id}?organisation_id=1`);
    await expect(member.getByRole("heading", { name: device.id, level: 1 })).toBeVisible();
    await member.goto("/organisations?organisation_id=1");
    await expect(member.getByRole("heading", { name: "Members" })).toBeVisible();
    await expect(member.getByRole("button", { name: "Invite" })).toHaveCount(0);
    await expect(member.getByRole("button", { name: "Create token" })).toHaveCount(0);
    expect((await member.request.post("/organisations/api-credentials", { form: { organisation_id: "1", name: "forbidden" }, maxRedirects: 0 })).status(), "a member cannot create a token").toBe(403);
    expect((await member.request.get("/integrations", { maxRedirects: 0 })).status(), "a member cannot open the integrations").toBe(403);

    const latecomer = await newVisitor();
    await latecomer.goto(new URL(link, page.url()).href);
    await expect(latecomer.getByRole("button", { name: "Create account" }), "an invitation works once").toHaveCount(0);

    await page.goto("/organisations");
    page.once("dialog", (dialog) => dialog.accept());
    await page.getByRole("row").filter({ hasText: email }).getByRole("button", { name: "Remove" }).click();
    await expect(page.getByRole("row").filter({ hasText: email })).toHaveCount(0);
    const afterRemoval = await member.request.get(`/devices/${device.id}?organisation_id=1`, { maxRedirects: 0 });
    expect(await afterRemoval.text(), "a removed member loses access").not.toContain(device.id);
  });

  test("ORG-2 an organisation cannot see or change another one", async ({ page, newVisitor }) => {
    const [owner, outsider] = [await newVisitor(), await newVisitor()];
    const { personal: organisationID } = await invite(page, owner, unique("owner"));
    const { personal: outsiderOrganisationID } = await invite(page, outsider, unique("outsider"));

    const modelName = unique("private-model");
    const modelID = await createModel(owner, { name: modelName, protocol: "mqtt", organisationID });
    const releaseID = await createRelease(owner, { modelID, modelName, version: "1.0.0", organisationID });
    const device = await createMQTTDevice(owner, { id: unique("private"), modelID, password: "device-password", organisationID });
    const secrets = new RegExp(`>\\s*${device.id}\\s*<|${modelName}|anchor-sim-firmware`);
    const urls = [
      `/devices/${device.id}?organisation_id=${organisationID}`,
      `/devices?organisation_id=${organisationID}`,
      `/device-models/${modelID}?organisation_id=${organisationID}`,
      `/releases/${releaseID}?organisation_id=${organisationID}`,
      `/org/${organisationID}/releases/${releaseID}/binary`,
    ];
    for (const url of urls) {
      expect(await (await owner.request.get(url)).text(), `the owner sees ${url}`).toMatch(secrets);
      expect(await (await outsider.request.get(url)).text(), `an outsider sees nothing at ${url}`).not.toMatch(secrets);
    }
    expect(await (await outsider.request.get(`/devices/${device.id}`)).text()).not.toMatch(secrets);

    // With a model of their own, only the owner of the device can stop the outsider.
    const ownModelID = await createModel(outsider, { name: unique("outsider-model"), protocol: "mqtt", organisationID: outsiderOrganisationID });
    const token = await createAPIToken(outsider, unique("outsider-token"), outsiderOrganisationID);
    const takeover = await outsider.request.put(`/api/v1/devices/${device.id}`, { headers: { Authorization: `Bearer ${token}` }, data: { device_model_id: ownModelID, mqtt_username: device.id, mqtt_password: "stolen-password" } });
    expect(takeover.status(), "the API refuses a device of another organisation").toBe(400);
    for (const target of [organisationID, outsiderOrganisationID]) {
      await outsider.request.post("/devices/delete", { form: { device_id: device.id, organisation_id: String(target) }, maxRedirects: 0 });
    }
    await owner.goto(`/devices/${device.id}?organisation_id=${organisationID}`);
    await expect(owner.getByRole("heading", { name: device.id, level: 1 }), "the device is still there").toBeVisible();
  });
});
