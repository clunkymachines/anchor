const path = require("path");

const repo = path.resolve(__dirname, "../..");
const output = path.join(repo, "build/e2e");

module.exports = {
  repo,
  output,
  bin: path.join(output, "bin"),
  runs: path.join(output, "runs"),
  screens: path.join(output, "screens"),
  previousRelease: path.join(output, "previous-release"),
  goAuthPlugin: process.env.ANCHOR_E2E_GO_AUTH || path.resolve(repo, "../mosquitto-go-auth/go-auth.so"),
};
