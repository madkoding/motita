// Code that could not be loaded (loadTrouble.ts, LoadNotice.tsx): a gateway updated under an open
// page asks for a reload, a part that did not arrive is offered again, and the rest says nothing.
// Run with: node --test web/src/__tests__/cov-loadtrouble.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { installDom, source } from "./cov-stream-helpers.mjs";

installDom();

const { lazyPart } = await source("lazyPart.ts");
const { pageIsOld } = await source("loadTrouble.ts");
const { LoadNotice, PartFailed } = await source("LoadNotice.tsx");
const { h, render } = await import("preact");
const { act } = await import("preact/test-utils");

const tick = () => new Promise((r) => setTimeout(r, 0));
const later = () => act(tick);
const NOTICE_UPDATED =
  "Motita was updated. Reload the page to keep using all of it.";
const NOTICE_FAILED = "A part of the page could not be loaded.";

// served is the document the gateway answers with; an Error is a gateway that does not answer.
let served = "";
const asked = [];
globalThis.fetch = async (url, init) => {
  asked.push([url, init]);
  if (served instanceof Error) {
    throw served;
  }
  return new Response(served, { status: served === "gone" ? 502 : 200 });
};
const page = (bundle) =>
  `<script type="module" src="/assets/${bundle}.js"></script>`;

async function mount(...nodes) {
  const root = document.createElement("div");
  await act(() => render(nodes, root));
  await later();
  return {
    root,
    notice: () => root.querySelector('[role="alert"]')?.textContent ?? "",
    press: () => act(() => root.querySelector("button").click()).then(later),
    off: () => act(() => render(null, root)),
  };
}

// partOf is a lazy part whose load fails while `state.ok` is false.
const partOf = (state, failed) =>
  lazyPart(async () => {
    state.loads = (state.loads ?? 0) + 1;
    if (!state.ok) {
      throw new Error("404");
    }
    return () => h("b", null, "here");
  }, failed);

test("a page with no bundle of its own, or a gateway that does not answer, is not an old page", async () => {
  assert.equal(await pageIsOld(), false);
  document.head.innerHTML = page("index-1");
  served = new Error("offline");
  assert.equal(await pageIsOld(), false);
  served = "gone";
  assert.equal(await pageIsOld(), false);
  served = page("index-1");
  assert.equal(await pageIsOld(), false);
  assert.deepEqual(asked.at(-1), ["/", { cache: "no-store" }]);
  served = page("index-2");
  assert.equal(await pageIsOld(), true);
});

test("a part that does not load says so, and arrives when it is asked for again", async () => {
  served = page("index-1");
  const state = { ok: false };
  const m = await mount(
    h(LoadNotice, {}),
    h(partOf(state, PartFailed), {}),
    h(partOf(state), {}),
  );
  assert.equal(m.root.querySelectorAll("p").length, 1, "its place is marked");
  assert.equal(m.notice(), NOTICE_FAILED + "Try again");
  await m.press();
  assert.equal(state.loads, 4, "both are asked for again");
  assert.equal(m.notice(), NOTICE_FAILED + "Try again");
  state.ok = true;
  await m.press();
  assert.equal(m.root.querySelectorAll("b").length, 2);
  assert.equal(m.notice(), "", "the notice leaves by itself");
  await m.off();
});

test("a part that is closed takes its trouble with it", async () => {
  const state = { ok: false };
  const notice = await mount(h(LoadNotice, {}));
  const part = await mount(h(partOf(state), {}));
  assert.equal(notice.notice(), NOTICE_FAILED + "Try again");
  await act(() => part.off());
  assert.equal(notice.notice(), "");
  // Closed before its load failed: nothing to say either.
  const brief = await mount();
  await act(() => render(h(partOf(state), {}), brief.root));
  await brief.off();
  await later();
  assert.equal(notice.notice(), "");
  await notice.off();
});

test("code nobody is waiting for says nothing, unless the page is old", async () => {
  const m = await mount(h(LoadNotice, {}));
  const failed = async () => {
    window.dispatchEvent(new window.Event("vite:preloadError"));
    await later();
  };
  await failed();
  assert.equal(m.notice(), "");
  served = page("index-2");
  await failed();
  assert.equal(m.notice(), NOTICE_UPDATED + "Reload page");
  // A later failure that could not be looked into does not take it back.
  served = new Error("offline");
  await failed();
  const part = await mount(h(partOf({ ok: false }), {}));
  assert.equal(m.notice(), NOTICE_UPDATED + "Reload page");
  await part.off();
  assert.equal(m.notice(), NOTICE_UPDATED + "Reload page");
  // jsdom cannot navigate: it reports the attempt, which is what the button is for.
  let reloads = 0;
  const was = console.error;
  console.error = () => reloads++;
  await m.press();
  console.error = was;
  assert.equal(reloads, 1);
  await m.off();
});
