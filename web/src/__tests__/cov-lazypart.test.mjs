// Lazy parts (lazyPart.ts): a dialog's code is loaded the first time it is drawn, nothing is drawn
// until it arrives, a failed load is tried again, and preloadParts fetches them all.
// Run with: node --test web/src/__tests__/cov-lazypart.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { installDom, source } from "./cov-stream-helpers.mjs";

installDom();

const { lazyPart, preloadParts } = await source("lazyPart.ts");
const { h, render } = await import("preact");
const { act } = await import("preact/test-utils");

const tick = () => new Promise((r) => setTimeout(r, 0));

function Real({ word }) {
  return h("b", null, word);
}

async function mount(vnode) {
  const root = document.createElement("div");
  await act(() => render(vnode, root));
  return {
    root,
    off: () => act(() => render(null, root)),
  };
}

test("a part draws nothing until its code arrives, then the part with its props", async () => {
  let release;
  const Part = lazyPart(
    () =>
      new Promise((r) => {
        release = () => r(Real);
      }),
  );
  const m = await mount(h(Part, { word: "hola" }));
  assert.equal(m.root.innerHTML, "");
  await act(async () => {
    release();
    await tick();
  });
  assert.equal(m.root.innerHTML, "<b>hola</b>");
  await m.off();
  // Drawn again once loaded: at once.
  const again = await mount(h(Part, { word: "otra" }));
  assert.equal(again.root.innerHTML, "<b>otra</b>");
  await again.off();
});

test("a failed load is tried again, and a part gone before its code arrives does not draw", async () => {
  let calls = 0;
  const Part = lazyPart(async () => {
    calls++;
    if (calls === 1) {
      throw new Error("chunk not reachable");
    }
    return Real;
  });
  const first = await mount(h(Part, { word: "x" }));
  await act(tick);
  assert.equal(first.root.innerHTML, "", "the failed load draws nothing");
  await first.off();
  // Mounted and gone at once: the load lands after the part has left.
  const gone = await mount(h(Part, { word: "y" }));
  await gone.off();
  await act(tick);
  assert.equal(calls, 2);
  const second = await mount(h(Part, { word: "z" }));
  assert.equal(second.root.innerHTML, "<b>z</b>");
  await second.off();
});

test("preloadParts loads every part, and a failure is left for the part's own draw", async () => {
  let loads = 0;
  const Part = lazyPart(async () => {
    loads++;
    return Real;
  });
  lazyPart(() => Promise.reject(new Error("offline")));
  await preloadParts();
  assert.ok(loads >= 1);
  const m = await mount(h(Part, { word: "ya" }));
  assert.equal(m.root.innerHTML, "<b>ya</b>");
  await m.off();
});
