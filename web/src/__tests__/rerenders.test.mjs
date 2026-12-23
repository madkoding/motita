// What draws again when something changes, counted on the real app over a fake gateway.
//
// The app's hub (appHub.ts) and the memoized turns only save work while every value they compare
// keeps its identity. One hook that returns a new object on each render, or one value of a step in
// the turns' context, brings the whole page back into every event, and nothing looks broken: it is
// only slow. These tests count the renders of each component, so that shows up here.
// Run with: node --test web/src/__tests__/rerenders.test.mjs
import test, { after, before } from "node:test";
import assert from "node:assert/strict";
import { flush, installDom, source } from "./cov-stream-helpers.mjs";
import { jsonResponse } from "./dom-helpers.mjs";

installDom("http://localhost/");

const TURNS = 6;
// Turns are numbered from 0; the last one is still running.
const LIVE = TURNS - 1;
const PROJECT = "p1";
const session = (n, over = {}) => ({
  id: "s" + n,
  title: "Session " + n,
  last_used: "2026-12-01T10:00:00Z",
  ...over,
});
const gateway = {
  sessions: [
    session(1, { running: true }),
    ...[2, 3, 4].map((n) => session(n)),
    ...[5, 6, 7].map((n) => session(n, { project_id: PROJECT })),
  ],
  projects: [{ id: PROJECT, name: "Motita", folder: "motita" }],
};

// stream is an event stream the test writes to.
function stream() {
  let ctrl;
  const body = new ReadableStream({
    start(c) {
      ctrl = c;
    },
  });
  const bytes = new TextEncoder();
  return {
    answer: () => new Response(body, { status: 200 }),
    send: (event, data) =>
      ctrl.enqueue(
        bytes.encode(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`),
      ),
  };
}
const run = stream();
const feed = stream();

const transcript = Array.from({ length: TURNS }, (_, i) => ({
  User: "question " + (i + 1),
  Agent: i < LIVE ? "answer " + (i + 1) : "",
}));
const checkpoints = Array.from({ length: TURNS - 1 }, (_, i) => ({
  turn: i,
  files: 0,
  steps: [{ kind: "command", text: "running: ls", exit: 0 }],
}));

const ROUTES = [
  [/^\/v1\/sessions$/, () => jsonResponse({ sessions: gateway.sessions })],
  [/^\/v1\/projects$/, () => jsonResponse({ projects: gateway.projects })],
  [/^\/v1\/events/, () => feed.answer()],
  [/\/messages$/, () => jsonResponse({ messages: transcript })],
  [/\/checkpoints$/, () => jsonResponse({ checkpoints })],
  [/\/s1\/events/, () => run.answer()],
  [/\/run$/, () => jsonResponse({ outcome: "" })],
];
globalThis.fetch = async (url) => {
  const path = String(url).replace("http://localhost", "");
  const route = ROUTES.find(([re]) => re.test(path));
  return route ? route[1]() : jsonResponse({}, 404);
};
window.fetch = globalThis.fetch;

const { options, h, render } = await import("preact");
const { act } = await import("preact/test-utils");

// draws counts the renders of each component since the last count, by the name it is used under (the
// body of a memoized Turn is TurnBody), and drawn is every one that was ever drawn.
let draws = {};
const drawn = new Set();
const beforeRender = options.__r;
options.__r = (vnode) => {
  const type = vnode.type?.displayName || vnode.type?.name;
  if (type) {
    const name = type.replace(/Body$/, "");
    drawn.add(name);
    draws[name] = (draws[name] ?? 0) + 1;
  }
  beforeRender?.(vnode);
};

// drawsOf runs a change and answers what it drew.
async function drawsOf(change) {
  draws = {};
  await act(async () => {
    await change();
    await flush(20);
  });
  return draws;
}

// notDrawn says none of the components was drawn. Each must have been at some point, or a component
// that is renamed would pass for one that is never drawn again.
function notDrawn(counted, ...names) {
  for (const name of names) {
    assert.ok(drawn.has(name), name + " is drawn by the app");
    assert.equal(counted[name], undefined, name);
  }
}

const root = document.createElement("div");

before(async () => {
  document.body.appendChild(root);
  localStorage.setItem("motita:last-session", "s1");
  const { default: App } = await source("App.tsx");
  await drawsOf(() => render(h(App, {}), root));
  await drawsOf(() => run.send("attached", { turn: LIVE }));
});

after(async () => {
  await act(() => render(null, root));
  root.remove();
});

const progress = (text) => drawsOf(() => run.send("progress", { text }));

test("a step of the run draws the turn it belongs to, and no other", async () => {
  assert.equal(root.querySelectorAll(".turn").length, TURNS);
  await progress("reading the files");
  const command = await progress("running: go test ./...");
  assert.match(root.querySelector(".msg.activity").className, /command/);
  assert.equal(command.TurnHead, 1);
  notDrawn(command, "Markdown");
  const thought = await progress("thinking: the tests pass");
  assert.equal(thought.TurnHead, 1);
  notDrawn(thought, "Markdown");
});

test("a step draws nothing that does not show it", async () => {
  const still = ["TermDrawer", "AttachmentChips", "SessionRow", "Composer"];
  await progress("running: ls");
  const step = await progress("reading the files again");
  notDrawn(step, ...still);
  // The answer being written is no step: the thinking drawer has nothing new either.
  const answer = await drawsOf(() => run.send("answer", { text: "It works" }));
  assert.match(root.textContent, /It works/);
  notDrawn(answer, ...still, "ThinkDrawer", "TrailStep");
});

test("a step added to an open trail leaves the steps before it alone", async () => {
  // The trail of the turn at work is open.
  assert.ok(root.querySelectorAll(".trail-step").length > 1);
  // The step at work is the activity line; it joins the trail when the next one starts.
  await progress("running: go vet ./...");
  const step = await progress("running: gofmt -l .");
  assert.equal(step.TrailStep, 1);
});

const settings = () => document.querySelector("[data-testid=settings-modal]");

test("the settings, open during a run, are not drawn by its steps", async () => {
  await drawsOf(() =>
    [...root.querySelectorAll(".sidebar-foot button")]
      .find((b) => b.textContent === "Settings")
      .click(),
  );
  // The dialog's code is loaded the first time it is opened.
  for (let i = 0; i < 100 && !settings(); i++) {
    await drawsOf(() => flush(5));
  }
  assert.ok(settings());
  const step = await progress("running: go build ./...");
  notDrawn(step, "SettingsHost", "SettingsModal");
  await drawsOf(() =>
    document.dispatchEvent(
      new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }),
    ),
  );
});

test("a session that changed draws its own row of the sidebar", async () => {
  const before = gateway.sessions;
  gateway.sessions = before.map((s) =>
    s.id === "s6" ? { ...s, title: "Renamed" } : { ...s },
  );
  const list = await drawsOf(() => feed.send("sessions", {}));
  assert.match(root.querySelector(".sidebar, body").textContent, /Renamed/);
  assert.equal(list.SessionRow, 1);
  gateway.projects = [{ ...gateway.projects[0] }];
  const same = await drawsOf(() => feed.send("projects", {}));
  notDrawn(same, "ProjectGroup");
});

test("a row's menu and its rename draw that row alone", async () => {
  const more = () => root.querySelectorAll("[data-row-menu-trigger]");
  const open = await drawsOf(() => more()[1].click());
  assert.ok(document.querySelector(".row-menu"));
  assert.equal(open.SessionActions, 1);
  notDrawn(open, "ProjectActions", "SessionRow");
  const rename = await drawsOf(() =>
    document.querySelector(".row-menu-item").click(),
  );
  assert.ok(root.querySelector(".session-row input"));
  assert.equal(rename.SessionRow, 1);
});

test("the answer being written keeps the paragraphs already on screen, also when it ends", async () => {
  // A draft is drawn at most every so often: the wait is over well before this.
  const answer = (text) =>
    drawsOf(async () => {
      run.send("answer", { text });
      await new Promise((r) => setTimeout(r, 80));
    });
  const written = () =>
    [...root.querySelectorAll(".turn")].at(-1).querySelectorAll("p");
  await answer("It works.\n\nThe te");
  const [first] = written();
  assert.equal(first.textContent, "It works.");
  await answer("It works.\n\nThe tests pass.");
  assert.equal(written()[1].textContent, "The tests pass.");
  assert.equal(written()[0], first);
  const done = await drawsOf(() =>
    run.send("done", { result: "It works.\n\nThe tests pass." }),
  );
  assert.equal(written()[0], first);
  assert.equal(done.SessionRow, 1);
});

test("the spinner of a session goes with its answer, whatever the list says meanwhile", async () => {
  const spinning = () => root.querySelectorAll(".session-spinner.is-running");
  assert.equal(spinning().length, 0, "the answer above ended the run");
  // The gateway still holds the run for a moment: the list says so, and the row does not.
  gateway.sessions = gateway.sessions.map((s) => ({ ...s, queued: 0 }));
  await drawsOf(() => feed.send("sessions", {}));
  assert.equal(spinning().length, 0);
  gateway.sessions = gateway.sessions.map((s) => ({ ...s, running: false }));
  await drawsOf(() => feed.send("sessions", {}));
  // Another run starts there, from another window: its row says so.
  gateway.sessions = gateway.sessions.map((s) => ({
    ...s,
    running: s.id === "s1",
  }));
  const again = await drawsOf(() => feed.send("sessions", {}));
  assert.equal(spinning().length, 1);
  assert.equal(again.SessionRow, 1);
});

test("opening another conversation draws the two rows it concerns", async () => {
  const rows = () => [...root.querySelectorAll(".session-row")];
  const chosen = () => rows().findIndex((r) => /bg-accent/.test(r.className));
  assert.equal(chosen(), 0);
  const open = await drawsOf(() => rows()[2].querySelector(".row-hit").click());
  assert.equal(chosen(), 2);
  assert.equal(open.SessionRow, 2);
});
