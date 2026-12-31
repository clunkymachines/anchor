const { spawn, execFile } = require("child_process");
const dgram = require("dgram");
const fs = require("fs");
const net = require("net");
const path = require("path");
const paths = require("./paths");

const ADMIN_EMAIL = "admin@anchor.local";
const ADMIN_PASSWORD = "e2e-admin-password";
const running = new Set();

process.on("exit", () => running.forEach((child) => child.kill("SIGKILL")));

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function waitFor(description, check, timeout = 10_000) {
  const deadline = Date.now() + timeout;
  let lastError;
  while (Date.now() < deadline) {
    try {
      const value = await check();
      if (value) return value;
    } catch (error) {
      lastError = error;
    }
    await sleep(50);
  }
  throw new Error(`Timed out waiting for ${description}${lastError ? `: ${lastError.message}` : ""}`);
}

// Ports come from a range that the system never hands out by itself, and each
// worker has its own part of it. Otherwise another process could take a port
// between this check and the start of the service.
const PORTS_PER_WORKER = 1_000;
let nextPort = 20_000 + (Number(process.env.TEST_PARALLEL_INDEX ?? 9) % 10) * PORTS_PER_WORKER + (process.pid % 100) * 8;

function canBind(port) {
  const tcp = new Promise((resolve) => {
    const server = net.createServer();
    server.on("error", () => resolve(false));
    server.listen(port, "127.0.0.1", () => server.close(() => resolve(true)));
  });
  const udp = new Promise((resolve) => {
    const socket = dgram.createSocket("udp4");
    socket.on("error", () => resolve(false));
    socket.bind(port, "127.0.0.1", () => socket.close(() => resolve(true)));
  });
  return Promise.all([tcp, udp]).then((results) => results.every(Boolean));
}

async function freePort() {
  for (;;) {
    const port = nextPort++;
    if (await canBind(port)) return port;
  }
}

function acceptsTCP(port) {
  return new Promise((resolve) => {
    const socket = net.connect(port, "127.0.0.1");
    socket.on("connect", () => { socket.destroy(); resolve(true); });
    socket.on("error", () => resolve(false));
  });
}

class Service {
  constructor(name, directory) {
    this.name = name;
    this.logPath = path.join(directory, `${name}.log`);
    this.checkedUntil = 0;
  }

  start(command, args, { cwd, env = {}, stdin = "ignore", stdout } = {}) {
    const log = fs.openSync(this.logPath, "a");
    this.child = spawn(command, args, { cwd, env: { ...cleanEnvironment(), ...env }, stdio: [stdin, stdout || log, log] });
    fs.closeSync(log);
    this.exited = new Promise((resolve) => this.child.on("close", resolve));
    this.child.on("error", (error) => fs.appendFileSync(this.logPath, `cannot start: ${error.message}\n`));
    running.add(this.child);
    this.child.on("close", () => running.delete(this.child));
    return this;
  }

  get alive() {
    return Boolean(this.child) && this.child.exitCode === null && this.child.signalCode === null;
  }

  log() {
    return fs.existsSync(this.logPath) ? fs.readFileSync(this.logPath, "utf8") : "";
  }

  waitForLog(pattern, timeout) {
    return waitFor(`${this.name} to log ${pattern}`, () => {
      const match = this.log().match(pattern);
      if (!match && !this.alive) throw new Error(`${this.name} stopped:\n${this.log().slice(-1500)}`);
      return match;
    }, timeout);
  }

  // Errors logged since the last call.
  newErrors() {
    const text = this.log();
    const fresh = text.slice(this.checkedUntil);
    this.checkedUntil = text.length;
    return fresh.split("\n").filter((line) => /level=ERROR|^panic:|^fatal error:|\bERROR\b/.test(line)).map((line) => `${this.name}: ${line}`);
  }

  async stop() {
    if (!this.alive) return;
    this.child.kill("SIGTERM");
    const stopped = await Promise.race([this.exited.then(() => true), sleep(3_000).then(() => false)]);
    if (!stopped) {
      this.child.kill("SIGKILL");
      await this.exited;
    }
  }
}

// Settings of the developer's own Anchor must not leak into the tests.
function cleanEnvironment() {
  return Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^(ANCHOR|COAP)_/.test(key) || key === "ANCHOR_GRYPE_PATH"));
}

// Stack is a private Anchor installation: database, broker, CoAP frontend and
// simulated devices, all in one directory and on free local ports.
class Stack {
  constructor(name, parent = paths.runs) {
    this.directory = path.join(parent, name);
    fs.mkdirSync(this.directory, { recursive: true });
    this.adminEmail = ADMIN_EMAIL;
    this.adminPassword = ADMIN_PASSWORD;
    this.organisationID = 1;
    this.brokerUsername = "anchor-ingest";
    this.brokerPassword = "e2e-broker-password";
    this.coapToken = "e2e-internal-bearer-token-0123456789";
    this.callbackSecret = "e2e-callback-secret-0123456789abcdef";
    this.services = [];
  }

  service(name) {
    const service = new Service(name, this.directory);
    this.services.push(service);
    return service;
  }

  async allocatePorts() {
    this.httpPort = await freePort();
    this.mqttPort = await freePort();
    this.coapControlPort = await freePort();
    this.coapPort = await freePort();
    this.url = `http://127.0.0.1:${this.httpPort}`;
    this.mqttURL = `mqtt://127.0.0.1:${this.mqttPort}`;
    this.coapControlURL = `http://127.0.0.1:${this.coapControlPort}`;
  }

  async start({ integrations = true, env } = {}) {
    await this.allocatePorts();
    this.startBroker();
    this.startCoAPFrontend();
    await this.startAnchor({ env });
    await waitFor("the broker", () => acceptsTCP(this.mqttPort));
    if (integrations) await this.connectIntegrations();
    return this;
  }

  async startAnchor({ binary = path.join(paths.bin, "anchor"), env = {} } = {}) {
    this.anchor ??= this.service("anchor");
    this.anchor.start(binary, [], {
      cwd: this.directory,
      env: {
        ANCHOR_HTTP_ADDR: `127.0.0.1:${this.httpPort}`,
        ANCHOR_DB_PATH: path.join(this.directory, "anchor.db"),
        ANCHOR_ADMIN_PASSWORD: this.adminPassword,
        ANCHOR_FOTA_DOWNLOAD_BASE_URL: this.url,
        ANCHOR_MQTT_CALLBACK_SECRET: this.callbackSecret,
        ...env,
      },
    });
    await waitFor("Anchor to answer", async () => {
      if (!this.anchor.alive) throw new Error(`Anchor stopped:\n${this.anchor.log().slice(-1500)}`);
      return (await fetch(`${this.url}/login`)).ok;
    });
  }

  startBroker() {
    const callbacks = this.callbackSecret ? `/mqtt/${this.callbackSecret}` : "/mqtt";
    const config = path.join(this.directory, "mosquitto.conf");
    fs.writeFileSync(config, [
      `listener ${this.mqttPort} 127.0.0.1`,
      "allow_anonymous false",
      `auth_plugin ${paths.goAuthPlugin}`,
      "auth_opt_backends http",
      "auth_opt_http_host 127.0.0.1",
      `auth_opt_http_port ${this.httpPort}`,
      `auth_opt_http_getuser_uri ${callbacks}/auth`,
      `auth_opt_http_superuser_uri ${callbacks}/superuser`,
      `auth_opt_http_aclcheck_uri ${callbacks}/acl`,
      "auth_opt_http_response_mode status",
      "auth_opt_http_params_mode json",
      "auth_opt_http_method POST",
      "",
    ].join("\n"));
    this.broker ??= this.service("mosquitto");
    this.broker.start("mosquitto", ["-c", config], { cwd: this.directory });
  }

  startCoAPFrontend() {
    this.coapFrontend ??= this.service("coap-frontend");
    this.coapFrontend.start(path.join(paths.bin, "coap-frontend"), [], {
      cwd: this.directory,
      env: {
        COAP_UDP_LISTEN_ADDR: `127.0.0.1:${this.coapPort}`,
        COAP_CONTROL_LISTEN_ADDR: `127.0.0.1:${this.coapControlPort}`,
        ANCHOR_INTERNAL_URL: this.url,
        COAP_INTERNAL_BEARER_TOKEN: this.coapToken,
      },
    });
  }

  // signIn returns a session cookie without using the browser.
  async signIn(email = this.adminEmail, password = this.adminPassword) {
    const response = await fetch(`${this.url}/login`, { method: "POST", redirect: "manual", body: new URLSearchParams({ email, password }) });
    const cookie = (response.headers.get("set-cookie") || "").split(";")[0];
    if (response.status !== 303 || !cookie) throw new Error(`Sign in failed with status ${response.status}`);
    return cookie;
  }

  // post submits a form as the administrator without using the browser.
  async post(route, fields) {
    this.cookie ??= await this.signIn();
    const body = fields instanceof FormData ? fields : new URLSearchParams(fields);
    const response = await fetch(this.url + route, { method: "POST", redirect: "manual", headers: { Cookie: this.cookie }, body });
    if (response.status >= 400) throw new Error(`POST ${route} returned ${response.status}: ${await response.text()}`);
    return response;
  }

  async connectIntegrations() {
    await this.post("/integrations/mqtt", { enabled: "1", broker_url: this.mqttURL, client_id: "anchor-ingest", username: this.brokerUsername, password: this.brokerPassword, qos: "1" });
    await this.post("/integrations/coap", { enabled: "1", frontend_url: this.coapControlURL, bearer_token: this.coapToken });
    await this.waitForBrokerConnection();
  }

  waitForBrokerConnection() {
    return this.anchor.waitForLog(/mqtt client subscribed/);
  }

  // runTool runs a command-line client and returns its result, even on failure.
  runTool(command, args) {
    return new Promise((resolve) => {
      execFile(command, args, { encoding: "utf8", timeout: 15_000 }, (error, stdout, stderr) => resolve({ ok: !error, stdout, stderr }));
    });
  }

  mqttPublish({ username, password, topic, payload }) {
    return this.runTool("mosquitto_pub", ["-h", "127.0.0.1", "-p", String(this.mqttPort), "-u", username, "-P", password, "-i", `pub-${username}-${Date.now()}`, "-V", "mqttv5", "-q", "1", "-D", "publish", "content-type", "application/json", "-t", topic, "-m", JSON.stringify(payload)]);
  }

  // mqttReceive waits for one message and returns its payload.
  async mqttReceive({ username, password, topic, seconds = 5 }) {
    const result = await this.runTool("mosquitto_sub", ["-h", "127.0.0.1", "-p", String(this.mqttPort), "-u", username, "-P", password, "-i", `sub-${username}-${Date.now()}`, "-V", "mqttv5", "-q", "1", "-C", "1", "-W", String(seconds), "-F", "%x", "-t", topic]);
    return { ...result, payload: Buffer.from(result.stdout.trim(), "hex") };
  }

  // startFleet runs fleet-sim, as described in SIMULATOR.md.
  async startFleet({ prefix, token, modelID, size, firmware = "1.0.0", args = [] }) {
    const fleet = this.service(`fleet-${prefix}`);
    fleet.start(path.join(paths.bin, "fleet-sim"), [
      "-anchor-url", this.url, "-api-token", token, "-mqtt-url", this.mqttURL,
      "-organisation-id", String(this.organisationID), "-model-id", String(modelID),
      "-fleet-size", String(size), "-device-prefix", prefix, "-username-prefix", prefix,
      "-secret", "e2e", "-firmware", firmware, "-telemetry-interval", "1s", ...args,
    ], { cwd: this.directory });
    await fleet.waitForLog(/fleet connected/, 15_000);
    return fleet;
  }

  // startCoAPDevice runs the scripted CoAP device and waits for its handshake.
  async startCoAPDevice({ identity, psk }) {
    const device = this.service(`coap-${identity}-${this.services.length}`);
    device.start(path.join(paths.bin, "coapdevice"), ["-addr", `127.0.0.1:${this.coapPort}`, "-identity", identity, "-psk", psk], { cwd: this.directory, stdin: "pipe", stdout: "pipe" });
    const events = [];
    let pending = "";
    device.child.stdout.on("data", (chunk) => {
      pending += chunk;
      const lines = pending.split("\n");
      pending = lines.pop();
      for (const line of lines.filter(Boolean)) {
        events.push(JSON.parse(line));
        fs.appendFileSync(device.logPath, `${line}\n`);
      }
    });
    const waitForEvent = (description, match, timeout = 8_000) => waitFor(`CoAP device ${identity}: ${description}`, () => events.find(match), timeout);
    const first = await waitForEvent("handshake result", () => true);
    return {
      connected: first.event === "connected",
      error: first.message,
      events,
      waitForEvent,
      stop: () => device.stop(),
      async send(command, argument) {
        const from = events.length;
        device.child.stdin.write(`${command}${argument ? ` ${JSON.stringify(argument)}` : ""}\n`);
        return waitFor(`CoAP device ${identity}: ${command}`, () => events.slice(from).find((e) => e.event === "result" && e.command === command), 8_000);
      },
    };
  }

  newErrors() {
    const stopped = [this.anchor, this.broker, this.coapFrontend].filter((service) => service?.child && !service.alive && !service.stopExpected).map((service) => `${service.name} stopped unexpectedly`);
    return [...stopped, ...[this.anchor, this.coapFrontend].filter(Boolean).flatMap((service) => service.newErrors())];
  }

  async stopService(service) {
    service.stopExpected = true;
    await service.stop();
  }

  async stop() {
    await Promise.all(this.services.map((service) => service.stop()));
  }
}

module.exports = { Stack, waitFor };
