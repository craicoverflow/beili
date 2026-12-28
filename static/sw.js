// Béilí service worker: network only, no caching.
// Pages sit behind an auth proxy and mutate constantly; caching HTML would
// risk serving stale meal plans or login redirects.
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));
self.addEventListener("fetch", (e) => {
  e.respondWith(fetch(e.request));
});
