const fs = require("fs");
const path = require("path");
const { run, git, checkTools, build, buildCurrent } = require("./build");
const paths = require("./paths");

// Builds the release that users upgrade from, once per tag.
async function buildPreviousRelease() {
  const tag = process.env.ANCHOR_E2E_UPGRADE_FROM || git("describe", "--tags", "--abbrev=0", "HEAD^");
  const binary = path.join(paths.previousRelease, tag, "anchor");
  if (!fs.existsSync(binary)) {
    const source = path.join(paths.previousRelease, tag, "source");
    fs.mkdirSync(source, { recursive: true });
    const archive = path.join(paths.previousRelease, tag, "source.tar");
    git("archive", "--output", archive, tag);
    await run("tar", ["-xf", archive, "-C", source]);
    await build(source, binary, ".", tag);
  }
  return { tag, binary };
}

// Refreshes the vulnerability database here, so that a download does not look
// like a slow scan. Working offline is fine while the current one is valid.
async function updateVulnerabilities() {
  await run("grype", ["db", "update"]).catch(() => {});
  await run("grype", ["db", "status"]).catch((error) => {
    throw new Error(`grype has no valid vulnerability database: ${error.stdout || error.message}`);
  });
}

module.exports = async () => {
  checkTools();
  for (const directory of [paths.runs, paths.screens]) {
    fs.rmSync(directory, { recursive: true, force: true });
    fs.mkdirSync(directory, { recursive: true });
  }

  const [version, previous] = await Promise.all([buildCurrent(), buildPreviousRelease(), updateVulnerabilities()]);
  process.env.ANCHOR_E2E_PREVIOUS_TAG = previous.tag;
  process.env.ANCHOR_E2E_PREVIOUS_BINARY = previous.binary;
  fs.writeFileSync(
    path.join(paths.output, "run.json"),
    JSON.stringify({ version, commit: git("rev-parse", "HEAD"), upgradeFrom: previous.tag, startedAt: new Date().toISOString() }, null, 2),
  );
  console.log(`Testing Anchor ${version}, upgrade from ${previous.tag}`);
};
