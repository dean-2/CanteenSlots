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
const date = (n) =>
  fmt(n, { weekday: "short", day: "numeric", month: "short", year: "numeric" });
const range = (s) => time(s.startsAt) + " – " + time(s.endsAt);
const button = (text, action, cls = "") =>
  `<button class="${cls}" data-do="${action}">${text}</button>`;
const pill = (text, warm = false) =>
  `<span class="pill ${warm ? "warm" : ""}">${text}</span>`;
function message(text, retry) {
  notice.textContent = text;
  if (retry) {
    const b = document.createElement("button");
    b.textContent = "Retry";
    b.onclick = retry;
    notice.append(b);
  }
}
async function api(path, input) {
  const res = await fetch("/api/" + path, {
    signal: AbortSignal.timeout(12000),
    cache: "no-store",
    ...(input
      ? {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(input),
        }
      : {}),
  });
  const out = await res.json();
  if (res.status === 401 && path !== "login") {
    location.reload();
    throw Error("Sign in again");
  }
  if (!res.ok)
    throw Object.assign(Error(out.error || out.status || "Try again"), {
      status: res.status,
    });
  return out;
}
async function start() {
  me = await api("session");
  if (!me.user) {
    login.hidden = false;
    $("#login h2").textContent = me.staff
      ? "Staff sign in"
      : "Sign in to reserve";
    const accounts = me.staff
      ? { mira: "Manager", ravi: "Kitchen", tara: "Pickup" }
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
    if (me.staff) $("h1").textContent = "Stall dashboard";
    return;
  }
  nav.hidden = false;
  nav.innerHTML = `<b>${cap(me.user)} · ${cap(me.role)}</b>${button("Sign out", "logout")}`;
  if (me.staff) {
    $("h1").textContent = cap(me.role) + " dashboard";
    $(".hero").classList.add("compact");
  } else if ("serviceWorker" in navigator && window.PushManager) {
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
  if (pending && !me.staff && data) {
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
  }
};
function pendingKey() {
  return "pending:" + me.event + ":" + me.user;
}
async function refresh() {
  if (!me?.user || busy) return;
  const ticket = ++seq;
  try {
    const fresh = await api("board");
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
      offline = true;
      message("Unable to refresh. Displayed times may be outdated.", refresh);
    }
  }
}
function draw() {
  if (!data) return;
  const html = me.staff ? staffView() : studentView();
  if (html !== old) {
    const values = new Map(
      [...board.querySelectorAll("input")]
        .filter((i) => i.value !== i.defaultValue)
        .map((i) => [i.id, i.value]),
    );
    const focus = document.activeElement?.id;
    board.innerHTML = html;
    old = html;
    for (const i of board.querySelectorAll("input"))
      if (values.has(i.id)) i.value = values.get(i.id);
    if (focus) document.getElementById(focus)?.focus({ preventScroll: true });
  }
}
function studentView() {
  const current = data.orders.find((o) => o.State !== "Collected");
  $(".hero").classList.toggle("compact", !!current);
  let html = "";
  if (current) {
    const s = data.slots.find((s) => s.slotId === current.Slot),
      ready = current.State === "Ready";
    html = `<article class="panel ticket"><div class="line">${pill(ready ? "Ready for pickup" : s.Delay ? "Running " + s.Delay + " min late" : "Reserved", !ready && s.Delay)}<span class="date">${date(s.startsAt)}</span></div>
 <h2>${ready ? "Come to Frostbite Kitchen" : s.Delay ? "Return at " + time(s.startsAt + 60 * s.Delay) : range(s)}</h2>
 <p>${s.Delay ? "Original window: " : "Pickup window: "}${range(s)} · 1 bowl</p>
 <div class="rule"><div class="tag">Your pickup code</div><strong>${current.Code}</strong></div>
 ${enabled ? pill("Alerts on") : button("Enable pickup alerts", "alert", "green")}
 <p class="date">Updates automatically. Show your code when your bowl is ready.</p></article>`;
  } else {
    const available = data.slots.some((s) => s.open && s.remaining > 0);
    html = `<div class="line"><h2>Choose a pickup window</h2><span class="date">${date(data.slots[0].startsAt)} · IST</span></div>
 <div class="grid">${data.slots
   .map((s) => {
     const can = s.open && s.remaining > 0;
     return `<div class="panel"><span class="time">${range(s)}</span>
 <div class="line rule">${pill(!s.open ? (s.Paused ? "Paused" : "Closed") : s.remaining ? s.remaining + " left" : "Full", !can || s.remaining === 1)}
 ${can ? button("Reserve →", "book:" + s.slotId, "primary") : ""}</div>
 ${s.Delay ? "<small>Updated pickup: " + time(s.startsAt + s.Delay * 60) + "</small>" : ""}</div>`;
   })
   .join(
     "",
   )}</div>${available ? "" : "<p>No windows available. Please check back soon.</p>"}`;
  }
  const past = data.orders.filter((o) => o.State === "Collected");
  return (
    html +
    (past.length
      ? "<h2>Booking history</h2>" +
        past
          .map(
            (o) =>
              `<div class="panel line"><b>Hot masala noodles · ${time(data.slots.find((s) => s.slotId === o.Slot).startsAt)}</b>${pill("Collected")}</div>`,
          )
          .join("")
      : "")
  );
}
function staffView() {
  const manager = me.role === "manager",
    kitchen = me.role === "kitchen";
  const cards = data.slots
    .map((s) => {
      const id = s.slotId,
        used = s.Capacity - s.remaining;
      const orders = data.orders.filter(
        (o) => o.Slot === id && o.State !== "Collected",
      );
      const prep = orders.filter((o) => o.State === "Reserved").length;
      const controls = manager
        ? `<label>Capacity (bowls)<div class="controls"><input type="number" min="${used}" max="999" value="${s.Capacity}" id="capacity${id}">${button("Save", "capacity:" + id)}${button(s.Paused ? "Resume" : "Pause", (s.Paused ? "resume:" : "pause:") + id, "green")}</div></label>`
        : kitchen
          ? `<label>Delay (minutes)<div class="controls"><input type="number" min="0" max="180" value="${s.Delay}" id="delay${id}">${button("Update time", "delay:" + id)}</div></label>`
          : "";
      const list = orders
        .filter((o) => (kitchen ? o.State === "Reserved" : o.State === "Ready"))
        .map(
          (o) =>
            `<div class="rule"><h3>${cap(o.Student)} · 1 bowl</h3><div class="controls">${kitchen ? button("Mark ready", "ready:" + o.Student, "green") : `<input class="code" aria-label="Pickup code for ${o.Student}" placeholder="Pickup code" id="code${o.Student}" maxlength="8">${button("Collect", "collect:" + o.Student, "primary")}`}</div></div>`,
        )
        .join("");
      return `<article class="panel"><div class="line"><h3>${range(s)}</h3>${pill(s.Paused ? "Paused" : !s.open ? "Closed" : !s.remaining ? "Full" : "Open", !s.open)}</div>
 <meter max="${s.Capacity || 1}" value="${used}"></meter>
 <p><b>${used} / ${s.Capacity} booked</b> · ${prep} to prepare · ${orders.length - prep} ready</p>
 <small>${s.Delay ? "Delayed · " + time(s.startsAt + s.Delay * 60) : "On schedule"}</small>
 <div class="rule">${controls}</div>${manager ? "" : list || '<p class="date">Queue clear</p>'}</article>`;
    })
    .join("");
  const events = data.events
    .map(
      (e) =>
        `<div class="rule"><b>${cap(e.Actor)} · ${cap(e.Action)}</b> · ${e.Change}<small>${time(e.At / 1000)} · ${e.Target.split("#")[1]}</small></div>`,
    )
    .join("");
  return `<div class="line"><h2>Pickup windows</h2><span class="date">${date(data.slots[0].startsAt)}</span></div><div class="grid">${cards}</div>${manager ? '<section class="panel"><h3>Activity history</h3>' + (events || "<p>No staff changes yet.</p>") + "</section>" : ""}`;
}
async function send(path, payload) {
  if (busy) return;
  busy = true;
  seq++;
  const isBook = path === "bookings",
    key = pendingKey();
  message("Saving…");
  try {
    if (isBook) localStorage.setItem(key, JSON.stringify(payload));
    const out = await api(path, payload);
    if (
      isBook &&
      JSON.parse(localStorage.getItem(key) || "null")?.requestId ===
        payload.requestId
    )
      localStorage.removeItem(key);
    message(
      isBook
        ? out.status === "REPLAYED"
          ? "Original booking recovered."
          : "Your bowl is reserved."
        : "Saved.",
    );
  } catch (e) {
    if (!e.status || e.status >= 500) {
      message("Confirmation pending. Retry safely.", () => send(path, payload));
      return;
    }
    if (
      isBook &&
      JSON.parse(localStorage.getItem(key) || "null")?.requestId ===
        payload.requestId
    )
      localStorage.removeItem(key);
    message(
      {
        ACTIVE_ORDER: "You already have a booking.",
        SLOT_FULL: "That window just filled. Choose another time.",
        SLOT_CLOSED: "That window is closed. Choose another time.",
      }[e.message] || e.message,
    );
  } finally {
    busy = false;
    await refresh();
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
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-do]");
  if (!b || busy) return;
  const [action, target] = b.dataset.do.split(":");
  try {
    if (action === "logout") {
      await api("logout", {});
      localStorage.removeItem("alerts");
      location.reload();
      return;
    }
    if (action === "alert") {
      await alertMe();
      return;
    }
    if (action === "book") {
      const previous = localStorage.getItem(pendingKey());
      const pending = previous && JSON.parse(previous);
      return send(
        "bookings",
        pending && data.slots.some((s) => s.slotId === pending.slotId)
          ? pending
          : { slotId: target, requestId: crypto.randomUUID() },
      );
    }
    const s = data.slots.find((s) => s.slotId === target);
    const o = data.orders.find(
      (o) => o.Student === target && o.State !== "Collected",
    );
    const payload = {
      ID: crypto.randomUUID(),
      Action: action,
      Target: s ? target : o.ID,
      Revision: (s || o).Revision,
    };
    if (s) {
      payload.Remaining = s.remaining;
      const field = document.getElementById(action + target);
      if (field) {
        if (!field.value || !field.reportValidity()) return;
        payload.Amount = Number(field.value);
      }
    } else {
      payload.Student = target;
      if (action === "collect") payload.Code = $("#code" + target).value;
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
