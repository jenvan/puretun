/* PureTun 公共壳 Service Worker：只缓存静态外壳，不缓存认证、API、私有内容或远程会话。 */
const BUILD = "__PURETUN_BUILD__";
const SHELL_CACHE = `puretun-shell-${BUILD}`;
const ASSET_CACHE = `puretun-assets-${BUILD}`;
// manifest 带用户签名的 scope_extensions，不能缓存静态副本。
const SHELL = ["/", "/offline.html", "/icons/bolt-192.png", "/icons/bolt-512.png"];

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches.open(SHELL_CACHE)
      .then((cache) => cache.addAll(SHELL.map((url) => new Request(url, { credentials: "omit" }))))
      .then(() => self.skipWaiting()),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches.keys().then((keys) => Promise.all(
      keys.filter((key) => !key.endsWith(BUILD)).map((key) => caches.delete(key)),
    )).then(() => self.clients.claim()),
  );
});

function isPrivatePath(pathname) {
  return pathname.startsWith("/api/") ||
    pathname.startsWith("/ws/") ||
    pathname.startsWith("/webhooks/") ||
    pathname.startsWith("/authorize") ||
    pathname.startsWith("/__puretun/");
}

self.addEventListener("fetch", (event) => {
  const request = event.request;
  if (request.method !== "GET") return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin || isPrivatePath(url.pathname)) return;

  if (request.mode === "navigate") {
    event.respondWith(
      fetch(request).catch(async () => {
        const cached = await caches.match("/");
        return cached || caches.match("/offline.html");
      }),
    );
    return;
  }

  const dest = request.destination;
  if (!["script", "style", "font", "image"].includes(dest)) return;
  event.respondWith(
    caches.match(request).then((cached) => cached || fetch(request).then((response) => {
      if (response.ok) {
        const copy = response.clone();
        caches.open(ASSET_CACHE).then((cache) => cache.put(request, copy));
      }
      return response;
    })),
  );
});
