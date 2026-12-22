const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const {chromium} = require("playwright-core");
const {setTimeout: wait} = require("node:timers/promises");
const noMail = process.env.CANTEEN_NO_EMAIL === "1";
const origin = "https://127.0.0.1:18581";
const submit = '#login [type=submit]';
const email = "test@example.invalid";

async function check(browser) {
  const page = await browser.newPage({ignoreHTTPSErrors:true});
  page.setDefaultTimeout(6000);
  for (let i=0; i<120; i++) {
    const r = await page.request.get(origin+"/api/session").catch(()=>null);
    if (r) {
      const session = await r.json();
      assert(session.event.startsWith("CanteenMailTest_"+process.argv[2]+(noMail ? "_unverified_" : "_verified_")) && !session.demo && session.emailCodes === !noMail);
      break;
    }
    if (i===119) throw Error("TLS server failed to start");
    await wait(200);
  }
  async function layout() {
    for (const width of [1280,390,320]) {
      await page.setViewportSize({width,height:800});
      assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    }
  }
  async function fill(password) {
    await page.fill("#auth-email",email);
    if (!noMail) {
      await page.click("[data-send-code]");
      await page.getByText(/Check your email/).waitFor();
      await page.fill("#auth-code",readFileSync(process.env.TEST_INBOX,"utf8"));
    }
    await page.fill("#auth-password",password);
    await page.fill("#auth-confirmPassword",password);
    await page.click(submit);
  }
  await page.goto(origin);
  await page.click('[data-view="register"]');
  await layout();
  await page.fill("#auth-fullName","Test Student");
  await page.fill("#auth-studentId","TEST");
  await fill("abcdefgh");
  await page.waitForSelector('#login[data-view="success"]');
  await page.click('[data-view="login"]');
  if (noMail) {
    assert.equal(await page.locator("[data-demo],[data-view=reset],[data-send-code]").count(),0);
    for (const route of ["email-code","reset-password"]) {
      assert.equal((await page.request.post(origin+"/api/"+route,{data:{email}})).status(),403);
    }
    assert.equal((await page.request.post(origin+"/api/login",{data:{user:"asha",password:"asha-snow26"}})).status(),401);
    await page.fill("#auth-user",email);
    await page.fill("#auth-password","abcdefgh");
  } else {
    await page.click('[data-view="reset"]');
    await page.fill("#auth-email",email);
    await page.click("[data-send-code]");
    await page.getByText(/Too many attempts/).waitFor();
    await wait(61000);
    await layout();
    await fill("changed8");
    await page.getByText(/Password changed/).waitFor();
    await page.fill("#auth-password","changed8");
  }
  await page.click(submit);
  await page.waitForSelector('[data-do="logout"]');
  assert((await page.context().cookies()).some(c=>c.secure && c.httpOnly && c.sameSite==="Strict"));
  await page.goto("https://127.0.0.1:18591");
  await page.waitForSelector("#auth-user");
  assert.equal(await page.locator("[data-demo],[data-view=register],[data-view=reset]").count(),0);
  await page.fill("#auth-user","canteen");
  await page.fill("#auth-password","canteen-snow26");
  await page.click(submit);
  await page.getByText("Check your account and password.").waitFor();
  await page.fill("#auth-password",process.env.CANTEEN_CANTEEN_PASSWORD);
  await page.click(submit);
  await page.waitForSelector('[data-do="logout"]');
  console.log("PASS HTTPS signup, secure cookie, operator login and staff isolation", noMail ? "without email" : "with simulated reset");
}
(async()=>{
 const browser=await chromium.launch({executablePath:"/usr/bin/chromium",args:["--no-sandbox"]});
 try {await check(browser);} finally {await browser.close();}
})().catch(err=>{console.error(err);process.exitCode=1});
