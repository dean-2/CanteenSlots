// No network. Serve the working tree with synthetic responses in Chromium.
const {chromium} = require("playwright-core");
const assert = require("node:assert/strict");
const {join} = require("node:path");
async function audit(browser) {
  const page = await browser.newPage({viewport:{width:320,height:568}, timezoneId:"America/New_York",serviceWorkers:"block"});
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on("pageerror", e => errors.push(e.message));
  const session = {registration:true, demo:false, sharedOrigin:true};
  const dish = {itemId:"noodles",itemVersion:1,revision:1,accepted:0,limit:20,archived:false,remaining:20,manualAvailable:true,available:true,name:"Noodles",description:"Hot",pricePaise:5000,dietaryLabel:"Veg"};
  const slot = {slotId:"20261220-1945",startsAt:Date.parse("2026-12-20T14:15Z")/1000,remaining:3,open:true,Capacity:3,Revision:1,Delay:0};
  slot.endsAt = slot.startsAt + 900;
  const board = {rolling:true,now:slot.startsAt-1,serviceDate:"20261220",slots:[slot],upcoming:[slot.slotId],orders:[],events:[]};
  let fail=false, slow=true, abort=false, posted, action, requestedPage, after;
  await page.route("**/*",async r=>{
    const path=new URL(r.request().url()).pathname;
    if (path==="/" || path==="/app.js") return r.fulfill({path:join(__dirname,"../web",path==="/"?"index.html":"app.js")});
    if(path==="/api/session"){
      if(abort)return r.abort();
      if(slow)await new Promise(done=>setTimeout(done,1500));
      return r.fulfill({json:session});
    }
    if(path==="/api/board") {
      after=r.request().headers()["x-canteen-after"];
      requestedPage=r.request().headers()["x-canteen-page"];
      return r.fulfill({status:fail?500:200,json:board});
    }
    if(path==="/api/action"){
      action=r.request().postDataJSON();
      board.orders=[];
      return r.fulfill({json:true});
    }
    if(path==="/api/menu")return r.fulfill({json:{serviceDate:board.serviceDate,items:[dish]}});
    if(path==="/api/menu/noodles"){
      posted=r.request().postDataJSON();
      return r.fulfill({status:409,json:{error:"STALE_REVISION"}});
    }
    return r.abort();
  });
  const click = name => page.click('[data-do="'+name+'"]');
  const refresh = () => page.evaluate(()=>refresh());
  await page.goto("https://audit.invalid/");
  await page.getByText("Loading Canteen Slots…").waitFor();
  await page.waitForSelector("#auth-user");
  slow=false;
  await page.click("#login [type=submit]");
  await page.getByText("Enter your college email.").waitFor();
  await page.click("button[data-view=register]");
  await page.click("#login [type=submit]");
  await page.getByText("Confirm your password.",{exact:true}).waitFor();
  assert.match(await page.getAttribute("#auth-password","aria-describedby"),/password-help/);
  await page.evaluate(()=>document.documentElement.style.zoom="2");
  const geometry=await page.evaluate(()=>[document.documentElement.scrollWidth, ...Array.from(document.querySelectorAll("#login input"),i=>i.getBoundingClientRect().right)]);
  assert(Math.max(...geometry)<=320,JSON.stringify(geometry));
  await page.fill("#auth-password","🌿".repeat(19));
  await page.click("#login [type=submit]");
  await page.getByText(/76 of 72/).waitFor();
  abort=true;
  await page.reload();
  await page.getByText(/Couldn’t connect/).waitFor();
  assert(await page.locator("#status button").evaluate(el=>document.activeElement===el));
  abort=false;
  session.user=board.user="asha";
  assert(await page.locator("#status button").evaluate(el=>document.activeElement===el));
  await page.click("#status button");
  await click("choose:noodles");
  await page.getByText(/Reserve confirms/).waitFor();
  dish.available=false;
  await refresh();
  assert.equal(await page.getByText("Sold out",{exact:true}).count(),1);
  const previous={...slot,slotId:"20261219-1945",startsAt:slot.startsAt-86400,endsAt:slot.endsAt-86400,Delay:10,open:false};
  board.slots.push(previous);
  board.orders.push({Slot:previous.slotId,State:"Reserved",Student:"asha",ID:"test",ItemName:dish.name,Code:"SAMPLE"});
  await refresh();
  await page.getByText(/Pickup window passed/).waitFor();
  assert.equal(await page.textContent("#status"),"");
  assert.equal(await page.locator('[data-do=alert]').count(),0);
  const box=await page.locator(".code").boundingBox();
  assert(box.y+box.height<=568);
  fail=true;
  await refresh();
  assert.match(await page.textContent("#status"),/Couldn’t refresh/);
  assert(await page.locator("#board").evaluate(el=>el.inert));
  fail=false;
  await page.click("#status button");
  await page.waitForSelector("#board:not([inert])");
  session.user=board.user=session.role="canteen";
  session.staff=true;
  await page.reload();
  await page.waitForSelector('[data-do^="missed:"]');
  assert.equal(await page.locator('[data-do^="pause:"]').count(),1);
  assert.equal(await page.locator('input[id^=delay]').count(),1);
  assert.match(await page.getAttribute('input[id^=delay]',"aria-label"),/max 15.*Dec 20/);
  page.once("dialog", d=>d.dismiss());
  await click("missed:asha.test");
  assert.equal(action,undefined);
  page.once("dialog", d=>d.accept());
  await click("missed:asha.test");
  await page.getByText(/Pickup marked missed/).waitFor();
  assert.equal(action.Action,"missed");
  assert.equal(action.Target,"test");
  board.events=[{Target:"SLOT#20261219-1945",Actor:"canteen",Action:"capacity",Change:"1 → 2 bowls",At:slot.startsAt*1000}];
  board.more=true;
  board.next="00000000-0000-4000-a000-000000000005";
  await refresh();
  await click("tab:Activity");
  await page.getByText(/2026-12-19.*19:45.*servings/).waitFor();
  await click("page:1");
  await page.getByText("Page 2").waitFor();
  assert.equal(requestedPage,"1");
  assert.equal(after, board.next);
  await click("tab:Menu");
  await click("edit:noodles");
  await page.fill("#edit [name=name]","Draft");
  await page.click("#edit [type=submit]");
  await page.getByText(/draft is safe/).waitFor();
  assert.equal(posted.serviceDate,board.serviceDate);
  assert.equal(await page.inputValue("#edit [name=name]"),"Draft");
  assert.equal(after, undefined);
  Object.assign(dish, {manualAvailable:false, pricePaise:7750, limit:44,
    dietaryLabel:"Non-veg", image:"/api/images/" + "A".repeat(26) + ".jpg"});
  dish.revision=2;
  dish.accepted=1;
  await refresh();
  page.once("dialog",d=>d.accept());
  await page.click("#edit [type=submit]");
  await page.getByText(/Draft retained/).waitFor();
  await refresh();
  assert.equal(await page.inputValue("#edit [name=name]"),"Draft");
  assert.equal(await page.getAttribute("#edit [name=limit]","min"),"1");
  assert.equal(await page.inputValue("#edit [name=price]"), "77.5");
  assert.equal(await page.inputValue("#edit [name=limit]"), "44");
  assert.equal(await page.inputValue("#edit [name=diet]"), "Non-veg");
  assert.equal(await page.innerText("[data-do=manual]"), "Reopen item");
  assert.equal(await page.innerText("[data-do=pick]"), "Change image");
  dish.manualAvailable=true;
  dish.revision++;
  await refresh();
  page.once("dialog",d=>d.accept());
  await page.click("#edit [type=submit]");
  assert.equal(await page.innerText("[data-do=manual]"), "Mark sold out");
  assert.equal(await page.inputValue("#edit [name=name]"), "Draft");
  const image = await page.evaluate(()=>{
    const canvas=document.createElement("canvas");
    canvas.width=4097;
    canvas.height=1;
    return canvas.toDataURL("image/png").split(",")[1];
  });
  await page.setInputFiles("#image",{name:"wide.png",mimeType:"image/png",buffer:Buffer.from(image,"base64")});
  await page.click("#edit [type=submit]");
  await page.getByText(/Resize the photo/).waitFor();
  dish.revision++;
  await refresh();
  page.once("dialog",d=>d.accept());
  await page.click("#edit [type=submit]");
  assert.equal(await page.locator("#image").evaluate(el=>el.files.length),1);
  page.once("dialog",d=>d.dismiss());
  await click("tab:Orders");
  assert.equal(await page.inputValue("#edit [name=name]"),"Draft");
  assert.deepEqual(errors,[]);
  console.log("PASS loading, signup, zoom, retry, sellout, overdue ticket, mobile code, closed controls, missed confirmation, activity paging, draft retention");
}
(async()=>{
  const browser=await chromium.launch({executablePath:"/usr/bin/chromium"});
  try { await audit(browser); } finally { await browser.close(); }
})().catch(error=>{console.error(error);process.exitCode=1;});
