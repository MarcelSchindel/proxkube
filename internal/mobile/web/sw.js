// Service worker: opens the app without a connection and shows notifications.
const CACHE = "shell";
const SHELL = ["/", "/app.css", "/app.js", "/icon-192.png"];

self.addEventListener("install", (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting()));
});
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));

// network first, so a new version shows up at once; the cache is for offline
self.addEventListener("fetch", (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== "GET" || !SHELL.includes(url.pathname)) return;
  e.respondWith(
    fetch(e.request).then((res) => {
      if (res.ok) {
        const copy = res.clone();
        e.waitUntil(caches.open(CACHE).then((c) => c.put(url.pathname, copy)));
      }
      return res;
    }).catch(async () => (await caches.match(url.pathname)) || Response.error()),
  );
});

self.addEventListener("push", (e) => {
  let m = {};
  try { m = e.data.json(); } catch { /* show a plain notification */ }
  e.waitUntil(self.registration.showNotification(m.title || "proxkube", { body: m.body || "", icon: "/icon-192.png" }));
});
self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  e.waitUntil(self.clients.matchAll({ type: "window" }).then((w) => (w.length ? w[0].focus() : self.clients.openWindow("/"))));
});
