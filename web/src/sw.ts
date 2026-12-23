/// <reference lib="webworker" />

// The file is compiled with the DOM library in scope, so a bare `self` resolves to `Window` — which
// has no `skipWaiting`, no `clients`, and none of the service-worker event maps. Declaring it here
// as the worker global is what makes the three `addEventListener` calls below typed correctly
// instead of needing a cast each. It is types only: nothing reaches the bundle.
declare const self: ServiceWorkerGlobalScope;

// Minimal service worker: the document always from the network, what the build names by its content
// (/assets/) from the cache, and the rest from the cache while a fresh copy is fetched behind it.
// This is ~2 KB minified vs. ~50 KB for Workbox's generated SW.

const HASH_FACTOR = 31;
const HASH_RADIX = 36;

// Shell assets to pre-cache on install. The PWA plugin injects the actual
// build manifest entries here via self.__WB_MANIFEST.
//
// `index.html` is EXCLUDED on purpose, and this is a real bug fix rather than a tidy-up:
//
//   * The document is what names the bundle (`assets/index-<hash>.js`). Cached, it keeps naming
//     the OLD hash, so the reader goes on running the previous build and every fix "does nothing".
//   * The server already sends it with `Cache-Control: no-store`, so a copy of it in the cache is
//     the one thing that outlives the build it came from.
//   * It is not even served at `/index.html` — the page is registered at `/` alone — so precaching
//     it made `cache.addAll` reject the WHOLE install on a 404, leaving the previous worker in
//     place forever. Measured: of 84 precache entries the served worker listed, `index.html` was
//     the only one that 404'd, and the cache stayed empty.
const manifest: { url: string; revision?: string | null }[] =
  (self as ServiceWorkerGlobalScope & { __WB_MANIFEST?: { url: string }[] })
    .__WB_MANIFEST ?? [];
const precacheAssets: string[] = manifest
  .map((e) => e.url)
  .filter((url: string) => !isDocument(url));

// The cache is named after the build: a hash of the manifest, which holds the bundle's name (it
// changes with any script of the page) and the revision of every file whose name does not. Each new
// build thus starts a cache of its own and `activate` deletes every other shell cache, so the files
// of past builds do not pile up and a broken worker leaves nothing for the next one to match.
const SHELL_PREFIX = "motita-shell-";
const SHELL_CACHE = SHELL_PREFIX + hashOf(JSON.stringify(manifest));

/** A short hash of a text: it only has to differ from one build to the next. */
function hashOf(text: string): string {
  let h = 0;
  for (let i = 0; i < text.length; i++) {
    h = (Math.imul(h, HASH_FACTOR) + text.charCodeAt(i)) >>> 0;
  }
  return h.toString(HASH_RADIX);
}

/** The shell document, under any of the names the build might give it. */
function isDocument(url: string): boolean {
  const path = url.split("?")[0];
  return (
    path === "/" ||
    path === "" ||
    path.endsWith("/index.html") ||
    path === "index.html"
  );
}

self.addEventListener("install", (event: ExtendableEvent) => {
  event.waitUntil(
    caches.open(SHELL_CACHE).then((cache) =>
      // One `cache.add` per file instead of a single `cache.addAll`. `addAll` is all-or-nothing:
      // a single entry that 404s rejects the install, the new worker never activates, and the
      // browser keeps serving the previous shell — which is indistinguishable, from the outside,
      // from "the change did not work". Here a single miss costs one file, and the gate
      // (`TestTheServiceWorkerPrecachesOnlyWhatIsServed`) is what forbids the miss.
      Promise.all(
        precacheAssets.map((url) => cache.add(url).catch(() => undefined)),
      ),
    ),
  );
  self.skipWaiting();
});

self.addEventListener("activate", (event: ExtendableEvent) => {
  event.waitUntil(
    caches.keys().then((keys) =>
      Promise.all(
        // Only the shell's: the local voices and listening models the page keeps (hundreds of
        // MB, see localVoiceCore's VOICE_CACHE) outlive every update of the page.
        keys
          .filter((k) => k.startsWith(SHELL_PREFIX) && k !== SHELL_CACHE)
          .map((k) => caches.delete(k)),
      ),
    ),
  );
  self.clients.claim();
});

self.addEventListener("fetch", (event: FetchEvent) => {
  const url = new URL(event.request.url);

  // Never cache API calls — the gateway is the source of truth — nor answer a request that asks for
  // the network itself: the page reads "/" that way to learn that the gateway was updated.
  if (
    url.pathname.startsWith("/v1/") ||
    event.request.method !== "GET" ||
    event.request.cache === "no-store"
  ) {
    return;
  }

  // The document: always the network, with the cache only as an offline fallback.
  //
  // Cache-first here is what turns a deploy into a no-op. The shell is a 2 KB file that names
  // every other asset by hash, so holding it means holding the whole previous build; the reader
  // reloads, gets the same HTML, the same bundle, and the same bug. The server's `no-store` on
  // this file says the same thing, and this is the worker agreeing with it rather than overriding
  // it.
  if (event.request.mode === "navigate") {
    event.respondWith(
      fetch(event.request)
        .then((response) => {
          // A successful navigation refreshes the offline copy. `response.ok` matters: caching a
          // 404 or a 500 would make the next offline visit show that error as if it were the app.
          event.waitUntil(keep("/", response));
          return response;
        })
        .catch(() =>
          caches.match("/").then((cached) => cached ?? Response.error()),
        ),
    );
    return;
  }

  event.respondWith(
    caches.match(event.request).then((cached) => {
      // The build names these by content hash (`index-DDsmlomn.js`), so a cache hit is by
      // construction the file that was asked for: the name changes whenever the bytes do.
      if (cached && url.pathname.startsWith("/assets/")) {
        return cached;
      }
      // Every other file keeps its name when its content changes (theme-init.js, the icons, the
      // fonts), so the copy answers at once and the next visit gets what the server has now.
      const fresh = fetch(event.request).then((response) => {
        event.waitUntil(keep(event.request, response));
        return response;
      });
      if (cached) {
        event.waitUntil(fresh.catch(() => undefined));
      }
      return cached ?? fresh;
    }),
  );
});

// keep stores a copy of an answer. An error is not kept: the next offline visit would show it as if
// it were the file. A copy that cannot be stored (no space left) costs the cache, not the answer.
function keep(request: Request | string, response: Response): Promise<void> {
  if (!response.ok) {
    return Promise.resolve();
  }
  const copy = response.clone();
  return caches
    .open(SHELL_CACHE)
    .then((cache) => cache.put(request, copy))
    .catch(() => undefined);
}

// A push from the gateway (a CI that ended, sent while the page may be closed): the notification
// it describes. The page tells the same news with its own toast, so a window on screen is left to
// it; a browser only lets a push go unshown while one of its windows is in front. The test from
// the settings is always shown: it is sent from that very window.
self.addEventListener("push", (event: PushEvent) => {
  let m: { title?: string; body?: string; tag?: string; url?: string } = {};
  try {
    m = event.data?.json() ?? {};
  } catch {
    m = { title: event.data?.text() };
  }
  event.waitUntil(
    self.clients
      .matchAll({ type: "window", includeUncontrolled: true })
      .then((list) => {
        if (
          m.tag !== "motita-test" &&
          list.some((c) => c.visibilityState === "visible")
        ) {
          return undefined;
        }
        return self.registration.showNotification(m.title || "Motita", {
          body: m.body,
          tag: m.tag,
          icon: "/icon-192.png",
          badge: "/badge-96.png",
          data: { url: m.url || "/" },
        });
      }),
  );
});

// A tap on a notification (a CI that ended) brings the app back on the session it is about: the
// open window is focused and told which one, or a new one opens there.
self.addEventListener("notificationclick", (event: NotificationEvent) => {
  event.notification.close();
  const url: string = event.notification.data?.url || "/";
  event.waitUntil(
    self.clients
      .matchAll({ type: "window", includeUncontrolled: true })
      .then((list) => {
        const open = list[0];
        if (open) {
          open.postMessage({ type: "motita-open", url });
          return open.focus().then(() => undefined);
        }
        return self.clients.openWindow(url).then(() => undefined);
      }),
  );
});

// renewedSubscription is the subscription that replaces a lapsed one: the browser's own when it
// made one, else a new one with the old options, else none.
function renewedSubscription(event: {
  oldSubscription?: PushSubscription | null;
  newSubscription?: PushSubscription | null;
}): Promise<PushSubscription | null> {
  if (event.newSubscription) {
    return Promise.resolve(event.newSubscription);
  }
  const options = event.oldSubscription?.options;
  if (options) {
    return self.registration.pushManager.subscribe(options);
  }
  return Promise.resolve(null);
}

// workerLang is the language the gateway writes this device's notifications in.
function workerLang(): "es" | "en" {
  if (self.navigator.language.startsWith("es")) {
    return "es";
  }
  return "en";
}

// The browser renewed the subscription on its own (it does, now and then): the gateway is handed
// the new one, so the notifications keep arriving. The page's cookie goes with the request.
self.addEventListener("pushsubscriptionchange", ((
  event: ExtendableEvent & {
    oldSubscription?: PushSubscription | null;
    newSubscription?: PushSubscription | null;
  },
) => {
  event.waitUntil(
    renewedSubscription(event).then((sub) => {
      if (!sub) {
        return undefined;
      }
      return fetch("/v1/push/subscriptions", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          ...sub.toJSON(),
          lang: workerLang(),
        }),
      }).then(() => undefined);
    }),
  );
}) as EventListener);
