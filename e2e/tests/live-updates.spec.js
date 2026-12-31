const { test, expect } = require("../support/test");
const { unique, createModel, createAPIToken, openDevice, twin } = require("../support/anchor");

async function createDevice(page, request) {
  const modelID = await createModel(page, { name: unique("live-model"), protocol: "api" });
  const headers = { Authorization: `Bearer ${await createAPIToken(page, unique("live-token"))}` };
  const id = unique("live");
  await request.put(`/api/v1/devices/${id}`, { headers, data: { device_model_id: modelID } });
  return { id, checkIn: async (data) => (await request.post(`/api/v1/devices/${id}/check-in`, { headers, data })).json() };
}

const startTask = (stack, id) => stack.post(`/devices/${id}/tasks`, { organisation_id: "1", task_type: "read", read_paths: "battery", ttl_days: "7" });

const taskStatus = (page, task) => page.locator("#device-tasks tbody tr", { has: page.locator(`td:first-child:text-is("${task.id}")`) }).locator(".status-pill");

test("LIVE-1 an open page shows the last status when updates follow each other closely", async ({ page, stack, request }) => {
  const { id, checkIn } = await createDevice(page, request);
  const stale = [];
  for (const gap of [0, 10, 20, 40, 80]) {
    await startTask(stack, id);
    const { task } = await checkIn({});
    const listening = page.waitForResponse((response) => response.url().includes(`/devices/${id}/events`));
    await openDevice(page, id);
    await listening;
    const status = taskStatus(page, task);
    await expect(status).toHaveText("Pending");

    await checkIn({ task_status: { task: task.id, status: "in_progress" } });
    await page.waitForTimeout(gap);
    await checkIn({ task_status: { task: task.id, status: "success" } });
    await expect(status).toHaveText("Success", { timeout: 2_000 }).catch(async () => stale.push(`${gap} ms apart: still "${await status.innerText()}" after 2 s`));
  }
  expect(stale, "statuses that stay wrong until the page is reloaded").toEqual([]);
});

test("LIVE-2 a page catches up with a change made while it was loading", async ({ page, stack, request }) => {
  const { id, checkIn } = await createDevice(page, request);
  await startTask(stack, id);
  const { task } = await checkIn({});
  // The task ends once the page is rendered, just before it listens to updates.
  await page.route(`**/devices/${id}/events?*`, async (route) => {
    await checkIn({ task_status: { task: task.id, status: "success" } });
    await route.continue();
  });
  await openDevice(page, id);
  await expect(taskStatus(page, task), "the status without a reload").toHaveText("Success", { timeout: 3_000 });
});

test("LIVE-3 an open page shows the last value when messages follow each other closely", async ({ page, request }) => {
  const { id, checkIn } = await createDevice(page, request);
  const listening = page.waitForResponse((response) => response.url().includes(`/devices/${id}/events`));
  await openDevice(page, id);
  await listening;

  const stale = [];
  let value = 0;
  for (const gap of [0, 10, 20, 40, 80]) {
    await checkIn({ data: { counter: ++value } });
    await page.waitForTimeout(gap);
    await checkIn({ data: { counter: ++value } });
    await expect(twin(page, "counter")).toHaveText(String(value), { timeout: 2_000 }).catch(async () => stale.push(`${gap} ms apart: still ${await twin(page, "counter").innerText()} instead of ${value} after 2 s`));
  }
  expect(stale, "values that stay wrong until the next message").toEqual([]);
});

test("LIVE-4 an update leaves open what the operator is using", async ({ page, stack, request }) => {
  const { id, checkIn } = await createDevice(page, request);
  await openDevice(page, id);
  await page.getByRole("tab", { name: "Recent events" }).click();
  await page.locator("summary", { hasText: "Launch task" }).click();
  const menu = page.getByRole("link", { name: "FOTA" });
  await expect(menu).toBeVisible();

  await startTask(stack, id);
  await checkIn({ data: { note: "arrived while the menu was open" } });
  await expect(page.locator("#device-tasks .status-pill")).toHaveText("Pending");
  await expect(page.locator("#telemetry-events-panel")).toContainText("arrived while the menu was open");
  await expect(menu, "the menu stays open").toBeVisible();
  await expect(page.locator("#telemetry-events-panel"), "the tab stays selected").toBeVisible();
  await menu.click();
  await expect(page.getByRole("heading", { name: "Launch FOTA task" })).toBeVisible();
});
