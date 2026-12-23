// The app's hub (appHub.ts): a component reads the store through it and draws again only when a
// value it read changed; the store's functions reach it as stand-ins that call the latest one.
// Run with: node --test web/src/__tests__/cov-apphub.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { installDom, source } from "./cov-stream-helpers.mjs";

installDom();

const { useHub, useHubStore, useHubValue, makeHub, stale } =
  await source("appHub.ts");
const { h, render, createContext } = await import("preact");
const { act } = await import("preact/test-utils");

const Ctx = createContext(null);

// mount draws a host that owns the store (as MachineApp does) and readers under it.
async function mount(first, readers) {
  const ctl = { store: first, draws: {} };
  const { useState } = await import("preact/hooks");
  function App() {
    const [store, setStore] = useState(first);
    ctl.setStore = setStore;
    const hub = useHub(store);
    ctl.hub = hub;
    return h(
      Ctx.Provider,
      { value: hub },
      readers.map((R) => h(R, { key: R.name })),
    );
  }
  const root = document.createElement("div");
  document.body.appendChild(root);
  await act(() => render(h(App, {}), root));
  ctl.root = root;
  ctl.set = async (next) => {
    ctl.store = next;
    await act(() => ctl.setStore(next));
  };
  ctl.done = async () => {
    await act(() => render(null, root));
    root.remove();
  };
  return ctl;
}

// reader is a memoised component that counts its draws and runs `read` on the store.
async function reader(name, read, draws) {
  const { memo } = await import("preact/compat");
  const C = memo(function C() {
    const s = useHubStore(Ctx);
    draws[name] = (draws[name] ?? 0) + 1;
    read(s);
    return null;
  });
  Object.defineProperty(C, "name", { value: name });
  return C;
}

const base = () => ({
  api: async () => "api",
  isMerged: false,
  sessions: [1],
  lists: { sessions: [1], open: () => "open-1" },
  rs: { running: false, ref: { current: 1 } },
  openSettings: () => "settings-1",
});

test("a reader draws again only when a value it read changed", async () => {
  const draws = {};
  const seen = {};
  const Lists = await reader(
    "Lists",
    (s) => {
      seen.sessions = s.lists.sessions;
      seen.again = s.lists.sessions;
    },
    draws,
  );
  const Run = await reader(
    "Run",
    (s) => {
      seen.running = s.rs.running;
      seen.merged = s.isMerged;
      seen.top = s.sessions;
    },
    draws,
  );
  const s0 = base();
  const ctl = await mount(s0, [Lists, Run]);
  assert.deepEqual(draws, { Lists: 1, Run: 1 });

  // A new store object whose values are the same ones: nobody draws.
  await ctl.set({ ...s0, lists: { ...s0.lists }, rs: { ...s0.rs } });
  assert.deepEqual(draws, { Lists: 1, Run: 1 });

  // The run starts: only the reader of rs.running draws, and sees it.
  await ctl.set({ ...ctl.store, rs: { ...ctl.store.rs, running: true } });
  assert.deepEqual(draws, { Lists: 1, Run: 2 });
  assert.equal(seen.running, true);

  // The list changes: only its reader draws.
  const sessions = [1, 2];
  await ctl.set({ ...ctl.store, lists: { ...ctl.store.lists, sessions } });
  assert.deepEqual(draws, { Lists: 2, Run: 2 });
  assert.equal(seen.sessions, sessions);

  // A top-level value (a flag, an array) is read as it is.
  await ctl.set({ ...ctl.store, isMerged: true });
  assert.equal(seen.merged, true);
  const top = [3];
  await ctl.set({ ...ctl.store, sessions: top });
  assert.equal(seen.top, top);
  assert.deepEqual(draws, { Lists: 2, Run: 4 });
  await ctl.done();
});

test("the store's functions are stand-ins that keep their identity and call the latest one", async () => {
  const draws = {};
  const got = [];
  const Fns = await reader(
    "Fns",
    (s) =>
      got.push({ open: s.lists.open, settings: s.openSettings, api: s.api }),
    draws,
  );
  const s0 = base();
  const ctl = await mount(s0, [Fns]);
  const first = got[0];
  assert.equal(first.api, s0.api, "api is handed out as it is");
  assert.notEqual(first.open, s0.lists.open);
  assert.equal(first.open(), "open-1");
  assert.equal(first.settings(), "settings-1");

  // New functions, nothing else: the reader does not draw, and its stand-ins call the new ones.
  await ctl.set({
    ...s0,
    lists: { ...s0.lists, open: () => "open-2" },
    openSettings: () => "settings-2",
  });
  assert.equal(draws.Fns, 1);
  assert.equal(first.open(), "open-2");
  assert.equal(first.settings(), "settings-2");

  await ctl.done();
});

test("a part keeps its view while it is the same object; symbols are read through", async () => {
  const draws = {};
  const views = [];
  const Parts = await reader(
    "Parts",
    (s) => {
      views.push({ store: s, rs: s.rs, ref: s.rs.ref });
      void s[Symbol.toStringTag];
      void s.rs[Symbol.toStringTag];
      // The ref is read and changes nothing when it is mutated.
      void s.rs.running;
    },
    draws,
  );
  const s0 = base();
  const ctl = await mount(s0, [Parts]);
  // The host draws again with the same store: no new store, the reader is not asked to draw.
  await ctl.set(s0);
  assert.equal(draws.Parts, 1);
  // A different part with a new value: the reader draws, with a new view of the part.
  await ctl.set({ ...s0, rs: { ...s0.rs, running: true } });
  assert.equal(draws.Parts, 2);
  assert.notEqual(views[0].rs, views[1].rs);
  assert.notEqual(views[0].store, views[1].store);
  assert.equal(views[0].ref, views[1].ref);
  await ctl.done();
});

test("a component that draws by itself with the store unchanged keeps the same views", async () => {
  const { useState } = await import("preact/hooks");
  const views = [];
  let bump;
  function Self() {
    const s = useHubStore(Ctx);
    const [, set] = useState(0);
    bump = () => set((n) => n + 1);
    views.push({ store: s, rs: s.rs });
    void s.rs.running;
    return null;
  }
  const ctl = await mount(base(), [Self]);
  await act(() => bump());
  assert.equal(views.length, 2);
  assert.equal(views[0].store, views[1].store);
  assert.equal(views[0].rs, views[1].rs);
  await ctl.done();
});

test("a plain store in the context is handed out as it is", async () => {
  const plain = { x: 1 };
  let got;
  function Plain() {
    got = useHubStore(Ctx);
    return null;
  }
  const root = document.createElement("div");
  await act(() =>
    render(h(Ctx.Provider, { value: plain }, h(Plain, {})), root),
  );
  assert.equal(got, plain);
  await act(() => render(null, root));
});

test("a reader that is gone is no longer told", async () => {
  const draws = {};
  const Gone = await reader("Gone", (s) => void s.rs.running, draws);
  const s0 = base();
  const ctl = await mount(s0, [Gone]);
  assert.equal(ctl.hub.readers.size, 1);
  await ctl.done();
  assert.equal(ctl.hub.readers.size, 0);
});

test("stale compares each value read, top-level or in a part", () => {
  const store = { a: 1, p: { b: 2 } };
  assert.equal(
    stale(
      store,
      new Map([
        ["a", 1],
        ["p.b", 2],
      ]),
    ),
    false,
  );
  assert.equal(stale(store, new Map([["a", 2]])), true);
  assert.equal(stale(store, new Map([["p.b", 3]])), true);
  const hub = makeHub(store);
  assert.equal(hub.isHub, true);
  assert.equal(hub.current, store);
  assert.equal(hub.readers.size, 0);
});

test("a part that goes away draws its readers, and freezes nobody", async () => {
  const draws = {};
  const seen = {};
  const Title = await reader(
    "Title",
    (s) => (seen.title = s.session?.title),
    draws,
  );
  const Run = await reader("Run", (s) => (seen.run = s.rs.running), draws);
  const s0 = { ...base(), session: { title: "one" } };
  const ctl = await mount(s0, [Title, Run]);
  await ctl.set({
    ...s0,
    session: undefined,
    rs: { ...s0.rs, running: true },
  });
  assert.equal(seen.title, undefined);
  assert.equal(seen.run, true);
  assert.deepEqual(draws, { Title: 2, Run: 2 });
  await ctl.done();
});

test("a part that goes away draws a reader whose field was already empty", async () => {
  const draws = {};
  const seen = {};
  const Bar = await reader(
    "Bar",
    (s) => (seen.shown = s.session && !s.session.title),
    draws,
  );
  const s0 = { ...base(), session: { title: undefined } };
  const ctl = await mount(s0, [Bar]);
  assert.equal(seen.shown, true);
  await ctl.set({ ...s0, session: undefined });
  assert.equal(seen.shown, undefined);
  // It comes back: the reader sees it.
  await ctl.set({ ...s0, session: { title: "" } });
  assert.equal(seen.shown, true);
  await ctl.done();
});

test("a reader that fails does not keep the others from being told", async () => {
  const draws = {};
  const Bad = await reader("Bad", (s) => void s.trap, draws);
  const Good = await reader("Good", (s) => void s.rs.running, draws);
  const s0 = { ...base(), trap: 1 };
  const ctl = await mount(s0, [Bad, Good]);
  const logged = [];
  const was = console.error;
  console.error = (e) => logged.push(e.message);
  try {
    await ctl.set({
      ...s0,
      get trap() {
        throw new Error("cannot be read");
      },
      rs: { ...s0.rs, running: true },
    });
  } finally {
    console.error = was;
  }
  assert.deepEqual(draws, { Bad: 1, Good: 2 });
  assert.deepEqual(logged, ["cannot be read"]);
  await ctl.done();
});

test("a reader of one value draws again only when that value changed", async () => {
  const { memo } = await import("preact/compat");
  const draws = {};
  const seen = {};
  const row = (id) => {
    const Row = memo(function Row() {
      draws[id] = (draws[id] ?? 0) + 1;
      seen[id] = useHubValue(Ctx, (s) => s.menus.open?.id === id);
      return null;
    });
    Object.defineProperty(Row, "name", { value: id });
    return Row;
  };
  const s0 = { ...base(), menus: { open: null } };
  const ctl = await mount(s0, [row("a"), row("b")]);
  assert.deepEqual(seen, { a: false, b: false });
  // Opening the menu of one row draws that row, not the other one.
  await ctl.set({ ...s0, menus: { open: { id: "a" } } });
  assert.deepEqual(seen, { a: true, b: false });
  assert.deepEqual(draws, { a: 2, b: 1 });
  // Another menu object for the same row changes nothing.
  await ctl.set({ ...s0, menus: { open: { id: "a" } } });
  assert.deepEqual(draws, { a: 2, b: 1 });
  await ctl.set({ ...s0, menus: { open: { id: "b" } } });
  assert.deepEqual(seen, { a: false, b: true });
  assert.deepEqual(draws, { a: 3, b: 2 });
  // Gone from the page, it is told nothing more.
  const { hub } = ctl;
  assert.equal(hub.readers.size, 2);
  await ctl.done();
  assert.equal(hub.readers.size, 0);
});

test("the value is picked with the function of the latest draw", async () => {
  const seen = [];
  let choose;
  function Pick() {
    const [key, setKey] = hooks.useState("a");
    choose = setKey;
    seen.push(useHubValue(Ctx, (s) => s.rs[key]));
    return null;
  }
  const hooks = await import("preact/hooks");
  const s0 = { ...base(), rs: { a: 1, b: 2 } };
  const ctl = await mount(s0, [Pick]);
  await act(() => choose("b"));
  assert.equal(seen.at(-1), 2);
  const n = seen.length;
  await ctl.set({ ...s0, rs: { a: 1, b: 3 } });
  assert.equal(seen.at(-1), 3);
  assert.ok(seen.length > n);
  await ctl.done();
});

test("a plain store answers the value too", async () => {
  let seen;
  function Plain() {
    seen = useHubValue(Ctx, (s) => s.rs.running);
    return null;
  }
  const root = document.createElement("div");
  const draw = (running) =>
    act(() =>
      render(h(Ctx.Provider, { value: { rs: { running } } }, h(Plain)), root),
    );
  await draw(true);
  assert.equal(seen, true);
  await draw(false);
  assert.equal(seen, false);
  await act(() => render(null, root));
});
