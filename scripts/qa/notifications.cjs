// Exercise the real worker with a browser that ignores same-tag replacements.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const { randomUUID } = require("node:crypto");
const handlers = {};
const visible = new Map();
function add(tag, body) {
  visible.set(tag, {tag, body, close: () => visible.delete(tag)});
}
const registration = {
  async getNotifications() { return [...visible.values()]; },
  async showNotification(title, {tag, body}) {
    if (body === "fail") throw Error("display failed");
    if (!visible.has(tag)) add(tag, body);
  },
};
let opened;
vm.runInNewContext(fs.readFileSync(__dirname + "/../../web/sw.js", "utf8"), {
  self: {registration, addEventListener(name, fn) { handlers[name] = fn; }},
  crypto: {randomUUID}, clients: {async openWindow(path) { opened = path; }},
});
function dispatch(name, event) {
  let work;
  handlers[name]({...event, waitUntil(promise) { work = promise; }});
  assert(work);
  return work;
}
const push = text => dispatch("push", {data: {text: () => text}});
const bodies = () => [...visible.values()].map(n => n.body);
(async () => {
  add("other", "unrelated");
  add("pickup", "old estimate");
  await push("delay");
  assert.deepEqual(bodies(), ["unrelated", "delay"]);
  await assert.rejects(push("fail"), /display failed/);
  assert.deepEqual(bodies(), ["unrelated", "delay"]);
  await Promise.all([push("revised delay"), push("ready")]);
  assert.deepEqual(bodies(), ["unrelated", "ready"]);
  await dispatch("notificationclick", {notification: [...visible.values()].at(-1)});
  assert.equal(opened, "/");
  assert.deepEqual(bodies(), ["unrelated"]);
  console.log("PASS pickup replacement, display failure, rapid updates and click");
})();
