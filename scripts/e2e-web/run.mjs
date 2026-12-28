// Drives the web UI of a gateway with a browser (see scripts/e2e-web.sh).
//
//   node scripts/e2e-web/run.mjs BINARY FOLDER
//
// Each check is something that once broke and that no test of a single module could see: it takes
// the page, the stream and the gateway together. A check starts on a page of its own.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import http from "node:http";
import { createRequire } from "node:module";
import { join } from "node:path";
import { startModel } from "./model.mjs";

const [binary, out] = process.argv.slice(2);
const WAIT_MS = 10_000;
const COULD_NOT_RUN = 2;

let playwright;
try {
  playwright = createRequire(import.meta.url)("playwright");
} catch {
  console.error(
    "ERROR: Playwright is not installed; scripts/e2e-web.sh says how",
  );
  process.exit(COULD_NOT_RUN);
}

const pause = (ms) => new Promise((done) => setTimeout(done, ms));

// until waits for something to be true, and fails saying what was awaited.
async function until(what, check) {
  for (const end = Date.now() + WAIT_MS; Date.now() < end;) {
    if (await check()) {
      return;
    }
    await pause(50);
  }
  assert.fail(`waited ${WAIT_MS / 1000} s for: ${what}`);
}

async function freePort() {
  const server = http.createServer();
  await new Promise((ready) => server.listen(0, "127.0.0.1", ready));
  const { port } = server.address();
  await new Promise((closed) => server.close(closed));
  return port;
}

// startGateway runs the binary in a home of its own, on the model given.
async function startGateway(modelPort) {
  const port = await freePort();
  const work = join(out, "work");
  mkdirSync(work, { recursive: true });
  writeFileSync(join(out, "task.txt"), "unused\n");
  writeFileSync(
    join(out, "config.yaml"),
    `task_source:
  kind: file
  path: ${out}/task.txt
anchor:
  kind: command
  command: sh
  args: ["-c", "true"]
  expect_exit: 0
  timeout: 30s
sandbox:
  kind: none
llm:
  provider: openai
  model: simulated
  base_url: http://127.0.0.1:${modelPort}/v1
  timeout: 30s
  max_attempts: 1
agent:
  workspace_dir: ${work}
gateway:
  enabled: true
  webui: true
  listen: "127.0.0.1:${port}"
  token_file: "${out}/gateway.token"
`,
  );
  let log = "";
  const child = spawn(binary, ["-config", join(out, "config.yaml"), "-serve"], {
    cwd: work,
    env: { PATH: process.env.PATH, HOME: out, MOTITA_LLM_API_KEY: "test" },
  });
  child.on("error", (e) => (log += e.message));
  child.stdout.on("data", (d) => (log += d));
  child.stderr.on("data", (d) => (log += d));
  const base = `http://127.0.0.1:${port}`;
  try {
    await until("the gateway to answer", () =>
      fetch(base).then(
        (r) => r.ok,
        () => false,
      ),
    );
  } catch (e) {
    child.kill();
    console.error(`${e.message}\n${log}`);
    process.exit(COULD_NOT_RUN);
  }
  return { child, base, log: () => log };
}

const model = await startModel();
const gateway = await startGateway(model.address().port);
const token = readFileSync(join(out, "gateway.token"), "utf8").trim();
const HEADERS = { Authorization: `Bearer ${token}`, "X-Motita": "1" };
const browser = await playwright.chromium.launch();

async function api(path, method = "GET", data = undefined) {
  const res = await fetch(gateway.base + path, {
    method,
    headers: { ...HEADERS, "Content-Type": "application/json" },
    body: data && JSON.stringify(data),
  });
  assert.ok(res.ok, `${method} ${path} answered ${res.status}`);
  return res.json().catch(() => undefined);
}

const newSession = async (title) => {
  const { id } = await api("/v1/sessions", "POST", {});
  await api(`/v1/sessions/${id}`, "PATCH", { title });
  return id;
};

// keepOnly deletes every conversation but one.
const keepOnly = async (id) => {
  for (const s of (await api("/v1/sessions")).sessions) {
    if (s.id !== id) {
      await api(`/v1/sessions/${s.id}`, "DELETE");
    }
  }
};

// The parts of the page the checks look at.
const composer = (page) => page.locator("textarea").first();
const conversation = (page) => page.locator("[data-chat-loading]");
const question = (page) => page.locator("fieldset");
// open loads the page, on a conversation when one is given, and waits until it can be used.
const open = async (page, id = "") => {
  await page.goto(`${gateway.base}/${id && `?session=${id}`}`);
  await page.locator(".state-pill", { hasText: "ready" }).waitFor();
};
const send = async (page, text) => {
  await composer(page).fill(text);
  await composer(page).press("Enter");
};
// shown waits for a text of the conversation to be really in view: a layer over it, or an opacity of
// zero, leaves the text in the document and the person with nothing.
const shown = (page, text) =>
  until(`"${text}" to be seen`, () =>
    conversation(page).evaluate((root, wanted) => {
      const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      while (walk.nextNode()) {
        const el = walk.currentNode.parentElement;
        if (walk.currentNode.data.includes(wanted)) {
          const r = el.getBoundingClientRect();
          const top = document.elementFromPoint(
            r.x + Math.min(r.width / 2, 20),
            r.y + Math.min(r.height / 2, 8),
          );
          if (
            el.checkVisibility({ opacityProperty: true }) &&
            (el.contains(top) || top?.contains(el))
          ) {
            return true;
          }
        }
      }
      return false;
    }, text),
  );

const checks = [];
const check = (name, run) => checks.push({ name, run });

check(
  "the first message of an empty gateway is seen, and its answer",
  async (page) => {
    await keepOnly("");
    await open(page);
    // The time a person takes to begin: what covers the conversation while it loads has gone.
    await pause(1000);
    await send(page, "hello, SLOW as you like");
    await shown(page, "A short answer.");
    await shown(page, "hello, SLOW as you like");
  },
);

check(
  "leaving a conversation while it answers takes nothing of it along",
  async (page) => {
    const a = await newSession("First one");
    const b = await newSession("Second one");
    await open(page, a);
    await send(page, "a LONG answer");
    await shown(page, "piece-5");
    await page.getByRole("button", { name: "Second one" }).first().click();
    await until("the other conversation", () => page.url().includes(b));
    await pause(500);
    assert.doesNotMatch(await conversation(page).innerText(), /piece-/);
    await page.getByRole("button", { name: "First one" }).first().click();
    await shown(page, "piece-59");
  },
);

check(
  "deleting the last conversation leaves a page that works",
  async (page) => {
    const id = await newSession("The last one");
    await open(page, id);
    await keepOnly(id);
    const more = page.getByRole("button", { name: "More actions" });
    await until(
      "one conversation in the list",
      async () => (await more.count()) === 1,
    );
    await more.click();
    await page.locator(".row-menu-item", { hasText: "Delete" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByRole("button", { name: /^Delete/ }).click();
    await until("the conversation to go", async () => {
      const { sessions } = await api("/v1/sessions");
      return !sessions.some((s) => s.id === id);
    });
    await dialog.waitFor({ state: "detached" });
    await send(page, "still there?");
    await shown(page, "still there?");
    await shown(page, "A short answer.");
  },
);

check(
  "a question that arrives while typing takes neither the keys nor the Enter",
  async (page) => {
    const id = await newSession("Asks first");
    await open(page, id);
    await send(page, "SLOW RUN:sudo -n true");
    const text = "and when you are done read the notes too";
    await composer(page).pressSequentially(text, { delay: 60 });
    await question(page).waitFor();
    assert.equal(await composer(page).inputValue(), text);
    await composer(page).press("End");
    await composer(page).pressSequentially(" please");
    await composer(page).press("Enter");
    await until(
      "the note to be sent",
      async () => (await composer(page).inputValue()) === "",
    );
    await pause(500);
    assert.ok(await question(page).isVisible(), "the question is still asked");
    assert.doesNotMatch(await conversation(page).innerText(), /A short answer/);
    await question(page).getByRole("button", { name: "No" }).click();
    await question(page).waitFor({ state: "detached" });
    await shown(page, "A short answer.");
  },
);

check(
  "the agents drawer says how each finding of a review ended",
  async (page) => {
    const id = await newSession("Reviewed");
    const row = {
      state: "passed",
      started: "2026-01-01T00:00:00Z",
      finished: "2026-01-01T00:01:00Z",
      elapsed_ms: 60000,
      tokens: { input: 1000, output: 100 },
      calls: 1,
    };
    const finding = {
      title:
        "the total is wrong when the list of prices is empty, and nothing says so to whoever reads it",
      file: "internal/cart/total.go:41",
      severity: "high",
      detail: "Total([]) returns 1",
      found_by: ["correctness"],
      outcome: "not_checked_again",
    };
    const reviews = [
      {
        round: 1,
        done: true,
        reviewers: 3,
        missing: ["safety"],
        edited: true,
        findings: [finding, { title: "no test", outcome: "fixed" }],
      },
    ];
    await page.route(`**/v1/sessions/${id}/agents`, (route) =>
      route.fulfill({
        json: {
          agents: [
            { ...row, id: "main", purpose: "add a cart", reviews },
            { ...row, id: "a1", parent: "main", purpose: "review it" },
          ],
        },
      }),
    );
    await open(page, id);
    await page.getByRole("button", { name: "AGENTS" }).click();
    const panel = page.locator("#agents-panel");
    await panel.getByText("did not finish: safety").waitFor();
    await panel.getByText("fixed", { exact: true }).waitFor();
    // How it ended stays in view beside a long title.
    const outcome = panel.getByText("not checked again");
    await outcome.waitFor();
    // The drawer slides in: it is measured once it is still.
    await until("the outcome inside the panel", async () => {
      const box = await outcome.boundingBox();
      const frame = await panel.boundingBox();
      return (
        box.x >= frame.x &&
        box.x + box.width <= frame.x + frame.width &&
        box.x + box.width <= page.viewportSize().width
      );
    });
    const detail = panel.getByText("Total([]) returns 1");
    assert.ok(!(await detail.isVisible()), "the detail starts folded");
    await panel.getByText(finding.title).click();
    await detail.waitFor();
    await panel.getByText("found by: correctness").waitFor();
  },
);

check(
  "a message that could not be sent comes back to be sent again",
  async (page) => {
    const id = await newSession("Offline");
    await open(page, id);
    await page.route("**/run", (route) => route.abort());
    await send(page, "do not lose this");
    await until("the text back", async () =>
      (await composer(page).inputValue()).includes("do not lose this"),
    );
  },
);

check("a dialog takes the focus, and Escape closes it", async (page) => {
  await open(page);
  await page.locator("aside").getByRole("button", { name: "Skills" }).click();
  const dialog = page.getByRole("dialog");
  await until("the focus in the dialog", () =>
    dialog.evaluate((d) => d.contains(document.activeElement)),
  );
  await page.keyboard.press("Escape");
  await dialog.waitFor({ state: "detached" });
});

check(
  "a page the gateway was updated under says that it has to be reloaded",
  async (page) => {
    // The new build has other names for its parts, and its document names another bundle.
    await page.route("**/assets/Settings-*.js", (route) =>
      route.fulfill({ status: 404 }),
    );
    await page.route(`${gateway.base}/`, (route) => {
      if (route.request().resourceType() === "document") {
        return route.continue();
      }
      return route.fulfill({
        body: '<script src="/assets/index-new.js"></script>',
      });
    });
    await open(page);
    await page
      .locator("aside")
      .getByRole("button", { name: "Settings" })
      .click();
    await page.getByRole("button", { name: "Reload page" }).waitFor();
  },
);

let failed = 0;
for (const { name, run } of checks) {
  const context = await browser.newContext({
    locale: "en-US",
    viewport: { width: 1280, height: 860 },
    // What a check answers in place of the gateway has to reach the page, not the worker's copies.
    serviceWorkers: "block",
  });
  context.setDefaultTimeout(WAIT_MS);
  const signIn = await context.request.post(
    `${gateway.base}/v1/webui/session`,
    {
      headers: HEADERS,
      data: {},
    },
  );
  assert.ok(signIn.ok(), `the page's sign-in answered ${signIn.status()}`);
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const started = Date.now();
  try {
    await run(page);
    assert.deepEqual(errors, [], "the page threw");
    console.log(`  ok    ${name} (${Date.now() - started} ms)`);
  } catch (e) {
    failed++;
    console.log(`  FAIL  ${name}\n${e.message}\n${errors.join("\n")}`);
    if (process.env.E2E_SHOTS) {
      await page.screenshot({
        path: join(process.env.E2E_SHOTS, `e2e-web-${failed}.png`),
      });
    }
  }
  await context.close();
}

await browser.close();
gateway.child.kill();
model.closeAllConnections();
model.close();
if (failed) {
  console.log(
    `${failed} of ${checks.length} checks failed; the gateway said:\n${gateway.log()}`,
  );
  process.exit(1);
}
console.log(`${checks.length} checks passed`);
