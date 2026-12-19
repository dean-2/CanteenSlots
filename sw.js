self.addEventListener("push", (event) => {
  event.waitUntil(
    self.registration.showNotification("Canteen Slots · Frostbite Kitchen", {
      body: event.data?.text() || "Check your pickup time.",
      tag: "pickup",
      renotify: true,
    }),
  );
});
self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  event.waitUntil(clients.openWindow("/"));
});
