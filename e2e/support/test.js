const base = require("@playwright/test");
const fs = require("fs");
const { Stack } = require("./stack");

let stacks = 0;

// Collects what a user would notice in any page: script errors and server
// errors. Refusals (4xx) are normal answers, each scenario checks its own.
function watch(context, problems) {
  context.on("weberror", (error) => problems.push(`script error: ${error.error().message}`));
  context.on("response", (response) => {
    if (response.status() >= 500) problems.push(`${response.status()} ${response.request().method()} ${response.url()}`);
  });
}

const test = base.test.extend({
  // One Anchor per worker, with both integrations connected.
  stack: [
    async ({}, use, workerInfo) => {
      const stack = new Stack(`worker-${workerInfo.workerIndex}`);
      try {
        await stack.start();
        stack.cookie = await stack.signIn();
        await use(stack);
      } finally {
        await stack.stop();
      }
    },
    { scope: "worker" },
  ],

  // A separate Anchor for scenarios about installation and upgrades.
  newStack: async ({}, use, testInfo) => {
    const created = [];
    await use((name) => {
      const stack = new Stack(`${name}-${testInfo.workerIndex}-${stacks++}`);
      created.push(stack);
      return stack;
    });
    await Promise.all(created.map((stack) => stack.stop()));
    if (testInfo.status !== testInfo.expectedStatus) await attachLogs(created, testInfo);
  },

  baseURL: async ({ stack }, use) => use(stack.url),

  // Pages start signed in as the administrator.
  storageState: async ({ stack }, use) => {
    const [name, value] = stack.cookie.split("=");
    await use({ cookies: [{ name, value, domain: "127.0.0.1", path: "/", expires: -1, httpOnly: true, secure: false, sameSite: "Lax" }], origins: [] });
  },

  problems: async ({}, use) => use([]),

  context: async ({ context, problems }, use) => {
    watch(context, problems);
    await use(context);
  },

  // A second browser, signed out, for another person.
  newVisitor: async ({ browser, stack, problems }, use) => {
    const contexts = [];
    await use(async () => {
      const context = await browser.newContext({ baseURL: stack.url, storageState: { cookies: [], origins: [] }, viewport: { width: 1400, height: 900 } });
      context.setDefaultTimeout(8_000);
      watch(context, problems);
      contexts.push(context);
      return context.newPage();
    });
    await Promise.all(contexts.map((context) => context.close()));
  },

  // Fails a scenario that looks fine but left errors behind.
  noHiddenErrors: [
    async ({ stack, problems }, use, testInfo) => {
      stack.newErrors();
      await use();
      if (testInfo.status !== testInfo.expectedStatus) await attachLogs([stack], testInfo);
      base.expect.soft([...problems, ...stack.newErrors()], "errors in the browser or in the logs").toEqual([]);
    },
    { auto: true },
  ],
});

async function attachLogs(stacksToAttach, testInfo) {
  for (const stack of stacksToAttach) {
    for (const service of stack.services) {
      if (fs.existsSync(service.logPath)) await testInfo.attach(`${service.name}.log`, { path: service.logPath, contentType: "text/plain" });
    }
  }
}

module.exports = { test, expect: base.expect };
