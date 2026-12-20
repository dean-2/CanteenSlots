const assert = require("node:assert/strict");
const { chromium } = require("playwright-core");
const { CANTEEN_REHEARSAL: id, CANTEEN_DATE: date } = process.env;
assert.match(id || "", /^[a-f0-9]{32}$/);

async function login(browser, port, width, user) {
  const context = await browser.newContext({ viewport: { width, height: 844 } });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  const origin = "http://127.0.0.1:" + port;
  const session = await (await page.request.get(origin + "/api/session")).json();
  assert(session.demo && session.event === "CanteenRehearsalV2_" + id + "_" + date);
  await page.goto(origin);
  await signIn(page, user);
  return page;
}

async function signIn(page, user) {
  await page.waitForSelector("#login:visible");
  await page.click("#login .demo summary");
  const hint = page.locator(user ? `[data-demo="${user}"]` : "[data-demo]").first();
  await page.fill("#login [name=user]", await hint.getAttribute("data-demo"));
  await page.fill("#login [name=password]", (await hint.innerText()).split(": ")[1]);
  await page.click('#login button[type="submit"]');
  await page.waitForSelector("#board button, #status button");
}

async function accountSwitch(browser) {
  const page = await login(browser, 18281, 390, "dev");
  const other = await page.context().newPage();
  await other.goto(page.url());
  await other.waitForSelector("#board button");
  const attempts = [];
  await page.route("**/api/bookings", route => {
    attempts.push(route.request().postData());
    return attempts.length === 1 ? route.abort() : route.continue();
  });
  await page.click('[data-do="choose:steamed-momos"]');
  await page.locator('[data-do^="book:"]').last().click();
  const retry = "#status button:enabled";
  await page.waitForSelector(retry);
  await other.click('[data-do="logout"]');
  await signIn(other, "asha");
  const response = page.waitForResponse(r => r.url().endsWith("/api/bookings"));
  await page.click(retry);
  const rejected = await response;
  assert.equal(rejected.status(), 409);
  await page.waitForSelector('[data-do="choose:steamed-momos"]');
  const board = await (await page.request.get(page.url()+"api/board")).json();
  assert.equal(board.user, "asha");
  assert.equal(board.orders.length, 0);
  assert.equal(board.slots.find(s => s.slotId.endsWith("-1245")).remaining, 3);
  const menu = await (await page.request.get(page.url()+"api/menu")).json();
  assert.equal(menu.items.find(i => i.itemId === "steamed-momos").remaining, 20);
  await other.close();
  await page.click('[data-do="logout"]');
  await signIn(page, "dev");
  await page.click(retry);
  await page.waitForSelector(".code");
  assert.equal(attempts.length, 3);
  assert(attempts.every(body => body === attempts[0]), "Lost original pending request");
  await page.context().close();
  console.log("PASS stale account rejected without consuming stock, original owner recovered");
}

async function check(browser) {
  const staff = await login(browser, 18291, 1280);
  const student = await login(browser, 18281, 360);
  const retry = "#status button";
  await staff.context().setOffline(true);
  await staff.waitForSelector(retry);
  await staff.click('[data-do="logout"]');
  await staff.waitForFunction(() => /sign out|sign-out|signed in/i.test(document.querySelector("#status").textContent));
  await staff.context().setOffline(false);
  await staff.click(retry);
  await staff.waitForSelector("#board:not([inert]) #connection");
  console.log("PASS offline sign-out retains recovery");

  await student.route("**/api/board", async route => {
    await new Promise(resolve => setTimeout(resolve, 5100));
    await route.continue();
  });
  await student.reload();
  await student.waitForSelector('[data-do="choose:masala-noodles"]');
  await student.unroute("**/api/board");
  console.log("PASS successful response slower than polling interval");

  const second = await student.context().newPage();
  await second.goto(student.url());
  await second.click('[data-do="choose:steamed-momos"]');
  const attempts = [];
  await student.context().route("**/api/bookings", async route => {
    attempts.push(route.request().postData());
    if (attempts.length === 1) return route.abort();
    if (attempts.length === 2) {
      const committed = await route.fetch();
      assert.equal(committed.status(), 201);
      return route.abort();
    }
    return route.continue();
  });
  await student.click('[data-do="choose:masala-noodles"]');
  await student.locator('[data-do^="book:"]').first().click();
  await student.waitForSelector(retry + ":enabled");
  assert(await student.locator(retry).evaluate(b => b === document.activeElement));
  console.log("PASS interrupted booking focuses Retry");

  await second.waitForFunction(() => /noodles/i.test(document.querySelector("#status").textContent));
  assert.equal(await second.locator('#board:not([inert]) [data-do^="book:"]').count(), 0);
  console.log("PASS another tab cannot submit a different selection");

  await student.route("**/api/board", route => route.abort());
  await student.reload();
  await student.waitForSelector(retry);
  await student.unroute("**/api/board");
  await student.click(retry);
  await student.waitForFunction(() => /noodles/i.test(document.querySelector("#status").textContent));
  assert.equal(attempts.length, 1);
  assert.equal(await student.locator('#board:not([inert]) [data-do^="choose:"]').count(), 0);
  await student.click(retry);
  await student.waitForSelector(retry + ":enabled");
  await student.click(retry);
  await student.waitForSelector(".code");
  await second.waitForSelector(".code");
  assert.equal(attempts.length, 3);
  assert(attempts.every(body => body === attempts[0]), "Changed booking replay payload");
  assert((await student.innerText(".code")) === (await second.innerText(".code")), "Ticket mismatch");
  console.log("PASS dropped response and identical retry across tabs");
  const board = await student.evaluate(async () => (await fetch("/api/board")).json());
  assert.equal(board.orders.length, 1);
  assert.equal(board.orders[0].ItemID, "masala-noodles");
  assert.equal(board.slots.find(slot => slot.slotId === board.orders[0].Slot).remaining, 0);
  const menu = await student.evaluate(async () => (await fetch("/api/menu")).json());
  assert.equal(menu.items.find(item => item.itemId === "masala-noodles").remaining, 19);
  console.log("PASS pending intent recovered before new dish selection");

  // Set permission only in this disposable Chromium context.
  await student.context().grantPermissions([], { origin: new URL(student.url()).origin });
  assert.equal(await student.evaluate(() => Notification.permission), "denied");
  let subscriptions = 0;
  student.on("request", request => {
    if (new URL(request.url()).pathname === "/api/alerts") subscriptions++;
  });
  await student.click('[data-do="alert"]');
  await student.getByText("Notifications are off.", { exact: false }).waitFor();
  await staff.click('[data-do="tab:Controls"]');
  await staff.locator('[id^="delay"]').first().fill("10");
  await staff.locator('[data-do^="delay:"]').first().click();
  await student.getByText("Delayed by 10 min").waitFor();
  assert.match(await student.textContent("#pickup-update"), /Updated pickup time.*12:40/);
  await staff.click('[data-do="tab:Orders"]');
  await staff.locator('[data-do^="ready:asha."]').click();
  await student.getByText("Ready for pickup", {exact: true}).waitFor();
  assert.match(await student.textContent("#pickup-update"), /ready for pickup/);
  assert.equal(subscriptions, 0);
  assert((await student.innerText(".code")) === board.orders[0].Code, "Ticket changed");
  console.log("PASS denied notifications preserve live delay, ready status and ticket");
}

(async () => {
  const browser = await chromium.launch({executablePath: "/usr/bin/chromium", chromiumSandbox: true});
  try { await accountSwitch(browser); await check(browser); } finally { await browser.close(); }
})().catch(error => { console.error(error.message); process.exitCode = 1; });
