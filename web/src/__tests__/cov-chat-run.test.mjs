// The ⋯ menus of the conversation's inputs (going back to a checkpoint), the commands a person
// types into the shell, and the approval panel that answers the agent's questions.
// Run with: node --test web/src/__tests__/cov-chat-run.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import {
  act,
  fakeApi,
  fakeRunState,
  json,
  load,
  renderHook,
  tick,
} from "./cov-chat-helpers.mjs";

const { useCheckpoints, RUN_MENU } = await load("useCheckpoints.ts");
const { useShellApproval } = await load("useShellApproval.ts");
const { TASK_INPUT_ID } = await load("appConst.ts");

const badJson = (status) => new Response("not json", { status });

// ── Checkpoints ──────────────────────────────────────────────────────────────

async function checkpoints(
  route,
  { running = false, sid = "s1", switchTo } = {},
) {
  const api = fakeApi(route);
  const rs = fakeRunState();
  rs.sessionRef.current = sid;
  rs.runningRef.current = running;
  const toasts = [];
  const inputs = [];
  const switched = [];
  const conv = {
    switchSessionRef: {
      current:
        switchTo === null
          ? null
          : async (id, mode) => {
              switched.push([id, mode]);
            },
    },
  };
  const hook = await renderHook(() =>
    useCheckpoints({
      api,
      rs,
      conv,
      setInput: (t) => inputs.push(t),
      setToast: (t) => toasts.push(t),
    }),
  );
  return {
    hook,
    api,
    rs,
    toasts,
    inputs,
    switched,
    c: () => hook.result.current,
  };
}

test("a checkpoint menu opens, closes on a second press or a click elsewhere, and disarms", async () => {
  const { hook, c } = await checkpoints(() => json({}));
  assert.equal(RUN_MENU, -1);
  await act(() => c().toggleCpMenu(2));
  assert.equal(c().cpMenu, 2);
  await act(() => c().setCpArmed(true));
  await act(() => c().toggleCpMenu(2));
  assert.equal(c().cpMenu, null, "the same menu again closes it");
  assert.equal(c().cpArmed, false);
  await act(() => c().toggleCpMenu(3));
  // The click that opened it does not close it; a later one does.
  document.dispatchEvent(new window.MouseEvent("click"));
  assert.equal(c().cpMenu, 3);
  await act(() => tick(5));
  await act(() => c().setCpArmed(true));
  await act(() => document.dispatchEvent(new window.MouseEvent("click")));
  assert.equal(c().cpMenu, null);
  assert.equal(c().cpArmed, false);
  // Another menu replacing an open one, and an unmount while open, leave no listener behind.
  await act(() => c().toggleCpMenu(4));
  await act(() => c().setCpMenu(5));
  assert.equal(c().cpMenu, 5);
  await hook.unmount();
});

test("going back to a checkpoint restores it, refills the composer and says what was put back", async () => {
  const { hook, c, api, toasts, inputs, switched } = await checkpoints(
    (path, init) => {
      const { files } = JSON.parse(init.body);
      if (path.includes("/checkpoints/1/")) {
        return json({
          task: "first input",
          files_restored: files,
          undo_kept: files,
        });
      }
      return json({ files_restored: true, undo_kept: false });
    },
    { sid: "a b" },
  );
  await act(() => c().toggleCpMenu(1));
  await act(() => c().restoreCheckpoint(1, true));
  assert.equal(c().cpMenu, null);
  assert.deepEqual(
    api.calls.map((x) => [x.path, x.init.method, x.body]),
    [["/v1/sessions/a%20b/checkpoints/1/restore", "POST", { files: true }]],
  );
  assert.deepEqual(inputs, ["first input"]);
  assert.deepEqual(switched, [["a b", "none"]]);
  assert.deepEqual(toasts.pop(), {
    message: "Back at the checkpoint — conversation and files",
    type: "success",
    detail: "What the files were before is kept in git as refs/motita/undo/a b",
  });
  await act(() => c().restoreCheckpoint(1, false));
  assert.deepEqual(toasts.pop(), {
    message: "Back at the checkpoint — conversation only",
    type: "success",
    detail: undefined,
  });
  // No task kept: the composer is emptied. Files back but no undo ref: no detail.
  await act(() => c().restoreCheckpoint(2, true));
  assert.equal(inputs.at(-1), "");
  assert.equal(toasts.pop().detail, undefined);
  await hook.unmount();
});

test("a checkpoint that cannot be restored says so, and nothing happens during a run", async () => {
  let mode = "refuse";
  const { hook, c, toasts, inputs } = await checkpoints(() => {
    if (mode === "refuse") {
      return json({ error: "dirty tree" }, 409);
    }
    if (mode === "garbled") {
      return badJson(500);
    }
    throw new TypeError("offline");
  });
  await act(() => c().restoreCheckpoint(1, true));
  assert.deepEqual(toasts.pop(), {
    message: "Could not go back to that checkpoint",
    type: "error",
    detail: "dirty tree",
  });
  mode = "garbled";
  await act(() => c().restoreCheckpoint(1, true));
  assert.equal(
    toasts.pop().detail,
    undefined,
    "an unreadable answer has no detail",
  );
  mode = "offline";
  await act(() => c().restoreCheckpoint(1, true));
  assert.deepEqual(toasts.pop(), {
    message: "Could not go back to that checkpoint",
    type: "error",
  });
  assert.equal(inputs.length, 0);
  await hook.unmount();
  const busy = await checkpoints(() => json({}), { running: true });
  await act(() => busy.c().restoreCheckpoint(1, false));
  assert.equal(busy.api.calls.length, 0);
  await busy.hook.unmount();
});

test("an answer that arrives after the reader left the conversation is dropped", async () => {
  let s;
  const { hook, c, inputs, toasts, rs } = await checkpoints(async () => {
    s.rs.sessionRef.current = "elsewhere";
    return json({ task: "x" });
  });
  s = { rs };
  await act(() => c().restoreCheckpoint(1, false));
  assert.deepEqual(inputs, []);
  assert.deepEqual(toasts, []);
  await hook.unmount();
  // With no conversation loader wired, the restore still reports.
  const bare = await checkpoints(() => json({ task: "t" }), { switchTo: null });
  await act(() => bare.c().restoreCheckpoint(1, false));
  assert.equal(bare.toasts.pop().type, "success");
  await bare.hook.unmount();
});

// ── Shell lines and approvals ────────────────────────────────────────────────

async function shell(route, rsInit = {}) {
  const api = fakeApi(route);
  const rs = fakeRunState(rsInit);
  rs.sessionRef.current = "s1";
  const toasts = [];
  const states = [];
  let terms = 0;
  const lists = {
    sessions: [
      { id: "s1", auto_approve: false },
      { id: "s2", auto_approve: false },
    ],
    setSessions(fn) {
      lists.sessions = fn(lists.sessions);
    },
  };
  const deps = {
    api,
    rs,
    lists,
    drawers: { showTerm: () => (terms += 1) },
    setState: (...a) => states.push(a),
    setToast: (t) => toasts.push(t),
  };
  const hook = await renderHook(() => useShellApproval(deps));
  return {
    hook,
    api,
    rs,
    lists,
    toasts,
    states,
    terms: () => terms,
    c: () => hook.result.current,
    rerender: () => hook.rerender(),
  };
}

const log = (rs) => rs.shellLog.map((e) => [e.cmd, e.exit, e.out]);

test("a typed command runs in the shell and its result lands in the terminal", async () => {
  let reply;
  const s = await shell(() => reply());
  reply = () => json({ output: "a\nb", exit: 0 });
  await s.c().runShellLine("ls");
  assert.equal(s.terms(), 1, "the terminal opens");
  assert.deepEqual(s.api.calls[0].body, { command: "ls", approved: false });
  assert.equal(s.api.calls[0].path, "/v1/sessions/s1/shell");
  reply = () => json({ output: "partial", error: "warn", exit: 3 });
  await s.c().runShellLine("make");
  reply = () => json({ error: "no such command" });
  await s.c().runShellLine("nope");
  reply = () => json({});
  await s.c().runShellLine("true");
  assert.deepEqual(log(s.rs), [
    ["ls", 0, "a\nb"],
    ["make", 3, "partial\nwarn"],
    ["nope", -999, "no such command"],
    ["true", 0, ""],
  ]);
  // A refusal, an unreadable answer and a network failure.
  reply = () => json({ error: "forbidden" }, 403);
  await s.c().runShellLine("rm -rf /");
  assert.deepEqual(s.toasts.pop(), {
    message: "The command could not be run",
    type: "error",
    detail: "forbidden",
  });
  reply = () => badJson(500);
  await s.c().runShellLine("odd");
  assert.equal(s.toasts.pop().detail, undefined);
  reply = () => {
    throw new TypeError("offline");
  };
  await s.c().runShellLine("ping");
  assert.deepEqual(s.toasts.pop(), {
    message: "The command could not be run",
    type: "error",
  });
  assert.deepEqual(log(s.rs).slice(4), [
    ["rm -rf /", -999, "forbidden"],
    ["odd", -999, ""],
    ["ping", -999, ""],
  ]);
  await s.hook.unmount();
});

test("the terminal keeps the last 500 commands", async () => {
  const old = Array.from({ length: 500 }, (_, i) => ({
    id: 10_000 + i,
    cmd: "c" + i,
    exit: 0,
    out: "",
  }));
  const s = await shell(() => json({ output: "x" }), { shellLog: old });
  await s.c().runShellLine("new");
  assert.equal(s.rs.shellLog.length, 500);
  assert.equal(s.rs.shellLog[0].cmd, "c1");
  assert.equal(s.rs.shellLog.at(-1).cmd, "new");
  await s.hook.unmount();
});

test("a command the policy asks about waits for a yes, then runs approved", async () => {
  let reply = () =>
    json({ needs_approval: true, reason: "writes outside the workspace" });
  const s = await shell((path, init) => {
    if (path.endsWith("/auto-approve")) {
      return json({});
    }
    return reply(path, init);
  });
  await s.c().runShellLine("touch /x");
  assert.deepEqual(
    s.rs.shellLog,
    [],
    "nothing ran, nothing is in the terminal",
  );
  assert.equal(s.rs.approval.question, "writes outside the workspace");
  assert.equal(s.rs.approval.command, "touch /x");
  assert.match(s.rs.approval.id, /^shell:\d+$/);
  // A no: nothing runs.
  await s.c().answerApproval(s.rs.approval.id, false);
  assert.equal(s.rs.approval, null);
  assert.equal(s.api.calls.length, 1);
  // A second no, with the question already answered: still nothing.
  await s.c().answerApproval("shell:1", true);
  assert.equal(s.api.calls.length, 1);
  // A yes for every command: allowed for the session first, then run approved.
  reply = () => json({ needs_approval: true });
  await s.c().runShellLine("touch /y");
  assert.equal(s.rs.approval.question, "This needs your approval");
  reply = () => json({ output: "done" });
  await s.c().answerApproval(s.rs.approval.id, true, true);
  await tick();
  assert.deepEqual(
    s.api.calls.slice(2).map((c) => [c.path, c.body]),
    [
      [
        "/v1/sessions/s1/shell",
        { command: "touch /y", approved: true, scope: "session" },
      ],
    ],
  );
  assert.equal(s.lists.sessions[0].auto_approve, false);
  assert.deepEqual(log(s.rs), [["touch /y", 0, "done"]]);
  await s.hook.unmount();
});

test("a plain yes to a typed command runs it approved, without a scope", async () => {
  const s2 = { pending: true };
  const s = await shell((path) => {
    if (path.endsWith("/shell") && s2.pending) {
      s2.pending = false;
      return json({ needs_approval: true });
    }
    return json({ output: "ok" });
  });
  await s.c().runShellLine("c");
  await s.c().answerApproval(s.rs.approval.id, true);
  await tick();
  assert.deepEqual(s.api.calls.at(-1).body, { command: "c", approved: true });
  assert.deepEqual(log(s.rs), [["c", 0, "ok"]]);
  assert.equal(s.lists.sessions[0].auto_approve, false, "never allowed");
  await s.hook.unmount();
});

test("the agent's questions are answered once, or for the whole session", async () => {
  let fail = false;
  let refuse = false;
  const s = await shell(() => {
    if (fail) {
      throw new TypeError("offline");
    }
    if (refuse) {
      return json({ error: "no question is waiting" }, 409);
    }
    return json({});
  });
  // A refused "allow every command" does not turn the switch on, and the user is told.
  refuse = true;
  await s.c().answerApproval("q0", true, true);
  assert.equal(s.lists.sessions[0].auto_approve, false);
  assert.deepEqual(s.states, [["could not answer the approval", true]]);
  assert.deepEqual(s.toasts, [
    { message: "The approval could not be answered", type: "error" },
  ]);
  s.states.length = 0;
  s.toasts.length = 0;
  s.api.calls.length = 0;
  refuse = false;
  await s.c().answerApproval("q1", true);
  await s.c().answerApproval("q2", false);
  await s.c().answerApproval("q3", true, true);
  assert.deepEqual(
    s.api.calls.map((c) => [c.path, c.body]),
    [
      ["/v1/sessions/s1/runs/approval", { id: "q1", approve: true }],
      ["/v1/sessions/s1/runs/approval", { id: "q2", approve: false }],
      [
        "/v1/sessions/s1/runs/approval",
        { id: "q3", approve: true, scope: "session" },
      ],
    ],
  );
  assert.equal(s.lists.sessions[0].auto_approve, true);
  fail = true;
  await s.c().answerApproval("q4", true);
  assert.deepEqual(s.states, [["could not answer the approval", true]]);
  await s.hook.unmount();
});

test("a question whose answer did not reach the gateway comes back, to be answered again", async () => {
  let answer = () => json({ error: "bad gateway" }, 502);
  const q = { id: "q1", question: "?", command: "rm -rf build" };
  const s = await shell(() => answer(), { approval: q });
  s.rs.runningRef.current = true;
  const reply = async () => {
    await s.rerender();
    await s.c().answerApproval("q1", true);
  };
  await reply();
  assert.equal(s.rs.approval, q);
  answer = () => {
    throw new Error("offline");
  };
  await reply();
  assert.equal(s.rs.approval, q);
  assert.equal(s.toasts.length, 2, "and the person is told each time");
  // Another question is on screen by then: it stays.
  const q2 = { id: "q2" };
  answer = () => {
    s.rs.approval = q2;
    throw new Error("offline");
  };
  await reply();
  assert.equal(s.rs.approval, q2);
  // The question is over (answered in another tab), the run ended meanwhile, or the person is in
  // another session: nothing comes back.
  s.rs.approval = q;
  answer = () => json({ error: "nothing is waiting" }, 409);
  await reply();
  assert.equal(s.rs.approval, null);
  assert.equal(s.toasts.length, 4);
  s.rs.approval = q;
  answer = () => {
    s.rs.runningRef.current = false;
    throw new Error("offline");
  };
  await reply();
  assert.equal(s.rs.approval, null);
  s.rs.approval = q;
  answer = () => {
    s.rs.sessionRef.current = "s2";
    throw new Error("offline");
  };
  await reply();
  assert.equal(s.rs.approval, null);
  await s.hook.unmount();
});

test('"always allow" covers the session, and a gateway that did not keep it is said', async () => {
  const KEPT = { headers: { "Motita-Always-Allow": "kept" } };
  let kept = false;
  let asked = true;
  const s = await shell((path) => {
    if (path.endsWith("/shell")) {
      const res = asked ? { needs_approval: true } : { output: "ok" };
      asked = false;
      return new Response(JSON.stringify(res), kept ? KEPT : {});
    }
    return new Response(null, { status: 204 });
  });
  const allowed = () => s.lists.sessions[0].auto_approve;
  // A plain yes, and a no, cover nothing else.
  await s.c().answerApproval("q1", true);
  await s.c().answerApproval("q2", false, true);
  assert.equal(allowed(), false);
  // "Always" for the agent's question: the session shows it, with the pill that takes it back.
  await s.c().answerApproval("q3", true, true);
  assert.equal(allowed(), true);
  await s.c().stopAutoApprove();
  assert.equal(allowed(), false);
  // A typed line, on a gateway from before the choice: it ran, nothing was kept, and that is said.
  const typed = async (line) => {
    asked = true;
    await s.c().runShellLine(line);
    asked = false;
    await s.c().answerApproval(s.rs.approval.id, true, true);
    await tick();
  };
  await typed("touch /x");
  assert.deepEqual(s.toasts, [
    {
      message:
        'That computer did not keep "Always allow": it runs an older Motita. Update it there.',
      type: "warning",
    },
  ]);
  assert.equal(allowed(), false);
  // A gateway that keeps it: the session shows it, and nothing is said.
  kept = true;
  s.toasts.length = 0;
  await typed("touch /y");
  assert.deepEqual(s.toasts, []);
  assert.equal(allowed(), true);
  assert.deepEqual(s.api.calls.at(-1).body, {
    command: "touch /y",
    approved: true,
    scope: "session",
  });
  await s.hook.unmount();
});

// fakeClock stands in for Date.now, so a test can say how long a question has been on screen.
function fakeClock() {
  const real = Date.now;
  const clock = { now: 1_000_000, restore: () => (Date.now = real) };
  Date.now = () => clock.now;
  return clock;
}

test("the approval panel takes focus, and the keyboard moves and answers it", async () => {
  const clock = fakeClock();
  const s = await shell(() => json({}));
  // No question: the keys are not the panel's.
  const e0 = {
    key: "Enter",
    preventDefault() {
      this.prevented = true;
    },
  };
  s.c().onApprovalKey(e0);
  assert.equal(e0.prevented, undefined);
  // A question arrives: the highlight resets to "No" and the panel is focused.
  const panel = document.createElement("fieldset");
  panel.tabIndex = 0;
  document.body.appendChild(panel);
  s.rs.approvalRef.current = panel;
  s.rs.approval = { id: "q1", question: "?" };
  s.rs.approvalSel = 0;
  await s.rerender();
  assert.equal(s.rs.approvalSel, 2);
  assert.equal(document.activeElement, panel);
  clock.now += 500;
  const press = async (k) => {
    const e = {
      key: k,
      prevented: false,
      preventDefault() {
        this.prevented = true;
      },
    };
    await act(() => s.c().onApprovalKey(e));
    await s.rerender();
    return e;
  };
  for (const [k, sel] of [
    ["ArrowRight", 0],
    ["ArrowDown", 1],
    ["ArrowDown", 2],
    ["ArrowDown", 0],
    ["ArrowLeft", 2],
    ["ArrowUp", 1],
  ]) {
    const e = await press(k);
    assert.equal(e.prevented, true);
    assert.equal(s.rs.approvalSel, sel, k);
  }
  assert.equal(
    (await press("Escape")).prevented,
    false,
    "any other key is the browser's",
  );
  // Enter on "always allow in this session" answers yes for the session.
  await press("Enter");
  await tick();
  assert.deepEqual(s.api.calls.at(-1).body, {
    id: "q1",
    approve: true,
    scope: "session",
  });
  // Enter on "no".
  s.rs.approval = { id: "q2", question: "?" };
  s.rs.approvalRef.current = null;
  await s.rerender();
  await s.rerender();
  clock.now += 500;
  await press("Enter");
  await tick();
  assert.deepEqual(s.api.calls.at(-1).body, { id: "q2", approve: false });
  // Enter on "run".
  s.rs.approval = { id: "q3", question: "?" };
  await s.rerender();
  assert.equal(s.rs.approvalSel, 2, "a new question starts on No");
  await s.rerender();
  await press("ArrowRight");
  clock.now += 500;
  await press("Enter");
  await tick();
  assert.deepEqual(s.api.calls.at(-1).body, { id: "q3", approve: true });
  panel.remove();
  clock.restore();
  await s.hook.unmount();
});

test("an Enter meant for the composer does not answer a question that just came up", async () => {
  const clock = fakeClock();
  const s = await shell(() => json({}));
  const panel = document.createElement("fieldset");
  panel.tabIndex = 0;
  document.body.appendChild(panel);
  s.rs.approvalRef.current = panel;
  s.rs.approval = { id: "q1", question: "?" };
  await s.rerender();
  const enter = (extra = {}) => {
    const e = {
      key: "Enter",
      ...extra,
      preventDefault() {
        this.prevented = true;
      },
    };
    s.c().onApprovalKey(e);
    return e;
  };
  // The person was typing: the Enter lands a moment after the panel took focus.
  clock.now += 499;
  assert.equal(enter().prevented, true, "the key does not reach a button");
  await tick();
  assert.equal(s.api.calls.length, 0, "nothing is answered");
  assert.equal(s.rs.approval.id, "q1", "the question stays");
  // A held Enter repeats: still not an answer, however late.
  clock.now += 5000;
  assert.equal(enter({ repeat: true }).prevented, true);
  await tick();
  assert.equal(s.api.calls.length, 0);
  // A fresh Enter once the question has been on screen a moment answers it, with a no.
  await s.rerender();
  enter();
  await tick();
  assert.deepEqual(s.api.calls.at(-1).body, { id: "q1", approve: false });
  panel.remove();
  clock.restore();
  await s.hook.unmount();
});

test("a question does not take the keyboard from someone who is writing", async () => {
  const s = await shell(() => json({}));
  const panel = document.createElement("fieldset");
  panel.tabIndex = -1;
  const field = document.createElement("textarea");
  field.id = TASK_INPUT_ID;
  document.body.append(panel, field);
  s.rs.approvalRef.current = panel;
  const ask = async (id) => {
    s.rs.approval = { id, question: "?" };
    await s.rerender();
  };
  // Half a sentence in the composer: the focus stays there.
  field.value = "when you are done, also";
  field.focus();
  await ask("q1");
  assert.equal(document.activeElement, field);
  // An empty composer gives it up, and the first letter typed takes it back.
  field.value = "";
  await ask("q2");
  assert.equal(document.activeElement, panel);
  const send = (from, init) => {
    const e = new window.KeyboardEvent("keydown", {
      bubbles: true,
      cancelable: true,
      ...init,
    });
    from.dispatchEvent(e);
    return e;
  };
  panel.addEventListener("keydown", (e) => s.c().onApprovalKey(e));
  for (const mods of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
    send(panel, { key: "c", ...mods });
    assert.equal(document.activeElement, panel, "a shortcut is not a letter");
  }
  const button = document.createElement("button");
  panel.append(button);
  button.focus();
  send(button, { key: " " });
  assert.equal(document.activeElement, button, "Space presses the button");
  panel.focus();
  const typed = send(panel, { key: "a" });
  assert.equal(document.activeElement, field);
  assert.equal(typed.defaultPrevented, false, "the letter lands in the field");
  // With no composer on the page, nothing moves.
  field.remove();
  panel.focus();
  send(panel, { key: "a" });
  assert.equal(document.activeElement, panel);
  panel.remove();
  await s.hook.unmount();
});

test("isWriting: a field with text, a terminal and a dialog keep the keyboard", async () => {
  const { isWriting } = await load("a11y.ts");
  assert.equal(isWriting(null), false);
  document.body.innerHTML =
    '<input id="a" value="x"><input id="b"><div class="xterm"><textarea id="c"></textarea></div><div aria-modal="true"><button id="d"></button></div>';
  const at = (id) => isWriting(document.getElementById(id));
  assert.deepEqual(["a", "b", "c", "d"].map(at), [true, false, true, true]);
  document.body.innerHTML = "";
});

test("a typed command's question that comes back after a session switch is dropped", async () => {
  let release;
  const s = await shell(
    () =>
      new Promise((r) => {
        release = () => r(json({ needs_approval: true }));
      }),
  );
  const pending = s.c().runShellLine("rm -rf build");
  await tick();
  // The person picks another session before the gateway answers.
  s.rs.sessionRef.current = "s2";
  release();
  await pending;
  assert.equal(s.rs.approval, null, "no card from s1 on s2");
  assert.equal(s.api.calls.length, 1);
  // A question asked in s1 and answered after a switch to s2 runs nothing in s2.
  s.rs.sessionRef.current = "s1";
  const again = s.c().runShellLine("rm -rf build");
  await tick();
  release();
  await again;
  const id = s.rs.approval.id;
  s.rs.sessionRef.current = "s2";
  await s.c().answerApproval(id, true, true);
  await tick();
  assert.deepEqual(
    s.api.calls.map((c) => c.path),
    ["/v1/sessions/s1/shell", "/v1/sessions/s1/shell"],
    "no approved run in s2",
  );
  await s.hook.unmount();
});

test("allowing every command can be taken back, and says so when it cannot", async () => {
  let reply = () => json({});
  const s = await shell(() => reply());
  s.lists.sessions[0].auto_approve = true;
  await s.c().stopAutoApprove();
  assert.deepEqual(s.api.calls[0].body, { enabled: false });
  assert.equal(s.api.calls[0].path, "/v1/sessions/s1/auto-approve");
  assert.equal(s.lists.sessions[0].auto_approve, false);
  reply = () => json({}, 500);
  await s.c().stopAutoApprove();
  reply = () => {
    throw new TypeError("offline");
  };
  await s.c().stopAutoApprove();
  assert.deepEqual(s.states, [
    ["could not stop allowing all commands", true],
    ["could not stop allowing all commands", true],
  ]);
  await s.hook.unmount();
});
