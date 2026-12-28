// What the reviews of an ultracode run found, in the agents drawer (AgentReviews.tsx).
import test from "node:test";
import assert from "node:assert/strict";
import { setupDom, load, text } from "./cov-render-helpers.mjs";
import { mounter } from "./cov-shell-helpers.mjs";

setupDom();
const { AgentReviews } = await load("AgentReviews.tsx");
const { progressText } = await load("appParse.ts");
const es = (await import("../i18n.es.ts")).default;
const { h } = await import("preact");
const mount = await mounter();

const main = (...reviews) => ({ id: "main", purpose: "x", reviews });
const show = (...reviews) =>
  mount(h(AgentReviews, { agents: [main(...reviews), { id: "a1" }] }));
const heads = (root) => [...root.querySelectorAll("h4")].map(text);

test("a run with no review shows nothing", async () => {
  const { root, done } = await mount(
    h(AgentReviews, { agents: [{ id: "main" }] }),
  );
  assert.equal(root.innerHTML, "");
  await done();
});

test("every finding says how it ended, and unfolds what is known of it", async () => {
  const outcomes = [
    ["checking", "being checked", "is-"],
    ["refuted", "refuted", "is-"],
    ["not_passed_on", "not passed on", "is-"],
    ["sent_back", "sent back to be fixed", "is-busy"],
    ["fixed", "fixed", "is-ok"],
    ["found_again", "found again", "is-warn"],
    ["not_checked_again", "not checked again", "is-warn"],
    ["open", "left open", "is-warn"],
    ["from_a_newer_gateway", "from_a_newer_gateway", "is-"],
  ];
  const { root, done } = await show({
    round: 1,
    done: true,
    reviewers: 3,
    findings: outcomes.map(([outcome]) => ({ title: "t", outcome })),
  });
  assert.deepEqual(heads(root), ["Review 1 · 9 findings"]);
  const marks = [...root.querySelectorAll(".review-outcome")];
  assert.deepEqual(
    marks.map((m) => [text(m), m.classList[1]]),
    outcomes.map(([, words, tone]) => [words, tone]),
  );
  assert.equal(text(root.querySelector(".review-facts")), "");
  await done();

  const full = await show({
    round: 1,
    done: true,
    reviewers: 3,
    findings: [
      {
        title: "no newline",
        file: "made.txt:1",
        severity: "low",
        detail: "cat shows it",
        found_by: ["correctness", "safety"],
        outcome: "open",
        why: "it is so",
        unchecked: true,
      },
    ],
  });
  assert.deepEqual(heads(full.root), ["Review 1 · 1 finding"]);
  assert.equal(full.root.querySelector("details").open, false);
  const facts = [...full.root.querySelector(".review-facts").children];
  assert.deepEqual(facts.map(text), [
    "made.txt:1",
    "low",
    "found by: correctness, safety",
    "no second agent confirmed it",
  ]);
  assert.equal(text(full.root.querySelector("pre")), "cat shows it");
  assert.equal(text(full.root.querySelector(".review-why")), "why: it is so");
  await full.done();
});

test("a review that a reviewer did not finish never reads as clean", async () => {
  const { root, done } = await show(
    { round: 1, done: false, reviewers: 3 },
    { round: 2, done: true, reviewers: 3 },
    { round: 3, done: true, reviewers: 3, missing: ["safety"], edited: true },
    { round: 4, done: true, reviewers: 1, missing: ["safety"] },
  );
  assert.deepEqual(heads(root), [
    "Review 1 · the reviewers are reading",
    "Review 2 · nothing found",
    "Review 3 · nothing found by the ones that finished · did not finish: safety · the change was edited after it",
    "Review 4 · NOT reviewed: no reviewer finished",
  ]);
  await done();
});

test("the review's words are all in Spanish too", async () => {
  const { readFileSync } = await import("node:fs");
  const source = readFileSync(
    new URL("../AgentReviews.tsx", import.meta.url),
    "utf8",
  );
  const words = [
    ...source.matchAll(/\b(?:t|tf)\(\s*"([^"]+)"/g),
    ...source.matchAll(/^ {2}\w+: \["([^"]+)"/gm),
  ].map((m) => m[1]);
  words.push("1 finding", "{n} findings", "correctness", "completeness");
  assert.ok(words.length > 18, "the scan found the words");
  assert.deepEqual(
    words.filter((w) => !es[w]),
    [],
  );
  const line =
    "ultracode: the review found nothing to fix, but 1 of 3 reviewers did not finish";
  assert.equal(progressText(line), line);
});
