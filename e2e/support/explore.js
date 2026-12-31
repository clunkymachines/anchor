// Runs a private Anchor with sample data until it is interrupted. The addresses
// and credentials are printed and saved in build/e2e/explore/session.json.
//
// A script can drive it: const { page, session, close } = await require("<repo>/e2e/support/explore").open();
const fs = require("fs");
const path = require("path");
const { chromium } = require("@playwright/test");
const { createCoAPDevice, createModel, createRelease, createAPIToken, signIn } = require("./anchor");
const { buildCurrent, checkTools } = require("./build");
const paths = require("./paths");
const { Stack } = require("./stack");

const directory = path.join(paths.output, "explore");
const sessionFile = path.join(directory, "session.json");

async function openPage(session) {
  const browser = await chromium.launch({ channel: process.env.ANCHOR_E2E_BROWSER_CHANNEL || "chrome" });
  const context = await browser.newContext({ baseURL: session.url, viewport: { width: 1400, height: 900 } });
  context.setDefaultTimeout(8_000);
  const page = await context.newPage();
  await signIn(page, session.email, session.password);
  await page.waitForURL((url) => url.pathname !== "/login");
  return { page, context, session, close: () => browser.close() };
}

const open = () => openPage(JSON.parse(fs.readFileSync(sessionFile, "utf8")));

async function main() {
  checkTools();
  if (fs.existsSync(sessionFile)) {
    const { pid } = JSON.parse(fs.readFileSync(sessionFile, "utf8"));
    let alive = true;
    try { process.kill(pid, 0); } catch { alive = false; }
    if (alive) throw new Error(`An exploration is already running with process ${pid}.`);
  }
  fs.rmSync(directory, { recursive: true, force: true });
  const version = await buildCurrent();
  const stack = new Stack("stack", directory);
  const stop = async () => {
    await stack.stop();
    fs.rmSync(sessionFile, { force: true });
    process.exit();
  };
  process.on("SIGINT", stop);
  process.on("SIGTERM", stop);
  await stack.start();

  const session = {
    pid: process.pid, version, url: stack.url, email: stack.adminEmail, password: stack.adminPassword,
    mqttURL: stack.mqttURL, coapAddress: `127.0.0.1:${stack.coapPort}`, organisationID: stack.organisationID, logs: stack.directory,
  };
  const { page, close } = await openPage(session);
  const modelID = await createModel(page, { name: "Sample MQTT", protocol: "mqtt" });
  await createRelease(page, { modelID, modelName: "Sample MQTT", version: "2.0.0" });
  session.apiToken = await createAPIToken(page, "explore");
  const coapModelID = await createModel(page, { name: "Sample CoAP", protocol: "coap" });
  session.coapDevice = await createCoAPDevice(page, { id: "coap-sample", modelID: coapModelID });
  await close();
  await stack.startFleet({ prefix: "sim-", token: session.apiToken, modelID, size: 5, args: ["-task-profile", "demo-rollout"] });
  const coap = await stack.startCoAPDevice(session.coapDevice);
  await coap.send("telemetry", { temperature: 21, firmware: "1.0.0" });

  fs.writeFileSync(sessionFile, JSON.stringify(session, null, 2));
  console.log(JSON.stringify(session, null, 2));
  console.log("Ready. Press Ctrl+C to stop.");
}

if (require.main === module) {
  main().catch((error) => {
    console.error(error.message);
    process.exit(1);
  });
}

module.exports = { open };
