const $ = (q) => document.querySelector(q),
  board = $("#board"),
  login = $("#login"),
  nav = $("nav"),
  notice = $("#status");
const historyCursors = [];
let historyPage = 0, selectionNotice = false;
let me,
  data,
  busy = false,
  sessionChanged = false,
  seq = 0,
  refreshing = false,
  checkingBooking = false,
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

const range = (s) => {
  const start = time(s.startsAt);
  const end = time(s.endsAt);
  return (start.slice(-2) === end.slice(-2) ? start.slice(0, -3) : start) + "–" + end;
};
const button = (text, action, cls = "", context = "", description = "") =>
  `<button type="button" class="${cls}" data-do="${action}"${description ? ` aria-describedby="${description}"` : ""}${context ? ` aria-label="${esc(text + " · " + context)}"` : ""}>${text}</button>`;
const pill = (text, warm = false) =>
  `<span class="pill ${warm ? "warm" : ""}">${text}</span>`;
function message(text, retry, confirmation = false) {
  if (sessionChanged || (retrying && !retry)) return;
  selectionNotice = false;
  notice.toggleAttribute("data-confirmed", confirmation);
  notice.textContent = text;
  if (retry) {
    const b = document.createElement("button");
    b.textContent = "Retry";
    b.onclick = retry;
    notice.append(" ", b);
  }
}
function pendingLabel(control, text) {
  if (!control) return () => {};
  const original = control.textContent;
  control.setAttribute("aria-busy", "true");
  control.textContent = text;
  return () => {
    control.textContent = original;
    control.removeAttribute("aria-busy");
  };
}
function confirmPulse(element) {
  if (element?.animate && matchMedia("(prefers-reduced-motion: no-preference)").matches)
    element.animate([{boxShadow: "0 0 0 3px var(--pine)", offset: 0.4}], 340);
}
function reloadSession() {
  if (sessionChanged) return;
  sessionChanged = true;
  seq++;
  board.inert = true;
  board.replaceChildren();
  nav.replaceChildren();
  notice.textContent = "Session changed. Reloading…";
  location.reload();
}
async function api(path, input, method = "POST", uploadId) {
  if (sessionChanged) throw Error("Session changed");
  const publicForm = ["login", "register", "email-code", "reset-password"].includes(path);
  const res = await fetch("./api/" + path, {
    signal: AbortSignal.timeout(12000),
    cache: "no-store",
    ...(input
      ? {
          method,
          headers: {
            "Content-Type": uploadId ? input.type : "application/json",
            ...(uploadId ? { "X-Action-ID": uploadId } : {}),
            // Compare the displayed account with the authenticated cookie server-side.
            ...(publicForm ? {} : { "X-Canteen-Account": me.user }),
          },
          body: uploadId ? input : JSON.stringify(input),
        }
      : ["board", "menu"].includes(path) ? {headers: {
          "X-Canteen-Page": String(historyPage),
          ...(path === "board" && historyCursors[historyPage]
            ? {"X-Canteen-After": historyCursors[historyPage]} : {}),
        }} : {}),
  });
  if (path === "menu" && res.status === 403 && !input) return null;
  const out = await res.json().catch(() => null);
  if (res.ok && out === null) throw Error("Missing confirmation");
  if (!publicForm && (res.status === 401 ||
      (res.status === 409 && out?.error === "SESSION_CHANGED"))) {
    reloadSession();
    throw Error("Sign in again");
  }
  if (!res.ok)
    throw Object.assign(Error(out?.error || out?.status || "Try again"), {
      status: res.status,
      retryAfter: Number(res.headers.get("Retry-After")),
    });
  return out;
}
async function start() {
  // Only retry the initial read. Booking and account writes keep their
  // existing confirmation and recovery rules.
  message("Loading Canteen Slots…");
  const deadline = Date.now() + 120000;
  for (;;) {
    try {
      me = await api("session");
      notice.textContent = "";
      break;
    } catch (err) {
      if (![502, 503, 504].includes(err.status) && err.name !== "TimeoutError") throw err;
      if (Date.now() >= deadline) throw Error("The service is taking longer than expected.");
      const waiting = "Starting Canteen Slots… This may take about two minutes.";
      if (notice.textContent !== waiting) notice.textContent = waiting;
      await new Promise(resolve => setTimeout(resolve, 2000));
    }
  }
  if (me.staff) {
    document.title = "Canteen Slots · Canteen dashboard";
    $('meta[name="description"]').content =
      "Manage Frostbite Kitchen orders, daily stock and pickup windows.";
  }
  if (!me.user) {
    setupAuth();
    return;
  }
  nav.hidden = false;
  const account = me.displayName || (me.role === "canteen" ? "Operator" : cap(me.user));
  nav.innerHTML = `<b title="${esc(account)}">${esc(account)}</b> ${button("Sign out", "logout", "link")}`;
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
  if (!notice.textContent) message("Loading orders and menu…");
  await refresh();
}
function setupAuth() {
  $("main").classList.add("auth");
  $("#festival").hidden = true;
  const staff = me.staff;
  // Local student and staff listeners use paired ports ten apart.
  if (me.sharedOrigin || location.port) {
    const portal = new URL(me.sharedOrigin && !staff ? "/staff/" : "/", location.origin);
    if (!me.sharedOrigin) portal.port = Number(location.port) + (staff ? -10 : 10);
    const link = document.createElement("a");
    link.href = portal.href;
    link.textContent = staff ? "Student sign in" : "Staff sign in";
    nav.replaceChildren(link);
  }
  $("#hero").innerHTML = `<section class="hero ${staff ? "staff-welcome" : ""}">
    <div><b>${staff ? "Frostbite Kitchen" : "Canteen Slots"}</b>
    <h1>${staff ? "Staff dashboard" : "Winter fair pickup"}</h1>
    <p>${staff ? "Manage orders, stock and pickup times." : "Pick a dish and a time. Stay warm while we cook."}</p></div>${scene}</section>`;
  login.hidden = false;
  authView("login", false);
}

function authField(name, label, placeholder, autocomplete, type = "text") {
  const input = `<input id="auth-${name}" name="${name}" type="${type}" required
    placeholder="${placeholder}" autocomplete="${autocomplete}"
    ${name === "password" && autocomplete === "new-password" ? 'aria-describedby="password-help"' : ""}
    ${name === "user" || name === "email" ? 'autocapitalize="none" spellcheck="false"' : ""}>`;
  return `<div><label for="auth-${name}">${label}</label>${type === "password"
    ? `<div class="secret">${input}<button type="button" class="link" aria-controls="auth-${name}"
        aria-label="Show ${label.toLowerCase()}">Show</button></div>` : input}</div>`;
}

function demoHints() {
  if (!me.demo) return "";
  const users = !me.staff ? ["asha", "dev"] : ["canteen"];
  return `<details class="demo"><summary><strong>Local demo</strong>
    <span class="row">${users.map(cap).join(" or ")}<span>Show login details</span><em>Hide login details</em></span></summary>
    ${users.map(user => `<p data-demo="${user}">${user}: ${user}-snow26</p>`).join("")}
    </details>`;
}

function authView(view, moveFocus = true) {
  const register = !me.staff && me.registration === true;
  if (view !== "login" && !register) return;
  login.dataset.view = view;
  login.classList.toggle("success", view === "success");
  const heading = (title, copy) => `<div><h2 tabindex="-1">${title}</h2><p id="auth-note" role="status">${copy}</p></div>`;
  const submit = label => `<button class="primary" type="submit">${label}</button>`;
  const codeFields = () => authField("email", "College email", "you@college.edu", "email", "email") +
    '<button type="button" class="link" data-send-code>Send email code</button>' +
    authField("code", "Email code", "8 digits, valid for 10 minutes", "one-time-code");
  const passwords = () => '<small id="password-help">Use at least 8 characters, excluding spaces at the ends. The limit is 72 bytes. Some letters and emoji use several bytes.</small>' + authField("password", "Password", "At least 8 characters", "new-password", "password") +
    authField("confirmPassword", "Confirm password", "Re-enter your password", "new-password", "password");
  if (view === "reset") {
    login.innerHTML = heading("Reset password", "Send a code to your registered email, then enter a new password.") +
      codeFields() + passwords() + submit("Reset password") +
      '<button type="button" class="link" data-view="login">Back to sign in</button>';
  } else if (view === "success") {
    login.innerHTML = `${picture(dishArt(0))}<b>STUDENT ACCOUNT</b>
      ${heading("Account created", "Sign in with your college email to reserve your first meal.")}
      <button type="button" class="primary" data-view="login">Continue to sign in</button>`;
  } else if (view === "register") {
    login.innerHTML = heading("Create account", "For students only. All fields are required.") +
      (me.emailCodes ? "" : "<p>This preview does not verify email or student status. There is no password reset. Keep your password safe.</p>") +
      authField("fullName", "Full name", "Enter your full name", "name") +
      (me.emailCodes ? codeFields() : authField("email", "College email", "you@college.edu", "email", "email")) +
      authField("studentId", "Student ID or roll number", "Enter ID or roll number", "off") +
      passwords() +
      submit("Create account") +
      '<p class="switch">Already registered? <button type="button" class="link" data-view="login">Sign in</button></p>';
  } else {
    login.innerHTML = heading(me.staff ? "Staff sign in" : "Student sign in",
      me.staff ? "Manage orders and confirm pickups." : "Reserve a serving and track your pickup.") +
      authField("user", me.staff ? "Staff username" : register ? (me.demo ? "College email or demo username" : "College email") : "Student username",
        me.staff ? "Enter staff username" : register ? (me.demo ? "Enter email or username" : "Enter email") : "Enter student username", "username") +
      authField("password", "Password", "Enter your password", "current-password", "password") +
      submit(me.staff ? "Sign in as staff" : "Sign in") +
      (register ? '<p class="switch">New here? <button type="button" class="link" data-view="register">Create account</button></p>' : "") +
      (me.emailCodes ? '<button type="button" class="link" data-view="reset">Forgot password?</button>' : "") +
      demoHints();
  }
  if (moveFocus) login.querySelector("h2").focus();
}
function retryMessage(err) {
  const seconds = err.retryAfter > 0 ? err.retryAfter : 60;
  return `Too many attempts. Try again in ${seconds} ${seconds === 1 ? "second" : "seconds"}.`;
}
login.addEventListener("click", async e => {
  const control = e.target.closest("button");
  if (!control) return;
  if (control.hasAttribute("data-send-code")) {
    const email = login.elements.email;
    if (!email.validity.valid) {
      authErrors({}, "Enter a valid email address first.");
      email.focus();
      return;
    }
    const note = $("#auth-note");
    note.classList.remove("warn");
    note.textContent = "Sending code…";
    login.inert = true;
    try {
      const ok = await api("email-code", {email: email.value.trim(), purpose: login.dataset.view});
      if (ok !== true) throw Error();
      login.elements.code.value = "";
      control.textContent = "Send another code";
      note.textContent = "Check your email. The latest code expires in 10 minutes.";
    } catch (err) {
      authErrors({}, err.status === 429 ? retryMessage(err) : "Couldn’t send the code. Check your address and try again later.");
    } finally {
      login.inert = false;
      login.elements.code.focus();
    }
    return;
  }
  if (control.dataset.view) return authView(control.dataset.view);
  if (!control.hasAttribute("aria-controls")) return;
  const field = control.previousElementSibling;
  field.type = field.type === "password" ? "text" : "password";
  control.textContent = field.type === "password" ? "Show" : "Hide";
  control.setAttribute("aria-label", control.textContent + " " + field.labels[0].textContent.toLowerCase());
});

function authErrors(errors, summary = "Check the marked fields below.") {
  const note = $("#auth-note");
  note.textContent = summary;
  note.classList.add("warn");
  for (const [name, text] of Object.entries(errors)) {
    const field = login.elements[name];
    const error = document.createElement("small");
    error.className = "field-error";
    error.id = field.id + "-error";
    error.textContent = text;
    field.setAttribute("aria-invalid", "true");
    field.setAttribute("aria-describedby", field.name === "password" && $("#password-help") ? error.id + " password-help" : error.id);
    (field.closest(".secret") || field).after(error);
  }
  login.querySelector('[aria-invalid="true"]')?.focus();
}
login.onsubmit = async (e) => {
  e.preventDefault();
  if (login.inert) return;
  if (login.dataset.view === "success") return;
  const register = login.dataset.view === "register";
  const reset = login.dataset.view === "reset";
  if (register && (me.staff || !me.registration)) return;
  for (const field of login.querySelectorAll("[aria-invalid]")) {
    field.removeAttribute("aria-invalid");
    if (field.name === "password" && $("#password-help")) field.setAttribute("aria-describedby", "password-help");
    else field.removeAttribute("aria-describedby");
  }
  login.querySelectorAll(".field-error").forEach(el => el.remove());
  const values = Object.fromEntries(new FormData(login));
  const errors = {};
  const invalid = {
    INVALID_NAME: { fullName: "Enter your full name." },
    INVALID_EMAIL: { email: "Enter a complete college email address." },
    INVALID_STUDENT_ID: { studentId: "Enter a valid student ID or roll number." },
    INVALID_PASSWORD: { password: "Use at least 8 characters, excluding spaces at the ends." },
  };
  if (register) {
    for (const key of ["fullName", "studentId", "email"]) values[key] = values[key].trim();
    if (!values.fullName) Object.assign(errors, invalid.INVALID_NAME);
    if (!login.elements.email.validity.valid) Object.assign(errors, invalid.INVALID_EMAIL);
    if (!values.studentId) Object.assign(errors, invalid.INVALID_STUDENT_ID);
  }
  if (register || reset) {
    if (me.emailCodes) {
      values.email = values.email.trim();
      values.code = values.code.trim();
      if (!login.elements.email.validity.valid) Object.assign(errors, invalid.INVALID_EMAIL);
      if (!/^[0-9]{8}$/.test(values.code)) errors.code = "Enter the 8-digit code from your email.";
    }
    const bytes = new TextEncoder().encode(values.password).length;
    if (!bytes) errors.password = "Enter a password.";
    else if (bytes > 72)
      errors.password = `Your password uses ${bytes} of 72 allowed bytes. Shorten it or use fewer multi-byte characters.`;
    else if ([...values.password.trim()].length < 8)
      Object.assign(errors, invalid.INVALID_PASSWORD);
    if (!values.confirmPassword) errors.confirmPassword = "Confirm your password.";
    else if (values.password !== values.confirmPassword)
      errors.confirmPassword = "Passwords don’t match. Try again.";
    delete values.confirmPassword;
  } else {
    values.user = values.user.trim();
    if (!values.user) errors.user = me.staff ? "Enter your staff username." : me.demo ? "Enter your email or username." : me.registration ? "Enter your college email." : "Enter your student username.";
    if (!values.password) errors.password = "Enter your password.";
  }
  if (Object.keys(errors).length) return authErrors(errors);
  $("#auth-note").classList.remove("warn");
  $("#auth-note").textContent = reset ? "Resetting password…" : register ? "Creating account…" : "Signing in…";
  const restore = pendingLabel(login.querySelector("[type=submit]"), $("#auth-note").textContent);
  login.inert = true;
  try {
    const result = await api(reset ? "reset-password" : register ? "register" : "login", values);
    if (result !== true) throw Error("Unexpected response");
    if (reset) {
      authView("login", false);
      $("#auth-note").textContent = "Password changed. Sign in with your new password.";
      login.elements.user.value = values.email;
    } else if (register) {
      authView("success", false);
      confirmPulse(login);
    } else location.reload();
  } catch (err) {
    login.inert = false;
    if (err.status === 429) return authErrors({}, retryMessage(err));
    if (err.message === "INVALID_CODE")
      return authErrors({code: "Check the address and code, or request a new code."});
    if (reset && err.message === "RETRY_CODE") return authErrors({}, "Reset unavailable. Try again with the same code before it expires.");
    if (reset) return authErrors({}, "Reset unconfirmed. Try signing in or request a new code.");
    if (register && err.status === 400 && Object.hasOwn(invalid, err.message))
      return authErrors(invalid[err.message]);
    const summary = register && err.message === "ACCOUNT_EXISTS"
      ? "An account already exists. Sign in or check your details."
      : !register && err.status === 401
        ? "Check your account and password."
        : register && err.status === 403
          ? "Registration is unavailable here."
          : register
            ? "We couldn’t confirm registration. Check your connection and try signing in before registering again."
            : "Unable to confirm your request. Check your connection and try again.";
    authErrors({}, summary);
  } finally {
    restore();
    login.inert = false;
    if (document.activeElement === document.body) login.querySelector("h2")?.focus();
  }
};
function pendingKey() {
  return "pending:" + me.event + ":" + me.user;
}
function pendingBooking() {
  return JSON.parse(localStorage.getItem(pendingKey()) || "null");
}
function sameBooking(a, b) {
  return a && b && a.requestId === b.requestId && a.slotId === b.slotId &&
    a.itemId === b.itemId && a.itemVersion === b.itemVersion;
}
// A booking click must never double as consent to replay an earlier intent.
function reconcileBooking() {
  selected = null;
  board.inert = true;
  retrying = false;
  checkingBooking = true;
  message("Booking changed in another tab. Checking your orders…");
  // A read started before the other tab committed may not include its order.
  refreshing = false;
  return refresh();
}
function showPending(request) {
  selected = null;
  historyOpen = false;
  board.inert = true;
  board.replaceChildren();
  old = "";
  const slot = windowById(request.slotId);
  const item = itemById(request.itemId);
  const dish = item && item.itemVersion === request.itemVersion
    ? item.name : "original dish (menu may have changed)";
  const when = slot ? range(slot) + " IST" : "original pickup window";
  retrying = true;
  message(`An earlier reservation is unconfirmed: ${dish}, ${when}. Retry only this reservation before choosing again.`, () => {
    retrying = false;
    book(request, true);
  });
  notice.querySelector("button").focus();
}
async function book(request, replay = false) {
  if (busy || me.staff) return;
  // Serialize the check and write across same-origin tabs. Never replace a
  // different request or resurrect one another tab has already resolved.
  const reserve = () => {
    if (busy || retrying || checkingBooking || offline) return;
    const pending = pendingBooking();
    if (replay ? !sameBooking(request, pending) : pending)
      return reconcileBooking();
    if (!replay && (!selected || active() || board.inert ||
        (data.dynamic && (selected.itemId !== request.itemId ||
          selected.itemVersion !== request.itemVersion)))) {
      message("Your selection changed. Review the menu before reserving.");
      return refresh();
    }
    const control = board.querySelector(`[data-do="book:${CSS.escape(request.slotId)}"]`);
    return send("bookings", request, null, control);
  };
  if (navigator.locks) return navigator.locks.request(pendingKey(), reserve);
  return reserve();
}
async function changePage(page) {
  if (page > historyPage) historyCursors[page] = data.next;
  historyCursors.length = page + 1;
  historyPage = page;
  seq++;
  refreshing = false;
  await refresh();
  return !offline && !sessionChanged;
}
async function refresh() {
  if (sessionChanged || !me?.user || busy || retrying || refreshing) return;
  refreshing = true;
  const ticket = ++seq;
  try {
    let [fresh, menu] = await Promise.all([api("board"), api("menu")]);
    // An order completed while viewing older history moved to page one.
    // Retrieve its terminal state before clearing the active ticket.
    if (ticket === seq && historyPage && !me.staff && data && active() &&
        !fresh.orders.some(o => o.ID === active().ID)) {
      historyPage = 0;
      fresh = await api("board");
    }
    if (menu?.serviceDate && fresh.serviceDate && menu.serviceDate !== fresh.serviceDate)
      throw Error("Service date changed");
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
      reloadSession();
      return;
    }
    fresh.slots.sort((a, b) => a.startsAt - b.startsAt);
    fresh.orders.sort(
      (a, b) => b.Created - a.Created || a.ID.localeCompare(b.ID),
    );
    fresh.events.sort((a, b) => b.At - a.At);
    const firstLoad = !data;
    const previous = !me.staff && data && active();
    const previousDelay = previous && windowById(previous.Slot).Delay;
    data = fresh;
    if (previous) {
      const order = fresh.orders.find(o => o.ID === previous.ID);
      const slot = order && windowById(order.Slot);
      // Only retire a prior success. Errors and recovery actions take priority.
      if (notice.hasAttribute("data-confirmed") && order &&
          (order.State !== previous.State || slot.Delay !== previousDelay)) message("");
      // Keep announcements outside the replaced board, even while viewing history.
      if (order && finished(order)) {
        if (!active()) void clearPickupAlerts();
        $("#pickup-update").classList.toggle("collected", !active() && !historyOpen);
        $("#pickup-update").textContent = order.State === "Missed"
          ? "Pickup marked missed. You can book again. See booking history."
          : "Order collected. See booking history.";
      } else if (order?.State === "Ready" && previous.State !== "Ready")
        $("#pickup-update").textContent = "Your order is ready for pickup.";
      else if (order?.State === "Reserved" && slot.Delay !== previousDelay && !overdue(slot))
        $("#pickup-update").textContent = "Updated pickup time: " + time(slot.startsAt + slot.Delay * 60) + " IST.";
    } else if (!me.staff && active()) {
      if (selectionNotice) message("");
      $("#pickup-update").classList.remove("collected");
      $("#pickup-update").textContent = "";
    }
    const retryFocused = notice.contains(document.activeElement);
    if (offline || checkingBooking || (firstLoad && notice.textContent === "Loading orders and menu…")) {
      checkingBooking = false;
      offline = false;
      message("");
    }
    if (!me.staff) {
      const pending = pendingBooking();
      if (pending) {
        if (!fresh.orders.some(o => o.ID === pending.requestId))
          return showPending(pending);
        if (sameBooking(pending, pendingBooking()))
          localStorage.removeItem(pendingKey());
        selected = null;
        message("Original booking recovered.", null, true);
      }
    }
    board.inert = false;
    draw();
    if (retryFocused) focusHeading();
  } catch (e) {
    if (ticket === seq) {
      console.error(e);
      if (offline && notice.querySelector("button")) return;
      offline = true;
      const indicator = $("#connection");
      if (indicator) {
        indicator.textContent = navigator.onLine ? "Refresh failed" : "Offline";
        indicator.classList.add("warm");
        old = "";
      }
      $("#archiveDialog[open]")?.close();
      const interrupted = board.contains(document.activeElement);
      board.inert = true;
      message((navigator.onLine ? "Couldn’t refresh." : "You’re offline.") + " Times and availability may be outdated.", refresh);
      if (interrupted) notice.querySelector("button").focus();
    }
  } finally {
    if (ticket === seq) refreshing = false;
  }
}
async function bind(sub) {
  const { endpoint, keys } = sub.toJSON();
  if (await api("alerts", { endpoint, keys }) !== true) throw Error("Could not confirm alerts.");
  localStorage.setItem("alerts", me.user);
  enabled = true;
  draw();
}
async function clearPickupAlerts() {
  if (me.staff || !navigator.serviceWorker) return;
  try {
    const registration = await navigator.serviceWorker.getRegistration();
    if (!registration) return;
    for (const alert of await registration.getNotifications()) {
      if (alert.tag === "pickup" || alert.tag.startsWith("pickup:")) alert.close();
    }
  } catch {
    // Browser notification cleanup must not block sign-out or live tracking.
  }
}
const alertsAvailable = () => me.publicKey && window.PushManager && window.Notification && navigator.serviceWorker;
async function alertMe() {
  if (!alertsAvailable())
    throw Error(
      "Alerts are unavailable. Keep this page open for updates.",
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
  message("Pickup alerts enabled.", null, true);
  confirmPulse(notice);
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
const day = (slot) => {
  const date = data?.serviceDate;
  const stamp = slot?.startsAt ?? (date
    ? Date.UTC(+date.slice(0,4), +date.slice(4,6)-1, +date.slice(6)) / 1000
    : data?.slots[0]?.startsAt);
  return stamp ? fmt(stamp, {weekday: "short", day: "numeric", month: "short"}) + " · IST" : "Campus winter fair";
};
const upcoming = () => data.slots.filter(s => !data.upcoming || data.upcoming.includes(s.slotId));
const hours = () => !data.rolling ? "" : upcoming().length
  ? "10 AM–8 PM IST · Book before 7:45 PM."
  : "No more pickup windows today. Tomorrow’s pickups start at 10 AM IST.";
const schedule = () => data.rolling && upcoming().length
  ? '<p class="schedule">Up to five windows appear at a time, updated every 15 minutes.</p>' : "";
const itemById = (id) => data.items.find((i) => i.itemId === id);
const windowById = (id) => data.slots.find((s) => s.slotId === id);
const finished = o => ["Collected", "Missed"].includes(o.State);
const active = () => data.orders.find(o => !finished(o));
const overdue = s => (data.now ?? Date.now() / 1000) >= s.endsAt + s.Delay * 60;
const priceNote = '<p class="price-note" id="price-note">Prices for reference only. No payment here.</p>';
function pages() {
  if (!historyPage && !data.more) return "";
  return `<div class="row">${historyPage ? button("Newer", "page:" + (historyPage - 1), "soft") : ""}
    <span>Page ${historyPage + 1}</span>${data.more ? button("Older", "page:" + (historyPage + 1), "soft") : ""}</div>`;
}
let lastBanner,
  tab = "Orders",
  selected,
  historyOpen = false,
  editor,
  preview,
  retrying = false;
function hero(compact = false) {
  if (me.staff && me.user)
    return `<section class="hero compact staff"><h1>Frostbite Kitchen</h1><span>Staff dashboard</span>${scene}</section>`;
  return `<section class="hero ${compact ? "compact" : ""}"><div><b>Frostbite Kitchen</b><h1>Winter fair${compact ? "" : '<span class="wide"> kitchen</span>'}</h1><span>${day()}</span></div>${scene}</section>`;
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
    ? "." + item.image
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
  if (sessionChanged || !data) return;
  if (!me.staff && active()) selected = null;
  if (selected) {
    const fresh = itemById(selected.itemId);
    if (!fresh?.available || selected.itemVersion !== fresh.itemVersion) {
      message(
        !fresh?.available
          ? "That item is no longer available. Choose another dish."
          : "The menu changed. Review the item before booking.",
      );
      selectionNotice = true;
      selected = null;
    }
  }
  const banner = hero(!!selected || historyOpen || !!active());
  if (banner !== lastBanner) $("#hero").innerHTML = lastBanner = banner;
  const html = me.staff ? staffView() : studentView();
  if (html === old) return;
  const inputs = [...board.querySelectorAll("input[id]")].filter(
    (i) => i.value !== i.defaultValue,
  );
  const focused = document.activeElement;
  const action = focused?.dataset.do;
  const hadFocus = board.contains(focused);
  const expanded = [...board.querySelectorAll("details[open]")].map(d => d.id);
  // Keep the actual draft, including its FileList, through stock refreshes.
  const draft = editor && $("#edit");
  board.innerHTML = old = html;
  if (draft && $("#edit")) $("#edit").replaceWith(draft);
  for (const input of inputs) {
    const next = document.getElementById(input.id);
    if (input.type !== "file" && next && next.dataset.revision === input.dataset.revision)
      next.value = input.value;
  }
  for (const id of expanded) {
    const disclosure = document.getElementById(id);
    if (disclosure) disclosure.open = true;
  }
  if (hadFocus) {
    const next = focused.id
      ? document.getElementById(focused.id)
      : action && [...board.querySelectorAll("[data-do]")].find(
          (b) => b.dataset.do === action,
        );
    if (next && !next.disabled && next.getClientRects().length) {
      next.focus();
      if (focused.selectionStart != null && next.value === focused.value)
        next.setSelectionRange(focused.selectionStart, focused.selectionEnd, focused.selectionDirection);
    }
    else focusHeading();
  }
}
function focusHeading() {
  const heading = board.querySelector("h2");
  if (heading) {
    heading.tabIndex = -1;
    heading.focus();
  }
}
function navigate() {
  $("#pickup-update").classList.remove("collected");
  message("");
  old = "";
  draw();
  window.scrollTo(0, 0);
  focusHeading();
}
const title = (text, side = "", note = "") =>
  `<div class="title row"><div><h2>${esc(text)}</h2>${note ? `<p>${esc(note)}</p>` : ""}</div>${side}</div>`;
const orderName = (o) => esc(o.ItemName || "Masala noodles");
const orderInfo = (o) =>
  `<div class="row"><h3>${orderName(o)}</h3>${price(o.PricePaise)}</div><p>1 serving${o.DietaryLabel ? " · " + esc(o.DietaryLabel) : ""}</p>`;
function dishSummary(item, snapshot = false) {
  // Historical orders use their own details, never a later menu photo or price.
  const dish = snapshot ? { itemId: item.ItemID || "masala-noodles", name: item.ItemName } : item;
  return `<article class="panel summary">${photo(dish)}<div>${snapshot ? orderInfo(item) :
    `<h3>${esc(item.name)}</h3><p>1 serving · ${esc(item.dietaryLabel)} ${price(item.pricePaise)}</p>
     ${button("← Change item", "back", "link")}`}</div></article>`;
}
function description(i) {
  const copy = i.description || "";
  if (copy.length <= 90) return `<p>${esc(copy)}</p>`;
  return `<details id="details-${esc(i.itemId)}"><summary id="more-${esc(i.itemId)}" aria-label="Dish description · ${esc(i.name)}">Dish description</summary><p>${esc(copy)}</p></details>`;
}
function studentView() {
  if (historyOpen) {
    const past = data.orders.filter(finished);
    return (
      title("Booking history", button(active() ? "Back to pickup" : "Back to menu", "back", "link")) +
      '<div class="stack">' +
      (past
        .map(
          (o) =>
            `<article class="panel stack">${dishSummary(o, true)}<div class="row">${pill(o.State, o.State === "Missed")}<p>${range(windowById(o.Slot))} · ${day(windowById(o.Slot))}</p></div></article>`,
        )
        .join("") || "<p>No completed pickups yet.</p>") +
      "</div>" + pages()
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
      `<div class="pickup current-ticket"><div>
 ${title("Your pickup")}
 <article class="panel stack ticket${overdue(s) ? " late" : ready ? " ready" : ""}">
 <div class="rule">Pickup code<strong class="code">${esc(current.Code)}</strong></div>
 ${overdue(s) ? '<p class="warn">Pickup window passed. Check with Frostbite Kitchen before returning. Staff can resolve a missed pickup.</p>' : ""}
 <div>${pill(overdue(s) ? (ready ? "Ready · Window passed" : "Window passed") : ready ? "Ready for pickup" : s.Delay ? "Delayed by " + s.Delay + " min" : "Preparing", overdue(s) || (!ready && s.Delay))}
 <h3>${overdue(s) ? "Check with the counter" : ready ? "Your order is ready" : s.Delay ? "Return at " + time(s.startsAt + s.Delay * 60) : range(s)}</h3></div>
 <p>${ready && !overdue(s) ? "Show your code at Frostbite Kitchen." : day(s) + " · Frostbite Kitchen"}</p>
 ${s.Delay || ready || overdue(s) ? `<p>Original window · ${range(s)} · ${day(s)}</p>` : ""}
 <div class="tracking">${enabled ? pill("Alerts on") : alertsAvailable() ? button("Enable pickup alerts", "alert") : "<p>Pickup alerts unavailable.</p>"}
 <p>Tracking updates automatically while this page is open.</p></div></article>
 </div><div>${dishSummary(current, true)}${historyLink}</div></div>`
    );
  }
  if (selected) {
    return `<div class="pickup chooser">${dishSummary(selected)}<div>
      ${title("Choose a pickup time", "", day())}
      <p id="terms"><strong>Reserve confirms one serving immediately. No cancellations.</strong> You can book again after pickup or if staff mark it missed. They can do this only after the window ends, including any delay.</p>
      ${priceNote}
      <div class="stack">${upcoming().map((s) => {
        const can = s.open && s.remaining > 0;
        const label = !s.open ? (s.Paused ? "Paused" : "Closed") :
          !s.remaining ? "Full" : s.remaining === 1 ? "1 spot left" : s.remaining + " spots left";
        return `<article class="panel stack"><div class="row">
          <h3>${range(s)}</h3>${pill(label, !can || s.remaining === 1)}</div>
          ${s.Delay ? "<p>Updated pickup · " + time(s.startsAt + s.Delay * 60) + "</p>" : ""}
          ${can ? button("Reserve this window", "book:" + s.slotId, "", range(s) + (s.Delay ? " · Updated pickup " + time(s.startsAt + s.Delay * 60) : ""), "terms price-note") : ""}</article>`;
      }).join("")}</div>
      ${!upcoming().length || upcoming().some((s) => s.open && s.remaining) ? "" : "<p>No windows available. Check back soon.</p>"}
      <p class="schedule">${hours()}</p>${schedule()}
      </div></div>`;
  }
  return (
    title("Choose a dish", '<span class="sub">1 serving</span>') +
    (hours() ? `<p>${hours()}</p>` : "") +
    priceNote + '<div class="grid menu">' +
    (data.items
      .map(
        (i) => `<article class="panel food">${photo(i)}<div class="details">
 <div class="row"><h3>${esc(i.name)}</h3><span class="sub">${esc(i.dietaryLabel)}</span></div>${description(i)}
 <div class="row meta">${price(i.pricePaise)}
 <span class="${!i.available || (i.remaining != null && i.remaining <= 2) ? "warn" : ""}">${!i.available ? "" : i.remaining == null ? "" : i.remaining + " left today"}</span></div>
 ${i.available && !upcoming().length ? "<button disabled>Closed today</button>" : i.available ? button("Choose a time", "choose:" + i.itemId, "", i.name) : `<button disabled aria-label="Sold out · ${esc(i.name)}">Sold out</button>`}</div></article>`,
      )
      .join("") || "<p>The menu hasn’t opened yet.</p>") +
    "</div>" + schedule() +
    historyLink
  );
}

let lookup;
function pickupDesk() {
  const match = lookup?.match;
  return `<section class="panel stack desk">
    <form id="lookup" class="stack">
      <label for="code">Pickup code</label>
      <div class="row"><input id="code" required autocomplete="off" autocapitalize="characters"
        spellcheck="false" placeholder="8 characters" enterkeyhint="search">
      <button id="find-order" type="submit" ${lookup?.pending ? "disabled" : ""}>${lookup?.pending ? "Checking…" : "Find order"}</button></div>
    </form>
    <div role="status">${match ? `<div class="row"><div><h3>${esc(match.name)}</h3><p>1 × ${esc(match.item)}</p></div>
      ${button("Confirm pickup", "collect:" + match.student + "." + match.id)}</div>` : esc(lookup?.error || "")}</div>
  </section>`;
}
board.addEventListener("input", e => {
  if (e.target.id === "code" && lookup) {
    lookup = null;
    draw();
  }
});
async function findPickup() {
  if (busy || board.inert || lookup?.pending) return;
  message("");
  const request = {code: $("#code").value.trim().toUpperCase(), pending: true};
  // The submit button is disabled during lookup. Keep focus in the form.
  if (document.activeElement === $("#find-order")) $("#code").focus({preventScroll: true});
  lookup = request;
  draw();
  try {
    request.match = await api("pickup", {code: request.code});
  } catch (err) {
    request.error = err.status ? err.message : "Could not check the code. Try again.";
  }
  if (lookup !== request || sessionChanged) return;
  request.pending = false;
  draw();
  const field = $("#code");
  if (field && (document.activeElement === document.body || document.activeElement === field)) {
    field.focus({preventScroll: true});
    if (request.error) field.select();
  }
}
// Match the short reference in Activity. Disambiguate shared prefixes in the queue.
function orderReferences(orders) {
  const prefixes = new Map(), ids = new Map();
  for (const {ID} of orders) {
    const prefix = ID.slice(0, 8);
    prefixes.set(prefix, (prefixes.get(prefix) || 0) + 1);
    ids.set(ID, (ids.get(ID) || 0) + 1);
  }
  return ({ID, Student}) => {
    const prefix = ID.slice(0, 8);
    if (prefixes.get(prefix) === 1) return "Order " + prefix;
    return "Order " + ID + (ids.get(ID) > 1 ? " · " + Student : "");
  };
}
function staffView() {
  if (lookup?.match && !data.orders.some(o => o.ID === lookup.match.id &&
      o.Student === lookup.match.student && o.State === "Ready" && o.Revision === lookup.match.revision)) {
    lookup = {error: "Order changed. Check the code again."};
  }
  const operator = me.role === "canteen";
  const tabs = operator
    ? ["Orders", ...(data.dynamic ? ["Menu"] : []), "Controls", "Activity"]
    : me.role === "manager"
      ? ["Controls", "Activity"]
      : ["Orders"];
  if (!tabs.includes(tab)) tab = tabs[0];
  const nav =
    '<div class="tabs" role="group" aria-label="Kitchen views">' +
    tabs
      .map(
        (t) =>
          `<button data-do="tab:${t}" aria-pressed="${tab === t}">${t}</button>`,
      )
      .join("") +
    "</div>";
  if (tab === "Menu") return nav + (editor ? editView() : inventory());
  if (tab === "Activity") return nav + activity() + pages();
  const control = tab === "Controls";
  const dashboard = operator && !control;
  const activeOrders = data.orders.filter(o => !finished(o));
  const orderRef = orderReferences(activeOrders);
  const queues = new Map(data.slots.map(s => [s.slotId, {preparing: [], ready: []}]));
  // The board is newest first. Walk backwards for FIFO within each state.
  for (let i = activeOrders.length - 1; i >= 0; i--) {
    const order = activeOrders[i];
    const queue = queues.get(order.Slot);
    if (queue) (order.State === "Ready" ? queue.ready : queue.preparing).push(order);
  }
  const work = dashboard && data.slots.find(s => queues.get(s.slotId).preparing.length);
  return (
    nav +
    title(
      control ? "Pickup windows" : "Live orders",
      `<span id="connection" class="pill">Auto-refresh</span>`, control && upcoming().length ? hours() : "",
    ) +
    (!upcoming().length
      ? `<p class="service-day">${day()} · ${hours()}</p>` : "") +
    (dashboard ? pickupDesk() : "") +
    (work && work !== data.slots[0]
      ? button("Preparing · " + day(work) + " · " + range(work), "window:" + work.slotId, "soft work") : "") +
    (dashboard ? '<div class="stack dashboard">' : '<div class="grid">') +
    data.slots
      .map((s, index) => {
        const id = s.slotId,
          used = s.Capacity - s.remaining;
        const {preparing, ready} = queues.get(id);
        const orders = preparing.concat(ready);
        const windowLabel = day(s) + " · " + range(s);
        const closed = data.rolling && !data.upcoming.includes(id);
        const field = (label, action, value, min, max) => {
          const name = action + id;
          return `<div class="stack field"><label for="${name}">${label}</label>
            <div class="row"><input id="${name}" aria-label="${label} · ${windowLabel}" data-revision="${s.Revision}" type="number" min="${min}" max="${max}" value="${value}" required>
            ${button("Save", action + ":" + id, "soft", label + " · " + windowLabel)}</div></div>`;
        };
        const delayLimit = data.rolling ? Math.min(180, 1200 - Number(id.slice(-4,-2))*60 - Number(id.slice(-2))) : 180;
        const controls = (closed ? "<p>Bookings closed. Existing orders stay valid.</p>" : `
          ${button(s.Paused ? "Resume bookings" : "Pause bookings", (s.Paused ? "resume:" : "pause:") + id, s.Paused ? "" : "amber", windowLabel)}
          ${field("Capacity (servings)", "capacity", s.Capacity, used, 999)}`) + (overdue(s) ? "" : `
          ${field("Delay (minutes, max " + delayLimit + ")", "delay", s.Delay, 0, delayLimit)}
          <p>Pickup estimate · ${time(s.startsAt + s.Delay * 60)} IST</p>
          <small>Confirmed bookings stay valid.</small>`);
        const summary = `<div class="window-info"><div class="row"><h3><small>${day(s)}</small>${range(s)}</h3>${pill(closed ? "Closed" : s.Paused ? "Paused" : !s.open ? "Closed" : s.remaining ? s.remaining + " left" : "Full", s.Paused || !s.remaining)}</div>
          <p>${used} of ${s.Capacity} booked · ${preparing.length} preparing · ${ready.length} ready</p>
          ${s.Delay ? `<p class="warn">${s.Delay} min delay · ${time(s.startsAt + s.Delay * 60)} IST</p>` : ""}</div>`;
        if (control) return `<section class="panel stack">${summary}${controls}</section>`;
        const queue = orders
         .map((o) => {
           const ready = o.State === "Ready",
             key = o.Student + "." + o.ID,
             context = orderRef(o) + " · " + (o.ItemName || "Masala noodles") + " · " + windowLabel;
           return `<article tabindex="-1" id="order-${esc(key)}" class="stack order${ready ? " ready" : ""}"><div class="row"><h3>${orderName(o)}</h3>${pill(ready ? "Ready" : "Preparing", !ready)}</div>
 <p>${esc(orderRef(o))} · 1 serving${o.DietaryLabel ? " · " + esc(o.DietaryLabel) : ""} ${price(o.PricePaise)}</p>
 ${!ready && (operator || me.role === "kitchen") ? button("Mark ready", "ready:" + key, "", context) : ""}
 ${operator && overdue(s) ? button("Mark missed", "missed:" + key, "link warn", context) : ""}
 </article>`;
         })
         .join("") || "<p>No active orders in this window.</p>";
        const next = data.slots[index + 1];
        const jump = dashboard && next
          ? button("View " + time(next.startsAt) + " window", "window:" + next.slotId, "soft", day(next))
          : "";
        const sidebar = dashboard ? `<aside class="stack">
          <section class="panel stack"><h3>Window controls</h3>${controls}</section>
          ${s === data.slots[0] ? activity(true) : ""}
        </aside>` : "";
        return `<section class="window" id="window-${esc(id)}" tabindex="-1"><div class="stack">${summary}${queue}${jump}</div>${sidebar}</section>`;
      })
      .join("") +
    "</div>"
  );
}
function activity(recent = false) {
  const entries = recent ? data.events.slice(0, 3) : data.events;
  return (
    (recent ? '<section class="panel stack"><h3>Recent activity</h3>' : title("Activity") + '<section class="stack">') +
    (entries
      .map((e) => {
        let change = e.Change;
        const slot = /^SLOT#(\d{4})(\d{2})(\d{2})-(\d{2})(\d{2})$/.exec(e.Target);
        if (slot) change = slot[1] + "-" + slot[2] + "-" + slot[3] + " · " + slot[4] + ":" + slot[5] + " IST · " + change.replace(/ bowls$/, " servings");
        if (e.Target.startsWith("BOOKING#")) change = "Order " + e.Target.split("#").pop().slice(0, 8) + " · " + change;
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
        return `<article class="${recent ? "event" : "panel"}"><div class="row"><b>${esc(cap(e.Actor))} · ${esc(e.Action)}</b><small>${fmt(e.At / 1000, {day:"numeric",month:"short",year:"numeric"})} · ${time(e.At / 1000)} IST</small></div><p>${esc(change)}</p></article>`;
      })
      .join("") || "<p>Changes to orders and windows will appear here.</p>") +
    "</section>"
  );
}
function inventory() {
  const list = (archived) =>
    data.items
      .filter((i) => i.archived === archived)
      .map(
        (i) => `<article class="panel inventory">
 ${photo(i)}<div><h3>${esc(i.name)}</h3><p>${price(i.pricePaise)} · ${esc(i.dietaryLabel)}</p></div>
 <div class="meta ${!i.available || (i.remaining != null && i.remaining <= 2) ? "warn" : ""}">${archived ? "Archived · " : i.available ? "" : "Sold out · "}${i.remaining} of ${i.limit} left
 <meter aria-label="Stock remaining · ${esc(i.name)}" max="${i.limit || 1}" value="${i.remaining}"></meter></div>
 ${button(archived ? "Restore" : "Edit", (archived ? "restore:" : "edit:") + i.itemId, "soft", i.name)}</article>`,
      )
      .join("");
  const past = list(true);
  return (
    title(
      "Menu & stock",
      button("+ Add item", "add"),
      "Daily stock is shared across pickup windows · " + day(),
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
 <div class="row">${photo(i)}<div class="stack"><b>Item image</b>${button(i.image ? "Change image" : "Choose image", "pick", "soft")}<input hidden id="image" type="file" accept="image/png,image/jpeg,image/webp"><small>PNG, JPG or WebP · up to 4 MB, 8 megapixels and 4,096 pixels per side</small></div></div>
 <label>Item name<input name="name" required maxlength="120" value="${esc(i.name)}" placeholder="Chicken fried rice"></label>
 <label>Description<textarea name="description" rows="2" maxlength="600">${esc(i.description)}</textarea></label>
 <div class="grid pair">
 <label>Price (₹)<input name="price" required type="number" min="0" step="0.01" max="100000" value="${i.pricePaise == null ? "" : i.pricePaise / 100}"></label>
 <label>Dietary label<select name="diet">${[...new Set(["Veg", "Non-veg", i.dietaryLabel])].map((d) => `<option ${d === i.dietaryLabel ? "selected" : ""}>${esc(d)}</option>`).join("")}</select></label></div>
 <label>Daily stock limit<input type="number" required name="limit" min="${i.accepted}" max="1000000" value="${i.limit}"></label>
 <p id="estimate" aria-live="polite">${estimate(i.limit)}</p>
 <button type="submit">${i.itemId ? "Save changes" : "Publish item"}</button>
 ${i.itemId ? button(i.manualAvailable ? "Mark sold out" : "Reopen item", "manual", "amber") : ""}
 ${i.itemId ? button("Archive item", "confirmArchive", "link warn") : ""}</form><dialog id="archiveDialog" aria-labelledby="archiveTitle" aria-describedby="archiveNote"><section class="ticket panel stack"><h2 id="archiveTitle">Archive ${esc(i.name)}?</h2><p id="archiveNote">This hides the item from students. Existing orders stay valid. You can restore it from the menu.</p><button type="button" class="soft" data-do="cancelArchive" autofocus>Cancel</button>${button("Confirm archive", "archive", "amber")}</section></dialog>`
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

let editDate;
function dirtyEdit() {
  const form = $("#edit");
  return editor && form && (Array.from(form.querySelectorAll("input,textarea")).some(
    input => input.value !== input.defaultValue) || form.elements.diet.value !== editor.dietaryLabel);
}
function discardEdit() {
  return !dirtyEdit() || confirm("Discard your unsaved menu changes?");
}
function closeEdit() {
  clearPreview();
  editor = null;
}
// Recreate the form from the new version. Carry over only local changes,
// never stale availability, stock constraints, labels or photo previews.
function reviewDraft(base, latest) {
  const form = $("#edit");
  const values = {};
  const fields = [
    ["name", "Item name", "name"], ["description", "Description", "description"],
    ["price", "Price", "pricePaise"], ["diet", "Dietary label", "dietaryLabel"],
    ["limit", "Daily stock limit", "limit"],
  ];
  for (const [name, label, key] of fields) {
    const input = form.elements[name];
    const value = input.value;
    const current = key === "pricePaise" ? latest[key] / 100 : latest[key] ?? "";
    const initial = name === "diet" ? base.dietaryLabel : input.defaultValue;
    if (value === initial || value === String(current)) continue;
    if (base[key] !== latest[key] &&
        !confirm(label + " changed.\nCurrent: " + current + "\nDraft: " + value +
          "\nOK keeps your draft. Cancel uses the current value.")) continue;
    values[name] = value;
  }
  const fileInput = form.elements.image;
  const keepPhoto = fileInput.files.length && (base.image === latest.image ||
    confirm("The menu photo changed. OK keeps your selected file. Cancel uses the current photo."));
  clearPreview();
  editDate = data.serviceDate;
  editor = latest;
  form.remove();
  old = "";
  draw();
  const next = $("#edit");
  for (const [name, value] of Object.entries(values)) next.elements[name].value = value;
  if (keepPhoto) {
    next.elements.image.replaceWith(fileInput);
    fileInput.dispatchEvent(new Event("change", {bubbles: true}));
  }
  $("#estimate").textContent = estimate(Number(next.elements.limit.value));
  message("Draft retained. Check the details and stock before saving again.");
  focusHeading();
}
async function menuSave(i, fields, file, control = $("#edit [type=submit]")) {
  if (editor) {
    const latest = i.itemId ? itemById(i.itemId) : i;
    if (!latest || latest.archived) return message("Item no longer available. Copy your changes before leaving.");
    if (editDate !== data.serviceDate || latest.revision !== i.revision) {
      const details = latest.itemId
        ? [latest.name, latest.description, latest.dietaryLabel, "₹" + latest.pricePaise / 100,
          latest.accepted + " booked of " + latest.limit, latest.manualAvailable ? "Open" : "Sold out"].join(" · ")
        : "New item";
      if (!confirm("Menu changed. Current menu for " + day() + ":\n" + details +
          "\nKeep your draft for this version? Review it before saving again.")) return;
      return reviewDraft(i, latest);
    }
  }
  if (file) {
    try {
      const image = await createImageBitmap(file);
      const {width, height} = image;
      image.close();
      if (Math.max(width,height) > 4096) return message("Resize the photo to 4,096 pixels or less on each side.");
      if (width * height > 8000000) return message("Reduce the photo to 8 megapixels or less.");
    } catch { return message("Choose a readable JPEG, PNG or WebP photo."); }
    if (i !== editor || busy || $("#image")?.files[0] !== file) return;
  }
  const serviceDate = editor ? editDate : data.serviceDate;
  const payload = { actionId: crypto.randomUUID(), serviceDate, ...fields };
  if (i.itemId) payload.revision = i.revision;
  return send(
    i.itemId ? "menu/" + i.itemId : "menu",
    payload,
    file ? { file, id: crypto.randomUUID() } : null,
    control,
  );
}
board.addEventListener("submit", (e) => {
  e.preventDefault();
  if (e.target.id === "lookup") return findPickup();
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
  SERVICE_DATE_CHANGED: "The service day changed. Review today’s menu.",
  LIMIT_BELOW_ACCEPTED: "The limit must cover confirmed bookings.",
  INVALID_IMAGE: "Choose a valid PNG, JPEG or WebP file.",
  IMAGE_TOO_LARGE: "Use a photo up to 4 MB, 8 megapixels and 4,096 pixels per side.",
  INVALID_ITEM: "Check the item details and shorten any long text.",
};
function actionFeedback(path, payload) {
  if (path === "bookings") return ["Reserving…", "Your order is reserved."];
  if (path === "menu") return ["Publishing…", "Item published."];
  if (path.startsWith("menu/")) {
    if (payload.archived === true) return ["Archiving…", "Item archived."];
    if (payload.archived === false) return ["Restoring…", "Item restored."];
    if (payload.manualAvailable != null)
      return payload.manualAvailable ? ["Reopening…", "Item reopened."] : ["Updating…", "Item marked sold out."];
    return ["Saving…", "Menu item saved."];
  }
  switch (payload.Action) {
    case "missed": return ["Closing pickup…", "Pickup marked missed. The student can book again."];
    case "ready": return ["Marking ready…", "Order marked ready."];
    case "collect": return ["Verifying…", "Pickup verified. Order collected."];
    case "pause": return ["Pausing…", "Bookings paused for this window."];
    case "resume": return ["Resuming…", "Bookings resumed for this window."];
    default: return ["Saving…", "Saved."];
  }
}
async function send(path, payload, upload, control) {
  if (sessionChanged || busy) return;
  busy = true;
  seq++;
  refreshing = false; // A mutation invalidates the older read.
  board.inert = true;
  const isBook = path === "bookings",
    key = pendingKey();
  function forget() {
    if (isBook && sameBooking(payload, pendingBooking()))
      localStorage.removeItem(key);
  }
  const readyWindow = payload.Action === "ready" && control?.closest(".window")?.id;
  const setting = path === "action" && ["capacity", "delay"].includes(payload.Action)
    ? payload.Action : null;
  const saveButton = () => setting && board.querySelector(`[data-do="${setting}:${payload.Target}"]`);
  const [pending, success] = actionFeedback(path, payload);
  const restore = pendingLabel(control, pending);
  const context = setting && `${cap(setting)} for ${range(windowById(payload.Target))}`;
  let confirmed = false;
  message(setting ? `${context} · Saving…` : pending);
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
    if ((path === "action" && out !== true) ||
        (isBook && !["BOOKED", "REPLAYED"].includes(out.status)) ||
        (path.startsWith("menu") && !out.itemId))
      throw Error("Missing confirmation");
    confirmed = true;
    if (payload.Action === "collect") {
      lookup = null;
      if ($("#code")) $("#code").value = "";
    }
    forget();
    if (isBook) selected = null;
    if (isBook || path.startsWith("menu")) window.scrollTo(0, 0);
    if (path.startsWith("menu")) closeEdit();
    message(isBook && out.status === "REPLAYED" ? "Original booking recovered."
      : setting ? `${context} saved.` : success, null, true);
    if (!setting) confirmPulse(notice);
  } catch (e) {
    // The original owner must still be able to reconcile this request.
    if (sessionChanged) return;
    if (!e.status || e.status >= 500) {
      retrying = true;
      message("Waiting for confirmation. Retry the same request.", () => {
        retrying = false;
        if (isBook) book(payload, true);
        else send(path, payload, upload, control);
      });
      const retry = notice.querySelector("button");
      retry.disabled = true;
      setTimeout(() => {
        if (!retrying || !retry.isConnected) return;
        retry.disabled = false;
        if (document.activeElement === document.body) retry.focus();
      }, 2000);
      return;
    }
    forget();
    if (e.message.startsWith("ITEM_")) selected = null;
    if (editor && ["STALE_REVISION", "SERVICE_DATE_CHANGED"].includes(e.message))
      return message("Menu changed. Your draft is safe. Choose Save to review the latest menu.");
    message(failures[e.message] || e.message);
    if (isBook && e.message.startsWith("ITEM_")) selectionNotice = true;
  } finally {
    restore();
    busy = false;
    board.inert = true;
    if (!sessionChanged && !retrying) {
      await refresh();
      if (!offline && !sessionChanged) {
        // Refresh can replace the entire window, including the original button.
        const saved = saveButton();
        if (saved && confirmed && saved.getClientRects().length) confirmPulse(saved);
        if (document.activeElement === document.body) {
          if (confirmed && payload.Action === "collect") $("#code")?.focus();
          else if (confirmed && payload.Action === "ready") {
            // The completed row moves below the queue. Keep focus near the next task.
            const section = document.getElementById(readyWindow);
            if (section) (section.querySelector(".order:not(.ready)") || section).focus();
            else focusHeading();
          } else if (saved && saved.getClientRects().length) saved.focus({preventScroll: true});
          else focusHeading();
        }
      }
    }
  }
}
document.addEventListener("click", async (e) => {
  const b = e.target.closest("[data-do]");
  if (!b || (board.inert && board.contains(b))) return;
  e.preventDefault();
  if (busy || b.hasAttribute("aria-busy")) return;
  const [action, target] = b.dataset.do.split(":");
  try {
    if (action === "logout") {
      if (!discardEdit()) return;
      const restore = pendingLabel(b, "Signing out…");
      try {
        await api("logout", {});
      } catch {
        if (sessionChanged) return;
        restore();
        const warning = "Sign out failed. You may still be signed in.";
        if (retrying || offline) {
          if (!notice.querySelector(".logout-error")) {
            const error = document.createElement("p");
            error.className = "logout-error";
            error.textContent = warning;
            notice.prepend(error);
          }
        } else message(warning, refresh);
        return;
      }
      await clearPickupAlerts();
      localStorage.removeItem("alerts");
      location.reload();
      return;
    }
    if (action === "page") {
      if (await changePage(Number(target))) focusHeading();
      return;
    }
    if (action === "window") {
      const section = document.getElementById("window-" + target);
      section?.focus({ preventScroll: true });
      section?.scrollIntoView({ block: "start" });
      return;
    }
    if (action === "alert") {
      const restore = pendingLabel(b, "Enabling alerts…");
      try { await alertMe(); } finally { restore(); }
      return;
    }
    if (action === "choose") {
      selected = itemById(target);
      return navigate();
    }
    if (action === "back" || action === "history") {
      if (historyPage && !(await changePage(0))) return;
      historyOpen = action === "history";
      const dish = action === "back" && selected;
      selected = null;
      navigate();
      if (dish) board.querySelector(`[data-do="choose:${CSS.escape(dish.itemId)}"]`)?.focus();
      return;
    }
    if (action === "tab") {
      if (!discardEdit()) return;
      if (historyPage && !(await changePage(0))) return;
      closeEdit();
      lookup = null;
      tab = target;
      return navigate();
    }
    if (action === "add" || action === "edit") {
      editDate = data.serviceDate;
      editor = target
        ? itemById(target)
        : { accepted: 0, limit: 20, dietaryLabel: "Veg" };
      return navigate();
    }
    if (action === "pick") return $("#image").click();
    if (action === "confirmArchive") return $("#archiveDialog").showModal();
    if (action === "cancelArchive") return $("#archiveDialog").close();
    if (action === "archive") {
      if (!discardEdit()) return;
      $("#archiveDialog").close();
      return menuSave(editor, { archived: true }, null, $('[data-do="confirmArchive"]'));
    }
    if (action === "restore")
      return menuSave(itemById(target), { archived: false }, null, b);
    if (action === "manual") {
      if (dirtyEdit() && !confirm("Change availability and discard unsaved edits?"))
        return;
      return menuSave(editor, { manualAvailable: !editor.manualAvailable }, null, b);
    }
    if (action === "book") {
      if (!selected || me.staff) return;
      return await book({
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
      if (action === "missed") {
        const window = windowById(order.Slot);
        const orderRef = orderReferences(data.orders.filter(o => !finished(o)));
        if (!confirm(`Mark ${order.ItemName} (${day(window)} · ${range(window)}) missed for ${orderRef(order)}? This closes the ticket permanently. The serving remains used and the student can book again.`)) return;
      }
      if (action === "collect") {
        const match = lookup?.match;
        if (!match || match.id !== order.ID || match.student !== order.Student ||
            match.revision !== order.Revision || lookup.code !== $("#code").value.trim().toUpperCase())
          return message("Check the pickup code again.");
        payload.Code = lookup.code;
      }
    }
    await send("action", payload, null, b);
  } catch (err) {
    message(err.message);
  }
});
window.addEventListener("storage", (event) => {
  if (!me?.user || me.staff || event.key !== pendingKey() || busy) return;
  reconcileBooking();
});
start().catch(() => {
  message("Couldn’t connect to Canteen Slots. Check your connection or try again shortly.", () => location.reload());
  if (document.activeElement === document.body) notice.querySelector("button")?.focus();
});
setInterval(() => {
  if (!document.hidden) refresh();
}, 4000);
window.addEventListener("focus", refresh);
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) refresh();
});
