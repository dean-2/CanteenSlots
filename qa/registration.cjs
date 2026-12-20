const assert = require("node:assert/strict");
const { randomUUID } = require("node:crypto");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { setTimeout: delay } = require("node:timers/promises");
const { chromium } = require("playwright-core");
const { CANTEEN_REHEARSAL: id, CANTEEN_DATE: date } = process.env;
assert.match(id || "", /^[a-f0-9]{32}$/);
const origin = "http://127.0.0.1:18481";
const staff = "http://127.0.0.1:18491";
const account = {fullName: "Test Student", email: id+"@example.invalid",
  studentId: id, password: randomUUID()};
let server;

async function start(day) {
  server = spawn(process.argv[2], [], { cwd: require("node:path").dirname(process.argv[2]),
    env: {...process.env, CANTEEN_DATE: day}, stdio: "ignore" });
  for (let i = 0; i < 160; i++) {
    assert.equal(server.exitCode, null, "Server failed during startup");
    const res = await fetch(origin+"/api/session").catch(() => null);
    if (res) {
      const session = await res.json();
      assert(session.demo && session.registration && session.event === "CanteenRehearsalV2_"+id+"_"+day);
      return;
    }
    await delay(200);
  }
  throw Error("Startup timed out");
}
async function stop() {
  if (server && server.exitCode === null && !server.signalCode) {
    const exit = once(server, "exit");
    server.kill();
    await exit;
  }
}
async function layout(page) {
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({width, height: 844});
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
      "Horizontal overflow at "+width);
  }
  await page.setViewportSize({width: 390, height: 844});
}
const submit = '#login button[type=submit]';
async function login(page) {
  await page.goto(origin);
  await page.fill("#auth-user", account.email.toUpperCase());
  await page.fill("#auth-password", account.password);
  await page.click(submit);
  await page.waitForSelector('[data-do="logout"]');
}
async function check(browser) {
  await start(date);
  const page = await browser.newPage();
  page.setDefaultTimeout(10000);
  await page.goto(origin);
  await page.waitForSelector('[data-view="register"]');
  await layout(page);
  await page.locator('[data-view="register"]').press("Enter");
  const focused = selector => page.locator(selector).evaluate(el => el === document.activeElement);
  assert(await focused("#login h2"));
  await page.keyboard.press("Tab");
  assert(await focused("#auth-fullName"));
  await layout(page);
  for (const [key,value] of Object.entries(account)) await page.fill("#auth-"+key, value);
  await page.fill("#auth-confirmPassword", "mismatch");
  await page.click(submit);
  await page.waitForSelector('#auth-confirmPassword[aria-invalid=true]');
  assert(await focused("#auth-confirmPassword"));
  assert.equal(await page.getAttribute("#auth-confirmPassword", "aria-describedby"),
    "auth-confirmPassword-error");
  await page.fill("#auth-confirmPassword", account.password);
  await page.route("**/api/register", route => route.fulfill({
    status: 429, headers: {"Retry-After": "17"}, json: {error: "RATE_LIMITED"}
  }), {times: 1});
  await page.click(submit);
  await page.getByText("Too many attempts. Try again in 17 seconds.").waitFor();
  assert.equal(await page.inputValue("#auth-email"), account.email);
  await layout(page);
  console.log("PASS throttled registration preserves the form and shows the retry time");
  await page.click(submit);
  await page.waitForSelector('#login[data-view="success"]');
  await layout(page);
  assert(await focused("#login h2"));
  await page.keyboard.press("Tab");
  await page.keyboard.press("Enter");
  await page.waitForSelector("#auth-user");
  console.log("PASS student sign-in, registration, validation, confirmation layouts and return");
  const operator = await browser.newPage();
  operator.setDefaultTimeout(10000);
  await operator.goto(staff);
  await operator.waitForSelector("#auth-user");
  assert.equal(await operator.locator('[data-view="register"]').count(), 0);
  await layout(operator);
  for (const [url,path,data,status] of [
    [staff,"register",account,403],[staff,"login",{user:account.email,password:account.password},401],
    [origin,"register",{...account,email:"other@example.invalid"},409],
    [origin,"register",{...account,studentId:"other"},409]]) {
    const res = await operator.request.post(url+"/api/"+path,{data, headers:{Origin:url}});
    assert.equal(res.status(),status,path+" status");
  }
  console.log("PASS duplicate email and roll, staff signup and student access to staff denied");
  const interrupted = await browser.newPage();
  interrupted.setDefaultTimeout(10000);
  await interrupted.goto(origin);
  await interrupted.click('[data-view="register"]');
  const second = {...account, email: "second@example.invalid", studentId: "second",
    confirmPassword: account.password};
  for (const [key,value] of Object.entries(second)) await interrupted.fill("#auth-"+key, value);
  await interrupted.route("**/api/register", async route => {
    const response = await route.fetch();
    assert.equal(response.status(), 201);
    await route.abort();
  });
  await interrupted.click(submit);
  await interrupted.getByText(/try signing in before registering again/i).waitFor();
  await interrupted.click('[data-view="login"]');
  await interrupted.fill("#auth-user", second.email);
  await interrupted.fill("#auth-password", second.password);
  await interrupted.click(submit);
  await interrupted.waitForSelector('[data-do="logout"]');
  console.log("PASS lost registration response recovered by signing in");
  await login(page);
  await page.click('[data-do="choose:steamed-momos"]');
  await page.locator('[data-do^="book:"]').first().click();
  const code = await page.innerText(".code");
  const otherBoard = await (await interrupted.request.get(origin+"/api/board")).json();
  assert.equal(otherBoard.orders.length, 0);
  // A shared device should not keep the last student's pickup alert after logout.
  await interrupted.context().grantPermissions(["notifications"], {origin});
  await interrupted.evaluate(async () => {
    const registration = await navigator.serviceWorker.ready;
    await registration.showNotification("Test pickup", {tag: "pickup:test"});
  });
  const pickupCount = () => interrupted.evaluate(async () =>
    (await (await navigator.serviceWorker.ready).getNotifications({tag: "pickup:test"})).length);
  assert.equal(await pickupCount(), 1);
  await interrupted.click('[data-do="logout"]');
  await interrupted.waitForSelector("#auth-user");
  assert.equal(await pickupCount(), 0, "Previous student's alert survived sign-out");
  console.log("PASS sign-out clears displayed pickup notification");
  await interrupted.close();
  console.log("PASS separate registered student cannot see the ticket");
  const storage = await page.evaluate(() => JSON.stringify([localStorage,sessionStorage]));
  assert(!Object.values(account).some(value=>storage.includes(value)));
  await page.close();
  await stop();
  await start(date);
  const returning = await browser.newPage();
  returning.setDefaultTimeout(10000);
  await login(returning);
  assert((await returning.innerText(".code")) === code, "Ticket changed after restart");
  await operator.reload();
  await operator.click(".demo summary");
  await operator.fill("#auth-user", "canteen");
  await operator.fill("#auth-password", (await operator.innerText('[data-demo=canteen]')).split(": ")[1]);
  await operator.click(submit);
  await operator.waitForSelector('[data-do^="ready:"]');
  const board = await (await operator.request.get(staff+"/api/board")).text();
  assert(![...Object.values(account),code].some(value=>board.includes(value)), "Private data in staff board");
  await operator.click('[data-do^="ready:"]');
  await operator.waitForSelector('[data-do^="ready:"]',{state:"detached"});
  await operator.setViewportSize({width:375,height:812});
  assert.equal(await operator.locator("#lookup input").count(),1);
  await operator.fill("#code",code.toLowerCase());
  await operator.press("#code","Enter");
  const desk = operator.locator(".desk");
  await desk.getByText(account.fullName,{exact:true}).waitFor();
  assert.match(await desk.innerText(),/Steamed Momos/i);
  assert(await operator.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await operator.fill("#code","BAD");
  assert.equal(await operator.locator('[data-do^="collect:"]').count(),0);
  await operator.press("#code","Enter");
  await desk.getByText(/8-character/).waitFor();
  await operator.fill("#code",code);
  await operator.click("#lookup button");
  await operator.click('[data-do^="collect:"]');
  await returning.waitForSelector('[data-do="choose:steamed-momos"]');
  await returning.waitForSelector("#pickup-update.collected");
  assert.match(await returning.textContent("#pickup-update"), /Order collected/);
  await returning.click('[data-do="history"]');
  assert.equal(await returning.locator("#pickup-update.collected").count(), 0);
  // The live status and empty history also contain the word "collected".
  const entry = returning.locator("#board article.stack").filter({hasText: /steamed momos/i});
  await entry.getByText("Collected", {exact: true}).waitFor();
  assert.equal(await entry.count(), 1);
  console.log("PASS restarted account and ticket, private staff board, pickup and history");
  await returning.close();
  await operator.close();
  await stop();
  const next = new Date(Date.UTC(+date.slice(0,4), +date.slice(4,6)-1, +date.slice(6)+1));
  await start(next.toISOString().slice(0,10).replaceAll("-",""));
  const tomorrow = await browser.newPage();
  await login(tomorrow);
  await tomorrow.waitForSelector('[data-do="choose:steamed-momos"]');
  console.log("PASS same account signs in on next service date");
}
(async () => {
  const browser = await chromium.launch({executablePath:"/usr/bin/chromium", chromiumSandbox:true});
  try { await check(browser); } finally { await stop(); await browser.close(); }
})().catch(error => { console.error(error.message.split("\n")[0]); process.exitCode=1; });
