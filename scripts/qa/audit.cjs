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
    if (path==="/" || path==="/app.js") return r.fulfill({path:join(__dirname,"../../web",path==="/"?"index.html":"app.js")});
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
    if(path==="/api/pickup"){
      const o=board.orders.find(o=>o.State==="Ready");
      return r.fulfill({json:{student:o.Student,id:o.ID,revision:o.Revision,name:"Test Student",item:o.ItemName}});
    }
    if(path==="/api/action"){
      action=r.request().postDataJSON();
      if(action.Action==="ready") {
        const o=board.orders.find(o=>o.Student===action.Student && o.ID===action.Target);
        o.State="Ready";
        o.Revision++;
      } else board.orders=board.orders.filter(o=>o.ID!==action.Target || o.Student!==action.Student);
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
  const inView = async selector => {
    const box=await page.locator(selector).first().boundingBox();
    assert(box && box.y>=0 && box.y+box.height<=page.viewportSize().height,selector+" "+JSON.stringify(box));
    assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true);
  };
  await page.goto("https://audit.invalid/");
  await page.getByText("Loading Canteen Slots…").waitFor();
  await page.waitForSelector("#auth-user");
  slow=false;
  await inView("#login .primary");
  await inView("[data-view=register]");
  session.staff=true;
  await page.reload();
  await page.waitForSelector("#auth-user");
  await inView("#login .primary");
  session.staff=false;
  await page.reload();
  await page.waitForSelector("#auth-user");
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
  session.displayName="W".repeat(78);
  assert(await page.locator("#status button").evaluate(el=>document.activeElement===el));
  await page.click("#status button");
  await page.waitForSelector('[data-do="choose:noodles"]');
  assert.equal(await page.innerText("nav b"),session.displayName);
  assert(await page.locator("nav b").evaluate(b=>b.clientHeight<=2*parseFloat(getComputedStyle(b).lineHeight)+1));
  await page.setViewportSize({width:768,height:1024});
  assert(await page.locator(".food .photo svg").evaluate(svg=>svg.clientHeight<=svg.parentElement.clientHeight));
  await page.setViewportSize({width:320,height:568});
  await click("choose:noodles");
  await page.getByText(/Reserve confirms/).waitFor();
  await inView('[data-do^="book:"]');
  assert.match(await page.innerText(".chooser"),/Dec 20 · IST/);
  assert.match(await page.innerText(".chooser"),/₹50/);
  assert.match(await page.innerText("#terms"),/No cancellations.*missed.*delay/);
  assert.match(await page.innerText("#price-note"),/No payment/);
  await page.evaluate(()=>document.documentElement.style.zoom="2");
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await page.evaluate(()=>document.documentElement.style.zoom="");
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
  delete session.displayName;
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
  // A new preparation must not get buried below the pickup queue.
  board.orders=Array.from({length:18},(_,i)=>({
    Slot:slot.slotId,Student:"user"+i,ID:String(i).padStart(8,"0")+"-test",Revision:1,Created:i,
    State:i===17?"Reserved":"Ready",ItemName:"Masala noodles",DietaryLabel:"Veg",PricePaise:7550,
  }));
  board.slots=[slot];
  slot.Capacity=19;
  slot.remaining=1;
  await page.reload();
  const mark='[data-do^="ready:"]';
  await page.waitForSelector(mark);
  for(const [width,height] of [[320,568],[390,844],[768,1024],[1024,768],[1366,768]]) {
    await page.setViewportSize({width,height});
    await inView(mark);
    assert.equal(await page.locator("#lookup input").count(),1);
    assert.match(await page.innerText(".window-info"),/Dec 20 · IST/);
    assert.equal(await page.locator(".order.ready").count(),17);
  }
  await page.setViewportSize({width:320,height:568});
  board.orders.push({...board.orders[17],Student:"other",Created:18,ID:"00000017-other"});
  await refresh();
  const labels=await page.locator(mark).evaluateAll(nodes=>nodes.map(n=>n.getAttribute("aria-label")));
  assert.match(labels[0],/00000017-test/);
  assert.match(labels[1],/00000017-other/);
  await page.locator(mark).first().press("Enter");
  await page.waitForSelector("#board:not([inert]) .order.ready:nth-last-of-type(1)");
  await page.waitForFunction(()=>document.activeElement.matches(".order:not(.ready)"));
  assert.equal(action.Action,"ready");
  assert.equal(action.Target,"00000017-test");
  await page.fill("#code","abcdefgh");
  await page.press("#code","Enter");
  const confirm='[data-do^="collect:"]';
  await page.waitForSelector(confirm);
  assert.equal(action.Action,"ready");
  await page.fill("#code","changed");
  assert.equal(await page.locator(confirm).count(),0);
  await page.fill("#code","abcdefgh");
  await page.click("#find-order");
  await page.click(confirm);
  await page.waitForFunction(()=>document.activeElement.id==="code" && !document.activeElement.value);
  assert.equal(action.Action,"collect");
  assert.equal(action.Code,"ABCDEFGH");
  board.orders=[];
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
  console.log("PASS loading, signup, zoom, retry, mobile reserve, busy FIFO queue, lookup confirmation, sellout, overdue ticket, mobile code, closed controls, missed confirmation, activity paging, draft retention");
}
(async()=>{
  const browser=await chromium.launch({executablePath:"/usr/bin/chromium"});
  try { await audit(browser); } finally { await browser.close(); }
})().catch(error=>{console.error(error);process.exitCode=1;});
