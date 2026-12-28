// The Security tab's choice of ultracode for new sessions: off by default, and saved without a
// confirmation, with what it costs beside it.
// Run with: node --test web/src/__tests__/ultracodesetting.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import {
  installDom,
  load,
  fakeApi,
  json,
  text,
  settle,
} from "./cov-settings-helpers.mjs";

installDom();
const { SecuritySettings } = await load("SecuritySettings.tsx");
const { h, render } = await import("preact");

const SEC = {
  disk_access: "workspace",
  can_save: true,
  enforced: false,
  ultracode: false,
};
const NAME = "settings-ultracode";

async function mount(api) {
  const root = document.createElement("div");
  document.body.appendChild(root);
  render(h(SecuritySettings, { api }), root);
  await settle();
  return {
    root,
    async unmount() {
      render(null, root);
      root.remove();
      await settle();
    },
  };
}

// By property: "on" is a radio's value even with no attribute, so none is written.
const radio = (root, value) =>
  [...root.querySelectorAll(`input[name=${NAME}]`)].find(
    (r) => r.value === value,
  );
async function pick(root, value) {
  const r = radio(root, value);
  r.checked = true;
  r.dispatchEvent(new window.Event("change", { bubbles: true }));
  await settle();
}

function gateway(initial, refuse = false) {
  let state = initial;
  return fakeApi({
    "GET /v1/security": () => json(200, state),
    "PUT /v1/security": (_p, init) => {
      if (refuse) {
        return json(500, { error: "the file is read-only" });
      }
      state = { ...state, ultracode: JSON.parse(init.body).ultracode };
      return json(200, state);
    },
  });
}

const puts = (f) => f.calls.filter((c) => c.method === "PUT");

test("it is off by default, and turning it on says what it costs", async () => {
  const f = gateway(SEC);
  const m = await mount(f.api);
  assert.equal(radio(m.root, "off").checked, true);
  assert.match(text(m.root), /write the word ultracode in a request/);
  await pick(m.root, "off");
  assert.equal(puts(f).length, 0, "the current choice saves nothing");
  await pick(m.root, "on");
  assert.deepEqual(puts(f)[0].body, { ultracode: true });
  assert.equal(radio(m.root, "on").checked, true);
  assert.match(text(m.root), /uses many more tokens/);
  await pick(m.root, "off");
  assert.deepEqual(puts(f)[1].body, { ultracode: false });
  await m.unmount();
});

test("an older gateway draws no choice, and a refused save shows why", async () => {
  const { ultracode: _, ...old } = SEC;
  let m = await mount(gateway(old).api);
  assert.equal(radio(m.root, "off"), undefined);
  await m.unmount();

  m = await mount(gateway(SEC, true).api);
  await pick(m.root, "on");
  const err = m.root.querySelector("[data-testid=security-ultracode-error]");
  assert.match(text(err), /read-only/);
  assert.equal(radio(m.root, "off").checked, true);
  await m.unmount();
});
