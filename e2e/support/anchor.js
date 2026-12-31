// User actions shared by the scenarios. They go through the pages, like a user.
const { expect } = require("@playwright/test");

let sequence = 0;

// unique keeps scenarios independent when they share an Anchor.
const unique = (name) => `${name}-${process.pid.toString(36)}${(sequence++).toString(36)}`;

const firmwareImage = (version) => ({
  name: `firmware-${version}.bin`,
  mimeType: "application/octet-stream",
  buffer: Buffer.concat([Buffer.from(`anchor-sim-firmware:${version}\n`), Buffer.alloc(32 * 1024, 0xa5)]),
});

// within adds the organisation to a path. Without one, Anchor picks the first.
const within = (organisationID, route) => (organisationID ? `${route}?organisation_id=${organisationID}` : route);

async function signIn(page, email, password, url = "") {
  await page.goto(`${url}/login`);
  await page.getByLabel("Email").fill(email);
  await page.locator("[name=password]").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

const idFromLink = async (link, collection) => Number((await link.getAttribute("href")).match(new RegExp(`/${collection}/(\\d+)`))[1]);

async function createModel(page, { name, protocol, heartbeat = 60, organisationID }) {
  await page.goto(within(organisationID, "/device-models/new"));
  await page.getByLabel("Name").fill(name);
  await page.locator("[name=expected_heartbeat_seconds]").fill(String(heartbeat));
  await page.locator("[name=expected_protocol]").selectOption(protocol);
  await page.getByRole("button", { name: "Create model" }).click();
  await page.goto(within(organisationID, "/device-models"));
  return idFromLink(page.getByRole("link", { name, exact: true }), "device-models");
}

async function createRelease(page, { modelID, modelName, version, sbom, organisationID }) {
  await page.goto(within(organisationID, "/releases/new"));
  await page.locator("[name=device_model_id]").selectOption(String(modelID));
  await page.locator("[name=version]").fill(version);
  await page.locator("[name=artifact]").setInputFiles(firmwareImage(version));
  if (sbom) await page.locator("[name=spdx_files]").setInputFiles(sbom);
  await page.getByRole("button", { name: "Create release" }).click();
  await page.waitForURL((url) => !url.pathname.endsWith("/new"));
  await page.goto(within(organisationID, "/releases"));
  const row = page.getByRole("row").filter({ hasText: modelName }).filter({ hasText: version });
  await expect(row).toHaveCount(1);
  return idFromLink(row.locator("a[href*='/releases/']").first(), "releases");
}

async function createAPIToken(page, name, organisationID) {
  await page.goto(within(organisationID, "/organisations"));
  const form = page.locator("form[action='/organisations/api-credentials']");
  await form.locator("[name=name]").fill(name);
  await form.getByRole("button", { name: "Create token" }).click();
  const token = await page.getByLabel("New token").inputValue();
  expect(token).toMatch(/^anc_org_/);
  return token;
}

// invite creates an account through an invitation and leaves it signed in.
async function invite(adminPage, visitorPage, name) {
  const email = `${name}@example.com`;
  await adminPage.goto("/organisations");
  const form = adminPage.locator("form[action='/organisations/invitations']");
  await form.locator("[name=email]").fill(email);
  await form.getByRole("button", { name: "Invite" }).click();
  const link = await adminPage.getByLabel("Invitation URL").inputValue();

  await visitorPage.goto(new URL(link, adminPage.url()).href);
  await visitorPage.getByLabel("Display name").fill(name);
  await visitorPage.locator("[name=password]").fill("member-password");
  await visitorPage.getByRole("button", { name: "Create account" }).click();
  await expect(visitorPage.getByRole("heading", { name: "Organisations", level: 1 }), "the new member is signed in").toBeVisible();

  // Every account also has a personal organisation.
  const options = await visitorPage.locator(".organisation-option").evaluateAll((items) => items.map((item) => Number(item.value)));
  expect(options).toHaveLength(2);
  return { email, link, personal: options.find((id) => id !== 1) };
}

async function startDeviceForm(page, { id, modelID, tags, organisationID }) {
  await page.goto(within(organisationID, "/devices/new"));
  await page.locator("[name=device_id]").fill(id);
  if (tags) await page.locator("[name=tags]").fill(tags);
  await page.locator("[name=device_model_id]").selectOption(String(modelID));
}

async function createMQTTDevice(page, { id, modelID, password, tags, gateway = false, organisationID }) {
  await startDeviceForm(page, { id, modelID, tags, organisationID });
  await page.locator("[name=mqtt_username]").fill(id);
  await page.locator("[name=mqtt_password]").fill(password);
  if (gateway) await page.locator("[name=is_gateway]").check();
  await page.getByRole("button", { name: "Create device" }).click();
  await page.waitForURL((url) => !url.pathname.endsWith("/new"));
  return { id, username: id, password };
}

async function createCoAPDevice(page, { id, modelID }) {
  await startDeviceForm(page, { id, modelID });
  await page.getByRole("button", { name: "Create device" }).click();
  await expect(page.getByRole("heading", { name: "Device created" })).toBeVisible();
  return { id, identity: await page.getByLabel("PSK identity").inputValue(), psk: await page.getByLabel("Pre-shared key (hexadecimal)").inputValue() };
}

async function openDevice(page, id) {
  await page.goto(`/devices/${id}`);
  await expect(page.getByRole("heading", { name: id, level: 1 })).toBeVisible();
}

// detail returns the value shown next to a label, inside one card.
function detail(page, card, label) {
  return page.locator("section.card", { has: page.getByRole("heading", { name: card, exact: true }) })
    .locator(".key-value-row", { has: page.locator(`dt:text-is("${label}")`) }).locator("dd");
}

// twin returns the value cell of a device twin property.
function twin(page, path) {
  return page.locator("#telemetry-twin-panel tr", { has: page.locator(`td:first-child:text-is("${path}")`) }).locator("td").nth(1);
}

// launchTask starts a task and leaves the page on the device, which then
// updates by itself.
async function launchTask(page, deviceID, type, fields) {
  await openDevice(page, deviceID);
  await page.locator("summary", { hasText: "Launch task" }).click();
  await page.getByRole("link", { name: { read: "Read", write: "Write", fota: "FOTA" }[type] }).click();
  if (fields.read) await page.locator("[name=read_paths]").fill(fields.read);
  if (fields.write) await page.locator("[name=write_values]").fill(JSON.stringify(fields.write));
  if (fields.releaseID) await page.locator("[name=release_id]").selectOption(String(fields.releaseID));
  await page.getByRole("button", { name: /^Launch / }).click();
  await expect(page.getByRole("heading", { name: deviceID, level: 1 })).toBeVisible();
  const row = page.locator("#device-tasks tbody tr", { has: page.locator(`td:nth-child(2):text-is("${type}")`) }).first();
  await expect(row).toBeVisible();
  return {
    id: Number(await row.locator("td").first().innerText()),
    status: row.locator(".status-pill"),
    row,
  };
}

// counts reads the results card of a campaign.
async function campaignCounts(page) {
  return Object.fromEntries(await page.locator(".campaign-count").evaluateAll((cells) => cells.map((cell) => [cell.querySelector("span").textContent, Number(cell.querySelector("strong").textContent)])));
}

module.exports = {
  unique, firmwareImage, signIn, createModel, createRelease, createAPIToken, startDeviceForm,
  createMQTTDevice, createCoAPDevice, invite, openDevice, detail, twin, launchTask, campaignCounts,
};
