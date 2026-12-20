// A same-tag update can leave the earlier estimate visible on Android.
// Publish first so a failed replacement cannot erase the last working alert.
let pending = Promise.resolve();
async function showPickup(body) {
  const previous = await self.registration.getNotifications().catch(() => []);
  await self.registration.showNotification("Canteen Slots · Frostbite Kitchen", {
    body,
    tag: "pickup:" + crypto.randomUUID(),
  });
  for (const alert of previous) {
    if (alert.tag === "pickup" || alert.tag.startsWith("pickup:")) alert.close();
  }
}
self.addEventListener("push", (event) => {
  const body = event.data?.text() || "Check your pickup time.";
  const next = pending.then(() => showPickup(body));
  pending = next.catch(() => {});
  event.waitUntil(next);
});
self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  event.waitUntil(clients.openWindow("/"));
});
