const { test, expect } = require("../support/test");
const { signIn } = require("../support/anchor");

test.describe("Integrations", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("INT-1 the administrator connects the broker and sees its real state", async ({ page, newStack }) => {
    const stack = newStack("integrations");
    await stack.start({ integrations: false });
    await signIn(page, stack.adminEmail, stack.adminPassword, stack.url);
    await page.getByRole("link", { name: "Integrations" }).click();

    const form = page.locator("form[action='/integrations/mqtt']");
    const state = page.locator("#mqtt-integration-status .status-pill");
    const save = async (brokerURL) => {
      await form.locator("[name=broker_url]").fill(brokerURL);
      await form.locator("[name=username]").fill(stack.brokerUsername);
      await form.locator("[name=password]").fill(stack.brokerPassword);
      await form.getByRole("button", { name: "Save configuration" }).click();
    };
    await expect(state).toHaveText("Disabled");

    await form.locator(".switch-field").click();
    await save("mqtt://127.0.0.1:1");
    await expect(state, "an unreachable broker is reported").toHaveText("Connection failed", { timeout: 15_000 });
    await expect(page.locator("#mqtt-integration-status .integration-status-reason")).toContainText(/refused/i);

    await save(stack.mqttURL);
    await expect(state).toHaveText("Connected", { timeout: 15_000 });

    await stack.stopService(stack.broker);
    await expect(state, "a lost broker is reported without a reload").toHaveText(/Reconnecting|Connection failed/, { timeout: 15_000 });
    stack.startBroker();
    await expect(state, "the connection comes back by itself").toHaveText("Connected", { timeout: 20_000 });
  });

  test("INT-2 the administrator connects the CoAP frontend and sees its health", async ({ page, newStack }) => {
    const stack = newStack("coap-integration");
    await stack.start({ integrations: false });
    await signIn(page, stack.adminEmail, stack.adminPassword, stack.url);
    await page.goto(`${stack.url}/integrations`);

    const form = page.locator("form[action='/integrations/coap']");
    const state = page.locator("#coap-integration-status .status-pill");
    await form.locator(".switch-field").click();
    await form.locator("[name=frontend_url]").fill(stack.coapControlURL);
    await form.locator("[name=bearer_token]").fill("a-wrong-token-that-the-frontend-refuses");
    await form.getByRole("button", { name: "Save configuration" }).click();
    await expect(state, "a wrong token is reported").toHaveText("Unreachable");

    await form.locator("[name=bearer_token]").fill(stack.coapToken);
    await form.getByRole("button", { name: "Save configuration" }).click();
    await expect(state).toHaveText("Healthy");

    await stack.stopService(stack.coapFrontend);
    await expect(state, "a stopped frontend is reported without a reload").toHaveText("Unreachable", { timeout: 15_000 });
  });
});
