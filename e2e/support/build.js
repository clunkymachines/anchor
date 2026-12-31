const { execFile, execFileSync } = require("child_process");
const fs = require("fs");
const path = require("path");
const { promisify } = require("util");
const paths = require("./paths");

const run = promisify(execFile);
const git = (...args) => execFileSync("git", args, { cwd: paths.repo, encoding: "utf8" }).trim();

// Stops before the first test when something is missing: a skipped scenario
// must never look like a validated one.
function checkTools() {
  const missing = ["go", "git", "tar", "mosquitto", "mosquitto_pub", "mosquitto_sub", "grype"].filter((tool) => {
    return !(process.env.PATH || "").split(path.delimiter).some((dir) => fs.existsSync(path.join(dir, tool)));
  });
  if (!fs.existsSync(paths.goAuthPlugin)) {
    missing.push(`mosquitto-go-auth plugin at ${paths.goAuthPlugin} (set ANCHOR_E2E_GO_AUTH)`);
  }
  if (missing.length > 0) {
    throw new Error(`End-to-end tests need: ${missing.join(", ")}`);
  }
}

// Same flags as the release workflow, so the tests run what users download.
function build(directory, output, target, version) {
  const ldflags = `-s -w -X anchor/internal/buildinfo.Version=${version}`;
  return run("go", ["build", "-trimpath", "-ldflags", ldflags, "-o", output, target], {
    cwd: directory,
    env: { ...process.env, CGO_ENABLED: "0" },
  });
}

async function buildCurrent() {
  fs.mkdirSync(paths.bin, { recursive: true });
  const version = git("describe", "--tags", "--always", "--dirty");
  await Promise.all([
    build(paths.repo, path.join(paths.bin, "anchor"), ".", version),
    build(paths.repo, path.join(paths.bin, "coap-frontend"), "./cmd/coap-frontend", version),
    build(paths.repo, path.join(paths.bin, "fleet-sim"), "./cmd/fleet-sim", version),
    build(paths.repo, path.join(paths.bin, "coapdevice"), "./e2e/coapdevice", version),
  ]);
  return version;
}

module.exports = { run, git, checkTools, build, buildCurrent };
