// The change feed: the page re-reads the projects or the sessions when the gateway says they
// changed, both when the feed (re)connects and when the tab is shown again, falls back to the
// projects' own stream on a gateway without the combined one, and stops with the page or without
// a login.
// Run with: node --test web/src/__tests__/cov-projects-feed.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { installDom, load, settle } from "./cov-settings-helpers.mjs";

installDom("http://localhost/");

const { useChangeFeed, FEED_FRESH_MS } = await load("useProjectFeed.ts");
const { keepRows, sessionFeed, whenVisible } = await load("poll.ts");
const { h, render } = await import("preact");

// feedResponse is a stream whose frames the test pushes one by one.
function feedResponse() {
  let controller;
  const body = new ReadableStream({
    start(c) {
      controller = c;
    },
  });
  const enc = new TextEncoder();
  return {
    res: { ok: true, body },
    push: (text) => controller.enqueue(enc.encode(text)),
    end: () => controller.close(),
  };
}

function mount(
  api,
  fetchProjects,
  authOk = true,
  fetchSessions = async () => {},
) {
  function Harness() {
    useChangeFeed(api, fetchProjects, fetchSessions, authOk);
    return null;
  }
  const root = document.createElement("div");
  document.body.appendChild(root);
  render(h(Harness), root);
  return async () => {
    render(null, root);
    await settle();
  };
}

const later = (ms = 30) => new Promise((r) => setTimeout(r, ms));

test("an event re-reads the projects, a comment does not", async () => {
  const feed = feedResponse();
  const asked = [];
  let reads = 0;
  const off = mount(
    async (path, init) => {
      asked.push([path, init?.signal instanceof AbortSignal]);
      return feed.res;
    },
    async () => {
      reads++;
    },
  );
  await later();
  assert.deepEqual(asked[0], ["/v1/events", true]);
  assert.equal(
    reads,
    0,
    "a first connect right after start-up has nothing new to read",
  );
  feed.push(": keepalive\n\n");
  await later();
  assert.equal(reads, 0);
  feed.push('id: 0\nevent: projects\ndata: {"changed":true}\n\n');
  await later();
  assert.equal(reads, 1);
  await off();
});

test("the tab coming back reads the projects, a hidden one does not", async () => {
  const feed = feedResponse();
  let reads = 0;
  const off = mount(
    async () => feed.res,
    async () => {
      reads++;
    },
  );
  await later();
  const base = reads;
  let state = "hidden";
  Object.defineProperty(document, "visibilityState", {
    configurable: true,
    get: () => state,
  });
  document.dispatchEvent(new window.Event("visibilitychange"));
  assert.equal(reads, base);
  state = "visible";
  document.dispatchEvent(new window.Event("visibilitychange"));
  assert.equal(reads, base + 1);
  await off();
});

// Audit F168: a browser gives one HTTP/1.1 server six connections for all its tabs, so a hidden tab
// that kept its own could leave none for the one being looked at.
test("a hidden tab lets its connection go, and follows again when it is shown", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let state = "hidden";
  Object.defineProperty(document, "visibilityState", {
    configurable: true,
    get: () => state,
  });
  const show = async (next) => {
    state = next;
    document.dispatchEvent(new window.Event("visibilitychange"));
    await settle();
  };
  const signals = [];
  let reads = 0;
  // Like fetch, the fake answers with a stream that fails when its request is aborted.
  const api = async (_path, { signal }) => {
    signals.push(signal);
    const body = new ReadableStream({
      start: (c) =>
        signal.addEventListener("abort", () => c.error(new Error("aborted"))),
    });
    return { ok: true, body };
  };
  const off = mount(api, async () => {
    reads++;
  });
  await settle();
  assert.equal(signals.length, 0, "a tab opened in the background waits");

  await show("visible");
  assert.equal(signals.length, 1);
  assert.equal(sessionFeed.live, true);
  assert.equal(reads, 1, "shown: read once, not again by the connect");

  await show("hidden");
  assert.equal(signals[0].aborted, true);
  assert.equal(sessionFeed.live, false);
  t.mock.timers.tick(60_000);
  await settle();
  assert.equal(signals.length, 1, "hidden: it does not listen again");
  assert.equal(reads, 1);

  await show("visible");
  assert.equal(signals.length, 2);
  assert.equal(sessionFeed.live, true);
  assert.equal(reads, 2, "what changed meanwhile is read on return");
  await off();
  assert.equal(signals[1].aborted, true);
});

test("a dropped feed is listened to again, a refused one too, and none while signed out", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const answers = [
    { ok: false, body: null },
    "boom",
    { ok: true, body: new ReadableStream({ start: (c) => c.close() }) },
  ];
  let calls = 0;
  const api = async () => {
    const a = answers[calls++];
    if (a === "boom") {
      throw new Error("offline");
    }
    return a ?? { ok: false, body: null };
  };
  const off = mount(api, async () => {});
  await settle();
  assert.equal(calls, 1);
  for (let i = 2; i <= 3; i++) {
    t.mock.timers.tick(5000);
    await settle();
    assert.equal(calls, i);
  }
  await off();
  t.mock.timers.tick(60_000);
  await settle();
  assert.equal(calls, 3, "unmounting stops the retries");

  const signedOut = mount(api, async () => {}, false);
  await settle();
  assert.equal(calls, 3, "no feed without a login");
  await signedOut();
});

test("the sessions are read on their own event only", async () => {
  const feed = feedResponse();
  let projects = 0;
  let sessions = 0;
  const off = mount(
    async () => feed.res,
    async () => {
      projects++;
    },
    true,
    async () => {
      sessions++;
    },
  );
  await later();
  assert.deepEqual(
    [projects, sessions],
    [0, 0],
    "a fresh first connect reads nothing",
  );
  feed.push('id: 0\nevent: sessions\ndata: {"changed":true}\n\n');
  await later();
  assert.deepEqual([projects, sessions], [0, 1]);
  feed.push('id: 0\nevent: projects\ndata: {"changed":true}\n\n');
  await later();
  assert.deepEqual([projects, sessions], [1, 1]);
  assert.equal(
    sessionFeed.live,
    true,
    "the combined stream stands in for the session poll",
  );
  feed.end();
  await later();
  assert.equal(sessionFeed.live, false, "a dropped stream hands the poll back");
  await off();
  assert.equal(sessionFeed.live, false);
});

test("a gateway without the combined stream is followed on the projects' own", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const asked = [];
  const off = mount(
    async (path) => {
      asked.push(path);
      return { ok: false, status: 404, body: null };
    },
    async () => {},
  );
  await settle();
  t.mock.timers.tick(5000);
  await settle();
  assert.deepEqual(asked, ["/v1/events", "/v1/projects/events"]);
  await off();
});

// Audit W10: start-up already read both lists, so only a slow first connect or a reconnect, which
// may have missed a change, reads them again.
test("a slow first connect and every reconnect read both lists", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout", "Date"] });
  const feeds = [feedResponse(), feedResponse()];
  let n = 0;
  let reads = 0;
  const off = mount(
    async () => {
      if (n === 0) {
        t.mock.timers.tick(FEED_FRESH_MS);
      }
      return feeds[n++].res;
    },
    async () => {
      reads++;
    },
    true,
    async () => {
      reads++;
    },
  );
  await settle();
  assert.equal(reads, 2, "a first connect 2 s late reads both");
  feeds[0].end();
  await settle();
  t.mock.timers.tick(5000);
  await settle();
  assert.equal(n, 2);
  assert.equal(reads, 4, "a reconnect reads both");
  await off();
});

// Audit W11: the settings polls skip their tick while the tab is hidden.
test("whenVisible runs a tick only while the tab is on screen", () => {
  let state = "hidden";
  Object.defineProperty(document, "visibilityState", {
    configurable: true,
    get: () => state,
  });
  let runs = 0;
  const tick = whenVisible(() => runs++);
  tick();
  assert.equal(runs, 0);
  state = "visible";
  tick();
  assert.equal(runs, 1);
});

test("a list read again keeps the rows that did not change", () => {
  const prev = [
    { id: "a", title: "A" },
    { id: "b", title: "B" },
  ];
  const copy = (l) => structuredClone(l);
  assert.equal(keepRows(prev, copy(prev)), prev, "nothing changed: same list");
  const next = keepRows(prev, [
    { id: "a", title: "A" },
    { id: "b", title: "B2" },
    { id: "c", title: "C" },
  ]);
  assert.equal(next[0], prev[0]);
  assert.deepEqual(next[1], { id: "b", title: "B2" });
  assert.equal(next[2].id, "c");
  // A new order, or a row that left, is a new list of the same rows.
  const turned = keepRows(prev, copy(prev).reverse());
  assert.deepEqual(turned, [prev[1], prev[0]]);
  assert.equal(turned[0], prev[1]);
  const fewer = keepRows(prev, copy(prev.slice(0, 1)));
  assert.notEqual(fewer, prev);
  assert.equal(fewer[0], prev[0]);
});
