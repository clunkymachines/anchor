const { test, expect } = require("../support/test");
const { signIn } = require("../support/anchor");

test.describe("First start", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("START-1 a new administrator signs in, and only with the right password", async ({ page, newStack }) => {
    const stack = newStack("start");
    await stack.start({ integrations: false });

    await page.goto(`${stack.url}/devices`);
    await expect(page, "a visitor is sent to the sign-in page").toHaveURL(/\/login/);

    await signIn(page, stack.adminEmail, "not-the-password", stack.url);
    await expect(page).toHaveURL(/\/login/);
    await expect(page.locator(".form-error")).toBeVisible();

    await signIn(page, stack.adminEmail, stack.adminPassword, stack.url);
    await expect(page.getByRole("heading", { name: "Devices", level: 1 })).toBeVisible();
    await expect(page.getByText("No devices registered yet.")).toBeVisible();

    await page.getByRole("button", { name: "Sign out" }).click();
    await expect(page).toHaveURL(/\/login/);
    await page.goto(`${stack.url}/devices`);
    await expect(page, "signing out ends the session").toHaveURL(/\/login/);
    expect(stack.newErrors()).toEqual([]);
  });

  test("START-2 without a configured password, the log gives one that works once changed", async ({ page, newStack }) => {
    const stack = newStack("generated-password");
    await stack.start({ integrations: false, env: { ANCHOR_ADMIN_PASSWORD: "" } });
    const [, generated] = stack.anchor.log().match(/generated password.* password=(\S+)/);

    await signIn(page, stack.adminEmail, generated, stack.url);
    await expect(page.getByRole("heading", { name: "Devices", level: 1 })).toBeVisible();

    await page.goto(`${stack.url}/settings`);
    const form = page.locator("form[action='/settings/password']");
    const fields = form.locator("input[type=password]");
    const count = await fields.count();
    await fields.nth(0).fill(generated);
    for (let i = 1; i < count; i++) await fields.nth(i).fill("a-better-password");
    await form.locator("button[type=submit]").click();
    await expect(page.locator(".form-success")).toBeVisible();

    await page.getByRole("button", { name: "Sign out" }).click();
    await signIn(page, stack.adminEmail, generated, stack.url);
    await expect(page, "the old password is refused").toHaveURL(/\/login/);
    await signIn(page, stack.adminEmail, "a-better-password", stack.url);
    await expect(page.getByRole("heading", { name: "Devices", level: 1 })).toBeVisible();
  });
});
