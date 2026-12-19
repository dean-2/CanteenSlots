const $ = (q) => document.querySelector(q),
  board = $("#board"),
  login = $("#login"),
  nav = $("nav"),
  notice = $("#status");
let me,
  data,
  busy = false,
  seq = 0,
  offline = false,
  enabled = false,
  old = "";
const cap = (s) => s[0].toUpperCase() + s.slice(1);
const fmt = (n, options) =>
  new Date(n * 1000).toLocaleString("en-US", {
    ...options,
    timeZone: "Asia/Kolkata",
  });
const time = (n) => fmt(n, { hour: "numeric", minute: "2-digit" });

const range = (s) => time(s.startsAt) + " – " + time(s.endsAt);
const button = (text, action, cls = "") =>
  `<button type="button" class="${cls}" data-do="${action}">${text}</button>`;
const pill = (text, warm = false) =>
  `<span class="pill ${warm ? "warm" : ""}">${text}</span>`;
function message(text, retry) {
  if (retrying && !retry) return;
  notice.textContent = text;
  if (retry) {
    const b = document.createElement("button");
    b.textContent = "Retry";
    b.onclick = retry;
    notice.append(b);
  }
}
async function api(path, input, method = "POST", uploadId) {
  const res = await fetch("/api/" + path, {
    signal: AbortSignal.timeout(12000),
    cache: "no-store",
    ...(input
      ? {
          method,
          headers: uploadId
            ? { "Content-Type": input.type, "X-Action-ID": uploadId }
            : { "Content-Type": "application/json" },
          body: uploadId ? input : JSON.stringify(input),
        }
      : {}),
  });
  if (path === "menu" && res.status === 403 && !input) return null;
  const out = await res.json().catch(() => null);
  if (res.ok && out === null) throw Error("Missing confirmation");
  if (res.status === 401 && path !== "login") {
    location.reload();
    throw Error("Sign in again");
  }
  if (!res.ok)
    throw Object.assign(Error(out?.error || out?.status || "Try again"), {
      status: res.status,
    });
  return out;
}
async function start() {
  me = await api("session");
  if (!me.user) {
    login.hidden = false;
    $("#hero").innerHTML = hero();
    nav.textContent = me.staff ? "Operator" : "Student";
    $("#login h2").textContent = me.staff
      ? "Staff sign in"
      : "Sign in to reserve";
    const accounts = me.staff
      ? location.search.includes("legacy")
        ? { mira: "Manager", ravi: "Kitchen", tara: "Pickup" }
        : { canteen: "Operator" }
      : { asha: "Student", dev: "Student" };
    const select = login.elements.user;
    select.replaceChildren(
      ...Object.entries(accounts).map(
        ([u, r]) => new Option(cap(u) + " · " + r, u),
      ),
    );
    select.onchange = () =>
      ($("#hint").textContent = me.demo
        ? "Local demo password: " + select.value + "-snow26"
        : "Use your assigned password.");
    select.onchange();
    if (me.staff && me.demo && !location.search.includes("legacy")) {
      // Main still supports the original role-specific backend during integration.
      const link = document.createElement("a");
      link.hidden = true;
      link.href = "?legacy";
      link.className = "sub";
      link.textContent = "Using the older three-role demo?";
      login.append(link);
    }

    return;
  }
  nav.hidden = false;
  nav.innerHTML = `<b>${me.role === "canteen" ? "Operator" : cap(me.user)}</b> · ${button("Sign out", "logout", "link")}`;
  if (!me.staff && "serviceWorker" in navigator && window.PushManager) {
    navigator.serviceWorker
      .register("/sw.js")
      .then(async () => {
        if (Notification.permission === "granted") {
          const sub = await (
            await navigator.serviceWorker.ready
          ).pushManager.getSubscription();
          if (sub && localStorage.getItem("alerts") === me.user)
            await bind(sub);
        }
      })
      .catch(() => message("Alerts unavailable. Check this page for updates."));
  }
  await refresh();
  const pending = localStorage.getItem(pendingKey());
  if (pending && !me.staff && data && !retrying) {
    const r = JSON.parse(pending);
    if (data.slots.some((s) => s.slotId === r.slotId))
      await send("bookings", r);
  }
}
login.onsubmit = async (e) => {
  e.preventDefault();
  login.querySelector("button").disabled = true;
  try {
    await api("login", Object.fromEntries(new FormData(login)));
    location.reload();
  } catch (err) {
    message(err.message);
    login.querySelector("button").disabled = false;
    if (login.querySelector("a")) login.querySelector("a").hidden = false;
  }
};
function pendingKey() {
  return "pending:" + me.event + ":" + me.user;
}
async function refresh() {
  if (!me?.user || busy || retrying) return;
  const ticket = ++seq;
  try {
    const [fresh, menu] = await Promise.all([api("board"), api("menu")]);
    fresh.dynamic = !!menu;
    fresh.items = menu?.items ?? [
      {
        name: "Masala noodles",
        itemId: "masala-noodles",
        available: true,
        description: "Hot masala noodles",
        dietaryLabel: "Veg",
      },
    ];
    if (ticket !== seq || busy) return;
    if (fresh.user !== me.user) {
      location.reload();
      return;
    }
    fresh.slots.sort((a, b) => a.startsAt - b.startsAt);
    fresh.orders.sort(
      (a, b) => b.Created - a.Created || a.ID.localeCompare(b.ID),
    );
    fresh.events.sort((a, b) => b.At - a.At);
    data = fresh;
    board.inert = false;
    if (offline) {
      offline = false;
      message("");
    }
    if (!me.staff) {
      const pending = JSON.parse(localStorage.getItem(pendingKey()) || "null");
      if (pending && fresh.orders.some((o) => o.ID === pending.requestId)) {
        localStorage.removeItem(pendingKey());
        message("Original booking recovered.");
      }
    }
    draw();
  } catch (e) {
    if (ticket === seq) {
      console.error(e);
      offline = true;
      board.inert = true;
      message("Unable to refresh. Displayed times may be outdated.", refresh);
    }
  }
}
async function bind(sub) {
  const { endpoint, keys } = sub.toJSON();
  await api("alerts", { endpoint, keys });
  localStorage.setItem("alerts", me.user);
  enabled = true;
  draw();
}
async function alertMe() {
  if (!window.PushManager || !me.publicKey || !window.Notification)
    throw Error(
      "Use Chrome on localhost or HTTPS. Live tracking is available.",
    );
  if ((await Notification.requestPermission()) !== "granted")
    throw Error("Notifications are off. Check this page for updates.");
  const pm = (await navigator.serviceWorker.ready).pushManager;
  const sub =
    (await pm.getSubscription()) ||
    (await pm.subscribe({
      userVisibleOnly: true,
      applicationServerKey: me.publicKey,
    }));
  await bind(sub);
  message("Pickup alerts enabled.");
}
const flake =
  '<path d="M0 -10V10M-8.66 -5L8.66 5M8.66 -5L-8.66 5" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round"/>';
function winter() {
  let s = '<circle cx="317" cy="61" r="45" fill="#ffdc91"/>';
  for (let j = 0; j < 45; j++)
    s +=
      '<circle cx="' +
      ((j * 91) % 400) +
      '" cy="' +
      ((j * j * 19) % 180) +
      '" r="' +
      ((j % 3) + 1) +
      '" fill="#fffbe8"/>';
  for (let x of [42, 90, 348, 385, 295])
    s +=
      '<g transform="translate(' +
      x +
      " " +
      ((x % 47) + 42) +
      ')"><path d="M0 0L-37 103H37Z" fill="#357d6e"/><path d="M0 0L-19 53L0 42L18 53Z" fill="#e6f4ec"/></g>';
  s +=
    '<path d="M0 194Q72 161 177 185T400 169V240H0Z" fill="#c8e5dc"/><path d="M0 216Q121 180 236 197T400 195V240H0Z" fill="#f8f7e9"/><rect x="110" y="98" width="186" height="104" rx="4" fill="#a94b30"/><rect x="120" y="114" width="166" height="57" fill="#ffcb77"/><path d="M91 112L201 28L316 112Z" fill="#cb5531"/><path d="M88 110L201 26L318 110" fill="none" stroke="#f8faf1" stroke-width="14" stroke-linecap="round" stroke-linejoin="round"/><rect x="103" y="166" width="200" height="10" rx="4" fill="#773f2d"/><path d="M166 138H240Q200 197 166 138" fill="#ac3524"/><path d="M190 128q-8-9 0-18M207 128q-8-9 0-18" stroke="white" fill="none" stroke-width="5" stroke-linecap="round"/>';
  for (let j = 0; j < 9; j++)
    s += '<circle cx="' + (121 + 20 * j) + '" cy="104" r="4" fill="#fff3c5"/>';
  return s;
}
function dishArt(n) {
  const base =
    '<ellipse cx="202" cy="209" rx="136" ry="13" fill="#1a483a" opacity=".12"/>';
  const steam =
    '<path d="M153 62Q129 44 153 23M184 56Q166 39 184 17" stroke="white" stroke-width="7" stroke-linecap="round" fill="none"/>';
  if (n === 0)
    return (
      base +
      steam +
      '<path d="M69 105Q87 210 200 209Q310 210 332 105" fill="#bc4028" stroke="#542d22" stroke-width="4"/><ellipse cx="200" cy="104" rx="132" ry="37" fill="#fff7d8" stroke="#542d22" stroke-width="4"/><ellipse cx="200" cy="105" rx="118" ry="28" fill="#a73e21"/><path d="M104 102q18-25 35 0t35 0t35 0t35 0t35 0M142 116q22-22 45 0t45 0t45 0M210 104q15-15 0-30t0-30M228 104q15-15 0-30t0-30" stroke="#ffcb5c" stroke-width="8" fill="none"/><path d="M195 51L345 8M195 54L353 30" stroke="#442d29" stroke-width="7" stroke-linecap="round"/><path d="M146 96Q97 84 108 54Q150 48 146 96Q147 58 182 61Q183 90 146 96" fill="#31874f"/><path d="M95 154Q200 190 303 154" stroke="#ffd580" fill="none" stroke-width="7"/><g transform="translate(200 188)">' +
      flake +
      "</g>"
    );
  if (n === 1) {
    let s =
      base +
      steam +
      '<path d="M55 96V164C55 227 345 227 345 164V96" fill="#be7134" stroke="#784026" stroke-width="4"/><ellipse cx="200" cy="103" rx="145" ry="60" fill="#f9c778" stroke="#794224" stroke-width="4"/><ellipse cx="200" cy="103" rx="130" ry="47" fill="#7b4e26"/>';
    for (let [x, y] of [
      [119, 85],
      [200, 72],
      [278, 86],
      [122, 124],
      [206, 121],
      [280, 122],
    ])
      s +=
        '<g transform="translate(' +
        x +
        " " +
        y +
        ')"><path d="M-39 5Q-42-13-6-28L0-38L7-27Q41-9 39 7C35 33-39 31-39 5" fill="#ffefcf" stroke="#c48b58" stroke-width="3"/><path d="M-26 6Q-25-12 0-29M-10 13L0-29M16 8Q21-7 0-29" stroke="#ddb68c" stroke-width="3" fill="none"/></g>';
    return s;
  }
  return (
    base +
    steam +
    '<path d="M270 102C367 68 352 183 270 170" fill="none" stroke="#923829" stroke-width="23"/><path d="M96 81H288V162C288 227 96 227 96 162Z" fill="#b6402a" stroke="#743622" stroke-width="4"/><ellipse cx="192" cy="81" rx="96" ry="32" fill="#fff1da" stroke="#713323" stroke-width="4"/><ellipse cx="192" cy="84" rx="85" ry="23" fill="#642e21"/><path d="M148 83Q127 66 165 55Q148 37 196 36L206 19Q244 36 228 52Q270 68 233 85Z" fill="#fff9eb"/><path d="M169 66L228 59M193 49L214 45" stroke="#cc8351" stroke-width="5" stroke-linecap="round"/><g transform="translate(192 154) scale(2.6)">' +
    flake +
    "</g>"
  );
}

// Menu names, descriptions and audit notes are supplied by the server.
const esc = (value) =>
  String(value ?? "").replace(
    /[&<>"']/g,
    (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[
        c
      ],
  );
const price = (n) =>
  n == null
    ? ""
    : '<span class="price">₹' +
      (n / 100).toLocaleString("en-IN", {
        minimumFractionDigits: n % 100 ? 2 : 0,
      }) +
      "</span>";
const picture = (svg) =>
  `<svg aria-hidden="true" viewBox="0 0 400 240">${svg}</svg>`;
const scene = picture(winter());
const day = () =>
  data?.slots.length
    ? fmt(data.slots[0].startsAt, {
        weekday: "short",
        day: "numeric",
        month: "short",
      }) + " · IST"
    : "Campus winter fair";
const itemById = (id) => data.items.find((i) => i.itemId === id);
const windowById = (id) => data.slots.find((s) => s.slotId === id);
const active = () => data.orders.find((o) => o.State !== "Collected");
let lastBanner,
  tab = "Orders",
  selected,
  historyOpen = false,
  editor,
  preview,
  retrying = false;
function hero(compact = false) {
  if (me.staff && me.user)
    return `<section class="hero compact staff"><h1>Frostbite Kitchen</h1><span>Winter fair &nbsp; / &nbsp; ${day()}</span>${scene}</section>`;
  return `<section class="hero ${compact ? "compact" : ""}"><div><b>Frostbite Kitchen</b><h1>Winter fair</h1><span>${day()}</span></div>${scene}</section>`;
}
// Illustrated fallback for rice dishes without an uploaded photo.
function riceArt() {
  let grains = "";
  for (let j = 0; j < 60; j++) {
    const angle = j * 2.4,
      radius = Math.sqrt(j / 60);
    const x = Math.round(200 + 129 * radius * Math.cos(angle));
    const y = Math.round(100 + 41 * radius * Math.sin(angle));
    const color = ["#ea7534", "#ffd873", "#fff3b0", "#619349", "#b9562a"][
      j % 5
    ];
    grains += `<ellipse cx="${x}" cy="${y}" rx="8" ry="5" fill="${color}" stroke="#804123" stroke-width="2" transform="rotate(${j * 37} ${x} ${y})"/>`;
  }
  return (
    '<ellipse cx="200" cy="210" rx="116" ry="10" fill="#143b3c" opacity=".12"/><path d="M45 120C65 242 335 242 355 120Z" fill="#bd5036" stroke="#713323" stroke-width="5"/><ellipse cx="200" cy="118" rx="155" ry="42" fill="#f59558" stroke="#713323" stroke-width="5"/><path d="M58 116Q200 -22 342 116Q200 173 58 116" fill="#ffc364" stroke="#783d26" stroke-width="4"/>' +
    grains +
    '<path d="M75 154Q140 176 200 173" stroke="#ffd7a1" fill="none" stroke-width="6"/>'
  );
}
function photo(item) {
  const n = ["masala-noodles", "steamed-momos", "hot-chocolate"].indexOf(
    item.itemId,
  );
  const bg = ["#fae1ce", "#d4ebe1", "#eee3db"][n] || "#fae4be";
  const art =
    n >= 0
      ? dishArt(n)
      : /\brice\b/i.test(item.name)
        ? riceArt()
        : '<path d="M72 119H328Q309 216 200 216T72 119" fill="#bc4028"/><ellipse cx="200" cy="116" rx="129" ry="36" fill="#fffbeb" stroke="#713323" stroke-width="5"/><path d="M161 90q-23-24 0-56M207 79q-23-24 0-56M250 90q-23-24 0-56" fill="none" stroke="#bb6b35" stroke-width="9" stroke-linecap="round"/>';
  const src = /^\/api\/images\/[A-Z2-7]{26}\.jpg$/.test(item.image)
    ? item.image
    : "";
  return `<div class="photo" style="background:${bg}">${picture(art)}${src ? `<img alt="" src="${src}">` : ""}</div>`;
}
board.addEventListener(
  "error",
  (e) => {
    if (e.target.tagName === "IMG") e.target.remove();
  },
  true,
);
function draw() {
  if (!data) return;
  if (!me.staff && active()) selected = null;
  if (selected) {
    const fresh = itemById(selected.itemId);
    if (!fresh?.available || selected.itemVersion !== fresh.itemVersion) {
      message(
        !fresh?.available
          ? "That item is no longer available. Choose another dish."
          : "The menu changed. Review the item before booking.",
      );
      selected = null;
    }
  }
  $("#festival").textContent = "Campus winter fair   /   " + day();
  const banner = hero(!!selected || historyOpen || !!active());
  if (banner !== lastBanner) $("#hero").innerHTML = lastBanner = banner;
  const html = me.staff ? staffView() : studentView();
  if (html === old) return;
  const inputs = [...board.querySelectorAll("input[id]")].filter(
    (i) => i.value !== i.defaultValue,
  );
  const focused = document.activeElement;
  board.innerHTML = old = html;
  for (const input of inputs) {
    const next = document.getElementById(input.id);
    if (next && next.dataset.revision === input.dataset.revision)
      next.value = input.value;
  }
  if (focused?.id)
    document.getElementById(focused.id)?.focus({ preventScroll: true });
}
function navigate() {
  message("");
  old = "";
  draw();
  window.scrollTo(0, 0);
  const heading = board.querySelector("h2");
  if (heading) {
    heading.tabIndex = -1;
    heading.focus({ preventScroll: true });
  }
}
const title = (text, side = "", note = "") =>
  `<div class="title row"><div><h2>${esc(text)}</h2>${note ? `<p>${esc(note)}</p>` : ""}</div>${side}</div>`;
const orderName = (o) => esc(o.ItemName || "Masala noodles");
const orderInfo = (o) =>
  `<div class="row"><h3>${orderName(o)}</h3>${price(o.PricePaise)}</div><p>1 serving${o.DietaryLabel ? " · " + esc(o.DietaryLabel) : ""}</p>`;
function studentView() {
  if (historyOpen) {
    const past = data.orders.filter((o) => o.State === "Collected");
    return (
      title("Booking history", button("← Back", "back", "link")) +
      '<div class="stack">' +
      (past
        .map(
          (o) =>
            `<article class="panel stack">${orderInfo(o)}<div class="row">${pill("Collected")}<p>${range(windowById(o.Slot))} · ${day()}</p></div></article>`,
        )
        .join("") || "<p>No collected orders yet.</p>") +
      "</div>"
    );
  }
  const current = active();
  const historyLink =
    '<div class="title">' +
    button("View booking history", "history", "link") +
    "</div>";
  if (current) {
    const s = windowById(current.Slot),
      ready = current.State === "Ready";
    return (
      `<article class="panel stack ticket">
 <div class="row">${pill(ready ? "Ready for pickup" : s.Delay ? "Delayed by " + s.Delay + " min" : "Preparing", !ready && s.Delay)}<small>${day()}</small></div>
 <h2>${ready ? "Come to Frostbite Kitchen" : s.Delay ? "Return at " + time(s.startsAt + s.Delay * 60) : range(s)}</h2>
 ${orderInfo(current)}
 <p>${s.Delay ? "Original window" : "Pickup window"} · ${range(s)}</p>
 <div class="rule">Your pickup code<strong class="code">${esc(current.Code)}</strong><p>Show this code at the stall when your order is ready.</p></div>
 ${enabled ? pill("Alerts on") : button("Enable pickup alerts", "alert")}
 <p>Tracking updates automatically while this page is open.</p></article>` +
      historyLink
    );
  }
  if (selected) {
    return (
      title(selected.name, button("← Menu", "back", "link")) +
      `<div class="row"><p>1 serving · ${esc(selected.dietaryLabel)} · ${day()}</p>${price(selected.pricePaise)}</div>` +
      title("Choose a pickup window") +
      '<div class="grid">' +
      data.slots
        .map((s) => {
          const can = s.open && s.remaining > 0;
          return `<article class="panel stack"><h3>${range(s)}</h3>
 <div class="row">${pill(!s.open ? (s.Paused ? "Paused" : "Closed") : s.remaining ? s.remaining + " left" : "Full", !can || s.remaining === 1)}
 ${can ? button("Reserve →", "book:" + s.slotId) : ""}</div>
 ${s.Delay ? "<p>Updated pickup · " + time(s.startsAt + s.Delay * 60) + "</p>" : ""}</article>`;
        })
        .join("") +
      "</div>" +
      (data.slots.some((s) => s.open && s.remaining)
        ? ""
        : "<p>No windows available. Check back soon.</p>")
    );
  }
  return (
    title("Choose one item", '<span class="sub">' + day() + "</span>") +
    '<div class="grid menu">' +
    (data.items
      .map(
        (i) => `<article class="panel food">${photo(i)}<div class="details">
 <div class="row"><h3>${esc(i.name)}</h3>${price(i.pricePaise)}</div><p>${esc(i.description)}</p>
 <div class="row meta"><span class="${/non/i.test(i.dietaryLabel) ? "warn" : ""}">${esc(i.dietaryLabel)}</span>
 <span class="${!i.available || i.remaining <= 2 ? "warn" : ""}">${!i.available ? "Sold out" : i.remaining == null ? "" : i.remaining + " left today"}</span></div>
 ${i.available ? button("Choose a time", "choose:" + i.itemId) : "<button disabled>Sold out</button>"}</div></article>`,
      )
      .join("") || "<p>The menu hasn’t opened yet.</p>") +
    "</div>" +
    historyLink
  );
}

function staffView() {
  const operator = me.role === "canteen";
  const tabs = operator
    ? ["Orders", ...(data.dynamic ? ["Menu"] : []), "Controls", "Activity"]
    : me.role === "manager"
      ? ["Controls", "Activity"]
      : ["Orders"];
  if (!tabs.includes(tab)) tab = tabs[0];
  const nav =
    '<div class="tabs">' +
    tabs
      .map(
        (t) =>
          `<button data-do="tab:${t}" aria-pressed="${tab === t}">${t}</button>`,
      )
      .join("") +
    "</div>";
  if (tab === "Menu") return nav + (editor ? editView() : inventory());
  if (tab === "Activity") return nav + activity();
  const control = tab === "Controls";
  return (
    nav +
    title(
      control ? "Pickup windows" : "Live orders",
      pill(offline ? "Offline" : "Auto-refresh", offline),
    ) +
    '<div class="grid">' +
    data.slots
      .map((s) => {
        const id = s.slotId,
          used = s.Capacity - s.remaining;
        const orders = data.orders
          .filter((o) => o.Slot === id && o.State !== "Collected")
          .reverse();
        const field = (label, action, value, min, max) =>
          `<label>${label}<div class="row"><input id="${action + id}" data-revision="${s.Revision}" type="number" min="${min}" max="${max}" value="${value}" required>${button("Save", action + ":" + id, "soft")}</div></label>`;
        return `<section class="panel stack"><div class="row"><h3>${range(s)}</h3>${pill(s.Paused ? "Paused" : !s.open ? "Closed" : s.remaining ? s.remaining + " left" : "Full", s.Paused || !s.remaining)}</div>
 <p>${used} of ${s.Capacity} booked · ${s.Delay ? s.Delay + " min delay" : "On time"}</p>
 ${
   control
     ? field("Capacity (servings)", "capacity", s.Capacity, used, 999) +
       field("Delay (minutes)", "delay", s.Delay, 0, 180) +
       button(
         s.Paused ? "Resume bookings" : "Pause bookings",
         (s.Paused ? "resume:" : "pause:") + id,
         s.Paused ? "" : "amber",
       ) +
       "<small>Confirmed bookings stay valid.</small>"
     : orders
         .map((o) => {
           const ready = o.State === "Ready",
             key = o.Student + "." + o.ID;
           return `<article class="stack order"><div class="row"><b>${esc(cap(o.Student))}</b>${pill(ready ? "Ready" : "Preparing", !ready)}</div>${orderInfo(o)}
 ${ready ? (operator || me.role === "pickup" ? `<label>Pickup code<input id="code${key}" required autocomplete="off" autocapitalize="characters" placeholder="Enter student’s code"></label>${button("Verify & collect", "collect:" + key)}` : "") : operator || me.role === "kitchen" ? button("Mark ready", "ready:" + key) : ""}
 </article>`;
         })
         .join("") || "<p>No active orders in this window.</p>"
 }</section>`;
      })
      .join("") +
    "</div>"
  );
}
function activity() {
  return (
    title("Activity") +
    '<div class="stack">' +
    (data.events
      .map((e) => {
        let change = e.Change;
        const slot = windowById(e.Target.replace(/^SLOT#/, ""));
        if (slot) change = range(slot) + " · " + change;
        if (e.Action.startsWith("menu.") && change.includes(" -> ")) {
          try {
            const item = JSON.parse(
              change.slice(change.lastIndexOf(" -> ") + 4),
            );
            change =
              item.name +
              " · " +
              item.accepted +
              " booked of " +
              item.limit +
              (item.archived
                ? " · Archived"
                : !item.available
                  ? " · Sold out"
                  : "");
          } catch {
            change = "Menu updated";
          }
        }
        return `<article class="panel"><div class="row"><b>${esc(cap(e.Actor))} · ${esc(e.Action)}</b><small>${time(e.At / 1000)} IST</small></div><p>${esc(change)}</p></article>`;
      })
      .join("") || "<p>Changes to orders and windows will appear here.</p>") +
    "</div>"
  );
}
function inventory() {
  const list = (archived) =>
    data.items
      .filter((i) => i.archived === archived)
      .map(
        (i) => `<article class="panel inventory">
 ${photo(i)}<div><h3>${esc(i.name)}</h3><p>${price(i.pricePaise)} · ${esc(i.dietaryLabel)}</p></div>
 <div class="meta ${!i.available || i.remaining <= 2 ? "warn" : ""}">${archived ? "Archived · " : i.available ? "" : "Sold out · "}${i.remaining} of ${i.limit} left
 <meter max="${i.limit || 1}" value="${i.remaining}"></meter></div>
 ${button(archived ? "Restore" : "Edit", (archived ? "restore:" : "edit:") + i.itemId, "soft")}</article>`,
      )
      .join("");
  const past = list(true);
  return (
    title(
      "Menu & stock",
      button("+ Add item", "add"),
      "Daily limits cover all pickup windows · " + day(),
    ) +
    '<div class="stack">' +
    (list(false) || "<p>Add a dish to open your menu.</p>") +
    (past ? "<h2>Archived items</h2>" + past : "") +
    "</div>"
  );
}
function editView() {
  const i = editor;
  return (
    title(
      i.itemId ? "Edit menu item" : "Add menu item",
      button("Cancel", "tab:Menu", "link"),
    ) +
    `<form id="edit" class="form panel">
 <div class="row">${photo(i)}<div class="stack"><b>Item image</b>${button(i.image ? "Change image" : "Choose image", "pick", "soft")}<input hidden id="image" type="file" accept="image/png,image/jpeg,image/webp"><small>PNG, JPG or WebP · up to 4 MB</small></div></div>
 <label>Item name<input name="name" required maxlength="120" value="${esc(i.name)}" placeholder="Chicken fried rice"></label>
 <label>Description<textarea name="description" rows="2" maxlength="600">${esc(i.description)}</textarea></label>
 <div class="grid pair">
 <label>Price (₹)<input name="price" required type="number" min="0" step="0.01" max="100000" value="${i.pricePaise == null ? "" : i.pricePaise / 100}"></label>
 <label>Dietary label<select name="diet">${[...new Set(["Veg", "Non-veg", i.dietaryLabel])].map((d) => `<option ${d === i.dietaryLabel ? "selected" : ""}>${esc(d)}</option>`).join("")}</select></label></div>
 <label>Daily stock limit<input type="number" required name="limit" min="${i.accepted}" max="1000000" value="${i.limit}"></label>
 <p id="estimate" aria-live="polite">${estimate(i.limit)}</p>
 ${i.itemId ? button(i.manualAvailable ? "Mark sold out" : "Reopen item", "manual", "amber") : ""}
 <button>${i.itemId ? "Save changes" : "Publish item"}</button>
 ${i.itemId ? button("Archive item", "confirmArchive", "link warn") : ""}</form><dialog id="archiveDialog"><section class="ticket panel stack"><h2>Archive ${esc(i.name)}?</h2><p>This hides the item from students. Existing orders stay valid. You can restore it from the menu.</p>${button("Confirm archive", "archive", "amber")}${button("Cancel", "cancelArchive", "soft")}</section></dialog>`
  );
}
function estimate(limit) {
  return (
    editor.accepted +
    " booked · " +
    (limit < editor.accepted
      ? "Limit must cover existing bookings"
      : limit - editor.accepted + " left after saving")
  );
}
board.addEventListener("input", (e) => {
  if (e.target.name === "limit")
    $("#estimate").textContent = estimate(Number(e.target.value));
});
function clearPreview() {
  if (preview) URL.revokeObjectURL(preview);
  preview = null;
}
board.addEventListener("change", (e) => {
  if (e.target.id !== "image") return;
  clearPreview();
  const file = e.target.files[0];
  const box = $("#edit .photo");
  box.querySelector("img")?.remove();
  if (
    !file ||
    file.size > 4194304 ||
    !["image/png", "image/jpeg", "image/webp"].includes(file.type)
  ) {
    e.target.value = "";
    box.outerHTML = photo(editor);
    if (file) message("Choose a JPEG, PNG or WebP image up to 4 MB.");
    return;
  }
  const img = new Image();
  img.alt = "";
  img.src = preview = URL.createObjectURL(file);
  box.append(img);
});

function closeEdit() {
  clearPreview();
  editor = null;
}
function menuSave(i, fields, file) {
  const payload = { actionId: crypto.randomUUID(), ...fields };
  if (i.itemId) payload.revision = i.revision;
  return send(
    i.itemId ? "menu/" + i.itemId : "menu",
    payload,
    file ? { file, id: crypto.randomUUID() } : null,
  );
}
board.addEventListener("submit", (e) => {
  e.preventDefault();
  if (busy || !editor) return;
  const form = new FormData(e.target);
  const fields = {
    name: form.get("name").trim(),
    description: form.get("description").trim(),
    pricePaise: Math.round(Number(form.get("price")) * 100),
    dietaryLabel: form.get("diet"),
    limit: Number(form.get("limit")),
  };
  if (!fields.name) return message("Enter an item name.");
  menuSave(editor, fields, $("#image").files[0]);
});
const failures = {
  ACTIVE_ORDER: "You already have a booking.",
  SLOT_FULL: "That window just filled. Choose another time.",
  SLOT_CLOSED: "That window is closed. Choose another time.",
  ITEM_CHANGED: "This item changed. Review the updated menu.",
  ITEM_UNAVAILABLE: "That item is unavailable. Choose another dish.",
  ITEM_SOLD_OUT: "The last serving just went. Choose another dish.",
  STALE_REVISION:
    "Bookings or item details changed. Reopen the item and review the latest stock.",
  LIMIT_BELOW_ACCEPTED: "The limit must cover confirmed bookings.",
  INVALID_IMAGE: "Choose a valid PNG, JPEG or WebP file.",
  IMAGE_TOO_LARGE: "Use a smaller photo, up to 4 MB and 8 megapixels.",
  INVALID_ITEM: "Check the item details and shorten any long text.",
};
async function send(path, payload, upload) {
  if (busy) return;
  busy = true;
  seq++;
  board.inert = true;
  const isBook = path === "bookings",
    key = pendingKey();
  function forget() {
    if (
      isBook &&
      JSON.parse(localStorage.getItem(key) || "null")?.requestId ===
        payload.requestId
    )
      localStorage.removeItem(key);
  }
  message("Saving…");
  try {
    if (isBook) localStorage.setItem(key, JSON.stringify(payload));
    if (upload && !payload.image)
      payload.image = (
        await api("images", upload.file, "POST", upload.id)
      ).image;
    const out = await api(
      path,
      payload,
      path.startsWith("menu/") ? "PATCH" : "POST",
    );
    forget();
    if (isBook) selected = null;
    if (isBook || path.startsWith("menu")) window.scrollTo(0, 0);
    if (path.startsWith("menu")) closeEdit();
    message(
      isBook
        ? out.status === "REPLAYED"
          ? "Original booking recovered."
          : "Your order is reserved."
        : payload.Action === "collect"
          ? "Pickup verified. Order collected."
          : "Saved.",
    );
  } catch (e) {
    if (!e.status || e.status >= 500) {
      retrying = true;
      message("Waiting for confirmation. Retry the same request.", () => {
        retrying = false;
        send(path, payload, upload);
      });
      notice.querySelector("button").disabled = true;
      setTimeout(() => {
        if (retrying && notice.querySelector("button"))
          notice.querySelector("button").disabled = false;
      }, 2000);
      return;
    }
    forget();
    if (e.message.startsWith("ITEM_")) selected = null;
    if (e.message === "STALE_REVISION") closeEdit();
    message(failures[e.message] || e.message);
  } finally {
    busy = false;
    board.inert = true;
    if (!retrying) await refresh();
  }
}
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-do]");
  if (!b || (board.inert && board.contains(b))) return;
  e.preventDefault();
  if (busy) return;
  const [action, target] = b.dataset.do.split(":");
  try {
    if (action === "logout") {
      await api("logout", {});
      localStorage.removeItem("alerts");
      location.reload();
      return;
    }
    if (action === "alert") return await alertMe();
    if (action === "choose") {
      selected = itemById(target);
      return navigate();
    }
    if (action === "back" || action === "history") {
      historyOpen = action === "history";
      selected = null;
      return navigate();
    }
    if (action === "tab") {
      closeEdit();
      tab = target;
      return navigate();
    }
    if (action === "add" || action === "edit") {
      editor = target
        ? itemById(target)
        : { accepted: 0, limit: 20, dietaryLabel: "Veg" };
      return navigate();
    }
    if (action === "pick") return $("#image").click();
    if (action === "confirmArchive") return $("#archiveDialog").showModal();
    if (action === "cancelArchive") return $("#archiveDialog").close();
    if (action === "archive") {
      $("#archiveDialog").close();
      return menuSave(editor, { archived: true });
    }
    if (action === "restore")
      return menuSave(itemById(target), { archived: false });
    if (action === "manual") {
      const form = $("#edit");
      const dirty =
        Array.from(form.querySelectorAll("input,textarea")).some(
          (input) => input.value !== input.defaultValue,
        ) || form.elements.diet.value !== editor.dietaryLabel;
      if (dirty && !confirm("Change availability and discard unsaved edits?"))
        return;
      return menuSave(editor, { manualAvailable: !editor.manualAvailable });
    }
    if (action === "book") {
      const pending = JSON.parse(localStorage.getItem(pendingKey()) || "null");
      if (pending) return send("bookings", pending);
      return send("bookings", {
        requestId: crypto.randomUUID(),
        slotId: target,
        ...(data.dynamic
          ? { itemId: selected.itemId, itemVersion: selected.itemVersion }
          : {}),
      });
    }
    const slot = windowById(target);
    const order = data.orders.find((o) => o.Student + "." + o.ID === target);
    const payload = {
      ID: crypto.randomUUID(),
      Action: action,
      Target: slot ? target : order.ID,
      Revision: (slot || order).Revision,
    };
    if (slot) {
      payload.Remaining = slot.remaining;
      const field = document.getElementById(action + target);
      if (field) {
        if (!field.reportValidity()) return;
        payload.Amount = Number(field.value);
      }
    } else {
      payload.Student = order.Student;
      if (action === "collect") {
        const input = document.getElementById("code" + target);
        if (!input.reportValidity()) return;
        payload.Code = input.value.trim();
      }
    }
    await send("action", payload);
  } catch (err) {
    message(err.message);
  }
});
start().catch((err) => message(err.message, () => location.reload()));
setInterval(() => {
  if (!document.hidden) refresh();
}, 4000);
window.addEventListener("focus", refresh);
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) refresh();
});
