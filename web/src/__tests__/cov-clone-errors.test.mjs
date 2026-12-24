// What is said and offered when a repository could not be read, by the code the gateway gives.
// Run with: node --test web/src/__tests__/cov-clone-errors.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { bundle } from "./cov-projects-helpers.mjs";

const { cloneMessage, connectionFor, CloneError } = await bundle({
  "cloneErrors.ts": ["cloneMessage", "connectionFor", "CloneError"],
});

test("each failure the person can put right says how", () => {
  const about = { host: "git.corp", command: "ssh git@git.corp" };
  for (const [code, says] of [
    ["git_ssh_key", /git\.corp does not let this computer's SSH key/],
    ["git_host_key", /never connected to git\.corp.*ssh git@git\.corp$/],
    ["git_host_key_changed", /git\.corp is not the server.*ssh git@git\.corp$/],
    ["git_certificate", /certificate of git\.corp.*ssh git@git\.corp$/],
  ]) {
    assert.match(cloneMessage({ code, ...about }), says);
    assert.equal(connectionFor({ code, ...about }), null);
  }
  assert.match(cloneMessage({ code: "git_host_key" }), /never connected to ,/);
  assert.equal(cloneMessage({ error: "fatal: no" }), "fatal: no");
  assert.equal(cloneMessage({}), "");
});

test("a missing login offers the host it is for", () => {
  const code = "git_auth_required";
  assert.match(cloneMessage({ code }), /needs a login/);
  assert.deepEqual(connectionFor({ code, service: "github" }), {
    service: "github",
  });
  assert.deepEqual(connectionFor({ code, kind: "git", host: "git.corp" }), {
    selfHosted: { kind: "git", host: "git.corp" },
  });
  // With neither the person picks the host.
  assert.deepEqual(connectionFor({ code, kind: "git" }), {});
  assert.deepEqual(connectionFor({ code }), {});
});

test("a refusal as an error keeps what was refused", () => {
  const e = new CloneError({ error: "no" }, 409);
  assert.equal(e.message, "no");
  assert.deepEqual(e.refusal, { error: "no" });
  assert.equal(new CloneError({}, 502).message, "HTTP 502");
});
