# Motita — the full guide

<sub>[← Back to the README](../README.md) · [Reference](REFERENCE.md) · [Website](https://motita.kodingvibes.com/)</sub>

Everything the README leaves out: how the loop works, every provider, the terminal and
browser interfaces, the gateway, guardrails and how it is tested.

**The AI agent that has to prove it finished.**

Every other agent asks you to trust it. motita doesn't ask — it runs a real
check, and only the check can declare the task done. If the check fails, the
agent gets the real error back and tries again. If it can't pass, it says so and
stops.

One static binary. No Docker. No dependencies. It runs on a 2008 netbook with
484 MB of RAM.

Bring your own model: an API key, or a subscription you already pay for (ChatGPT,
GitHub Copilot, Claude, Qwen). Give it a big job and it can split the work across
background agents, each on its own git branch, and show you what every one of them is
doing, for how long and at what cost in tokens.

---

## The problem with every other agent

You give an AI agent a task. It says _"done"_. You check. It wasn't done.

Worse: it _sounded_ done. Confident, detailed, plausible. So you shipped it.

That isn't a bug in one model — it's the architecture. When the model is both the
worker and the judge of its own work, "done" means "the model felt like
stopping". And a language model will always produce a sentence that sounds like
success, because producing plausible sentences is the one thing it is
guaranteed to do well.

## The model proposes, your code disposes

motita splits every task in three, and the model only ever gets to _propose_.

```mermaid
flowchart TD
    T([Task]) --> B["<b>B · Reasoning engine</b><br/>Reads the task, proposes an action.<br/><i>It never gets to declare success.</i>"]
    B --> C["<b>C · Sandbox</b><br/>Runs the action in its own directory, under real<br/>limits: memory, CPU, time, and no network when you say so."]
    C --> A["<b>A · The anchor</b> — <i>your code, not AI</i><br/>Runs your check: exit code, output pattern,<br/>your own invariants. It has no opinions."]
    A --> V{"What does the<br/>check say?"}
    V -- "FAIL" --> R["The failing command, its real output and<br/>the verdict go back to the model"]
    R -- "retry" --> B
    R -. "out of retries" .-> E["<b>Escalate</b> — and say so.<br/>Never a fake PASS."]
    V -- "PASS" --> F["The final action runs:<br/>commit · publish · notify"]
    V -. "no anchor configured" .-> E

    style A fill:#1f6feb22,stroke:#1f6feb
    style E fill:#f8514922,stroke:#f85149
    style F fill:#3fb95022,stroke:#3fb950
```

**The one rule that makes it work: the model can _propose_ a `PASS`, but only
layer A can _declare_ one.** With no real check behind it, nothing is ever declared
`PASS`: a batch run with `anchor.kind: none` refuses to start, and an interactive one
reports every result as unverified. There is no "trust me" mode — a `PASS` with nothing
behind it is the exact failure this architecture exists to prevent.

| Layer                        | What it is                                                                                                                                                                                                                                                                                      | Why it matters                                                                                                                                                         |
| ---------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **A · The anchor**           | Deterministic code. By default it **reads the gate the project already declares** (`.motita/anchor`, a Makefile's `check`/`test`, `go test ./...`, a `package.json`'s `lint`/`typecheck`/`test`, `cargo test`, `pytest`); or it runs your own command and checks, exit code and output pattern. | It cannot be talked into a different answer. Fast, boring, predictable.                                                                                                |
| **B · The reasoning engine** | A hand-written client for the OpenAI chat and Responses APIs, Anthropic, Gemini, Copilot and Qwen, plus the official `claude` CLI for a Claude subscription. It counts the tokens each provider reports, per agent.                                                                             | Point it at OpenAI, Codex, Claude, Gemini, Qwen, Copilot, Ollama (local or Cloud), Groq, OpenRouter, DeepSeek, or your own box. Nothing else in the agent knows which. |
| **C · The sandbox**          | Runs the proposed action under real limits, with its HOME, temporary files and installed toolchains kept **outside** your repository.                                                                                                                                                           | And it **tells you what it could not apply** instead of pretending the isolation is stronger than it is.                                                               |

## Why that changes what you get

```mermaid
sequenceDiagram
    autonumber
    participant You
    participant Agent
    participant Check as Your check (A)
    You->>Agent: task, and the command that proves it
    Agent->>Agent: propose an action
    Agent->>Check: run it
    Check-->>Agent: FAIL, with the real error
    Note over Agent: fixes the actual problem,<br/>not a re-roll of the dice
    Agent->>Check: run it again
    Check-->>Agent: PASS
    Agent->>You: done — and here is what proved it
```

**Retries that learn something.** When a check fails, the agent gets the failing
command, its real output, and the structured verdict back.

**Nothing is "working" because it sounded like it.** The end-to-end test asserts
the result **on the filesystem**, not in what the agent says about itself. The
simulated model in that test gets it wrong on purpose on the first attempt and
corrects itself on the second, so the whole recovery loop is exercised for real
on every commit.

**Your exit code means something.** `0` when every task passed its check, `1` when
any failed, `2` for a bad configuration. Drop it in cron or systemd and it behaves
like a program, not like a chatbot.

## Long tasks, without wasted rounds

A check that decides is only half of it; the other half is getting there without
burning the round budget. A real session on this repository is the reason for most of
what follows: about 130 rounds over 35 minutes, 51 replies that could not be used, 22
rounds spent installing a toolchain, and a gate that could never pass because `make` was
not on its `PATH`. The same kind of task now finishes in about a minute.

- **Replies that can't come back malformed.** With the `claude-code` provider the next
  action is requested with a JSON schema the CLI enforces. With every other provider the
  reply is read tolerantly: every candidate is tried, stray control characters are
  repaired, and commands written as pseudo tool calls are still read as commands.
- **Files are written, not escaped.** `write_file` and `edit_file` (one exact
  search/replace block) change files without a heredoc or an inline script, confined to
  the workspace and refused in read-only mode.
- **Toolchains are installed once.** Commands run with `HOME` and `TMPDIR` under
  `sandbox.tools_dir` (`~/.motita-tools` by default), outside the repository; a toolchain
  unpacked into `tools/<name>/` is on `PATH` from the next command, in every later
  session, and for the anchor too. Long gates get `sandbox.check_timeout` (15 minutes)
  instead of the per-command limit.
- **A failing check is not waved through.** A claim of done while a check the run
  executed itself is still red is sent back, including one whose exit status was hidden
  behind `| tail`.
- **Old failures are named, not blamed.** When the project's own gate fails on a claim
  of done, the failing checks are run once on a clean checkout of the tree the run
  started from (`anchor.baseline`). A check that failed there too is reported as
  already failing; one that passed there is a breakage the run caused, and the rejection
  says so. A check you configured states the goal and is never excused this way.
- **An answer does not wait for the gate.** A request that only needed reading (an
  investigation, a question about the code) claims done over a tree it never changed. The
  project's own gate is not run then: it judges a change, and there is none. A run that
  changed a file at any point, a gate the run rewrote, and a check you configured are
  still judged as before.

## It runs where nothing else runs

motita is written in **pure Go: standard library only, zero external
dependencies, no cgo**. `go.mod` has no `require` line. There is no `go.sum`,
nothing to vendor, nothing to patch.

The result is a **single static binary** — copy it to a machine over `scp`, walk
away, and it works. No Go toolchain, no runtime, no container, no dependency tree
you'll regret in two years.

|                    |                                                                                 |
| ------------------ | ------------------------------------------------------------------------------- |
| **Linux**          | `386`, `amd64`, `arm` (ARMv7), `arm64`                                          |
| **Android**        | `arm64` (Termux)                                                                |
| **Windows**        | `386`, `amd64`, `arm64`                                                         |
| **macOS**          | `amd64`, `arm64`                                                                |
| **Published size** | 23.5 – 25.0 MiB per binary (measured on all 10 binaries of the v4.35.0 release) |

`386` is a **first-class target**, not an afterthought nobody tests. The
end-to-end suite builds the agent and runs it inside a real 32-bit container, so
what gets verified is the artifact you download, not a rebuild of it.

## Install

```sh
curl -fsSL https://motita.kodingvibes.com/install.sh | sh
```

On Windows, in PowerShell:

```powershell
irm https://motita.kodingvibes.com/install.ps1 | iex
```

Both scripts are also served from the GitHub Pages mirror,
`https://madkoding.github.io/motita/install.sh` and `.../install.ps1`.

That is the same installer for Windows: it detects the architecture, downloads
the matching `.exe`, verifies it against the release's `SHA256SUMS`, and puts it
on your `PATH` without administrator rights. Everything below applies to both.

Both installers also check `SHA256SUMS.sig`, the signature over `SHA256SUMS` made with
the project's release key. The checksum alone catches a corrupted download; the signature
is what refuses a replaced release. The check needs **OpenSSL 3**:

- **Linux**: most distributions ship it. On Termux: `pkg install openssl`.
- **macOS**: the system `openssl` is LibreSSL and cannot check the signature. Run
  `brew install openssl@3`, then `export PATH="$(brew --prefix openssl@3)/bin:$PATH"`,
  then the install line.
- **Windows**: Git for Windows carries one, or `winget install ShiningLight.OpenSSL.Light`.

Without OpenSSL 3 the installer stops and installs nothing. `MOTITA_INSECURE_SKIP_VERIFY=1`
installs without the check (not recommended). A signature that does not verify always stops
the install.

```mermaid
flowchart LR
    D["Detects your OS<br/>and architecture"] --> G["Downloads the<br/>matching binary"]
    G --> S["Verifies it against the<br/>release's SHA256SUMS"]
    S -- "mismatch" --> X["Stops.<br/>Your system is untouched."]
    S -- "matches" --> I["Installs without root"]
    I --> R["Runs it once"]
    R --> OK(["It installed <i>and</i> it starts"])

    style X fill:#f8514922,stroke:#f85149
    style OK fill:#3fb95022,stroke:#3fb950
```

That last step is the part most installers skip, and it's the one failure that
matters: a binary that installs but won't start.

Then:

```sh
motita
```

That's it. If no configuration exists, a short setup launches automatically —
no need to know about `motita config`. It shows where you are (`[2/5]`), lets you move through
every list with `↑` `↓` (or type the number, or the answer itself), takes the highlighted value
when you press Enter, masks a key as you paste it, and writes nothing until you have seen the
result:

1. **Provider**: OpenAI, OpenAI Codex, GitHub Copilot, Ollama (local or Cloud), Anthropic
   (Claude), your Claude subscription through Claude Code, Google Gemini, or Qwen — each
   one listed with what it takes to connect (an API key, a login, nothing).
2. **Connect**: the endpoint where it can vary (any OpenAI-compatible host; Ollama on your
   machine or in the cloud), then the sign-in: **log in with your account** — open a link
   in your browser (and, for device logins, enter a one-time code) — or paste an API key.
   A login that fails is offered again instead of ending the setup.
3. **Model**: each provider ships curated defaults (the first one is marked
   _recommended_), Ollama lists what your server actually has, or type any model ID.
4. **Check**: what decides whether a task is really done. This is the question other
   tools never ask — and the default answer is **detect it from the project**, so one
   configuration works on every repository (`check`/`test` from a Makefile,
   `go test ./...`, a `package.json`'s `lint`/`typecheck`/`test`, `cargo test`). A
   project with an unusual build names its own gate in `.motita/anchor`, one command per
   line.
5. **Review and save**: every answer on one screen, the key masked. `n` goes through the
   questions again; Enter saves.

![The setup](screenshots/wizard-onboard.png)

<sub>The first-run setup: each provider says what it needs, Ollama is asked where it runs, and
an unreachable server is explained instead of dumped as a dial error.</sub>

![Review and save](screenshots/wizard-review.png)

<sub>Nothing is written before the review. The summary says what to do before the first task.</sub>

![Direct login in the setup](screenshots/wizard-auth.png)

<sub>For Copilot, Codex, Gemini and Qwen: log in with your account, no API key needed.</sub>

Running the setup again — `/config` inside motita, or `motita config` — is how you change
the provider, the key, the model or the check. It **offers to keep** the key and the login
you already have, keeps the previous configuration as `motita.yaml.bak`, and the new setup
**takes effect immediately** in the session you ran it from.

When the setup is saved it asks **what next**: continue in the TUI, start the gateway (the
WebUI) or exit. Without a terminal, or with the answers given in advance, it is not asked and
the command ends as before.

### Providers and how each one authenticates

| Provider (`llm.provider`) | API key (variable)                            | Account login                                                | Protocol                                                 |
| ------------------------- | --------------------------------------------- | ------------------------------------------------------------ | -------------------------------------------------------- |
| `openai`                  | `OPENAI_API_KEY` / `MOTITA_LLM_API_KEY`       | —                                                            | `/chat/completions` (any OpenAI-compatible host)         |
| `codex`                   | `CODEX_API_KEY` (an older `OPENAI_API_KEY` still works while Codex is the default) | **Sign in with ChatGPT** (PKCE; Plus/Pro/Business plans)     | `/responses`                                             |
| `copilot`                 | `GITHUB_COPILOT_TOKEN` (a GitHub OAuth token) | **GitHub device code** (active Copilot subscription)         | `/chat/completions`, session token renewed every ~30 min |
| `ollama`                  | `MOTITA_OLLAMA_API_KEY` (rarely needed; a local server takes none; `ollama-cloud` uses `OLLAMA_API_KEY`) | — (a local server needs nothing)                             | `/chat/completions`                                      |
| `anthropic`               | `ANTHROPIC_API_KEY`                           | — (see `claude-code`)                                        | `/v1/messages`                                           |
| `claude-code`             | —                                             | `claude auth login` (Anthropic's own CLI holds it)           | the `claude` CLI                                         |
| `gemini`                  | `GEMINI_API_KEY`                              | **Google login** with your own OAuth client, or gcloud's ADC | `generateContent`                                        |
| `qwen`                    | `DASHSCOPE_API_KEY`                           | a DashScope key only (the qwen.ai login ended 2026-04-15)    | `/chat/completions`                                      |

Logins live in `~/.motita/auth/<provider>.json` (`0600`, override the directory with
`MOTITA_AUTH_DIR`) together with their refresh token; motita renews the access token
before it expires and once more if the server refuses it. An API key always wins over a
stored login. A key you paste goes into a separate `0600` file beside the configuration
(`~/.motita/motita.env`), never into the config, so the config can be committed and shared.
motita reads that file on its own — nothing has to be sourced — and a variable exported in
your shell still wins over it.

- **Claude subscriptions** are reached only through the `claude-code` provider: Anthropic
  allows Pro/Max plans in its own Claude Code client, so motita drives that client instead
  of borrowing its OAuth identity.
- **Gemini login** needs an OAuth client you own: either run
  `gcloud auth application-default login --client-id-file=client_secret.json --scopes='https://www.googleapis.com/auth/cloud-platform,https://www.googleapis.com/auth/generative-language.retriever'`
  (the wizard copies those credentials), or export `MOTITA_GEMINI_CLIENT_ID` and
  `MOTITA_GEMINI_CLIENT_SECRET` for a _Desktop app_ client. The calls are billed to the
  Google Cloud project you name.
- **Codex login** receives the browser on `http://localhost:1455`. On a machine the browser
  cannot reach (SSH), paste the URL the browser ends on into the wizard.
- **Ollama**: the wizard asks whether it runs locally (`http://localhost:11434/v1`, no key)
  or on Ollama Cloud.

### Your Claude subscription, through Claude Code

The `claude-code` provider runs motita on your Claude Pro or Max plan by starting the
official `claude` CLI as its model. You need [Claude Code](https://code.claude.com/docs/en/setup)
installed and logged in once with `claude auth login`. motita never reads or stores those
credentials, and it clears `ANTHROPIC_API_KEY` and the other backend overrides from claude's
environment so your subscription login is the one that gets used. motita still runs its own
loop, tools and sandbox: claude only answers with text and tool calls.

```yaml
llm:
  provider: claude-code
  model: sonnet # or opus, haiku, fable, or a full model id
```

`/models` lists the models your account offers, as claude's own picker does, and
`/models <id>` switches to one. `llm.reasoning` becomes claude's `--effort` (off switches
thinking off), and `llm.max_tokens` caps each answer. claude runs in motita's working
directory, which it reports to the model (it loads no `CLAUDE.md` or settings from it), and
the directory stays the same across turns, so every turn can reuse the prompt cache. Set
`MOTITA_CLAUDE_BIN` if `claude` is not on your `PATH`.

## A terminal interface you'll actually want to use

Run it with no arguments and you get a full TUI. Written against the standard library
alone — it's the same binary, not a wrapper around something else.

**It works in the folder you run it from.** Launch `motita` inside a project and the agent
reads, edits and runs commands there. Come back to the same folder and you are in the
conversation it had; `/new` starts another one in it. The top bar names the folder. See
[where a conversation works](REFERENCE.md#where-the-terminal-works).

![The interface right after the setup](screenshots/tui-welcome.png)

The screen has five parts, and each fact is in one of them:

- **The header says who is answering**: the provider and model, how hard it thinks, the folder,
  and — in words, not just a red dot — when there is no API key and how to add one.
- **The work area says what it will do and what it did**: the plan, each step in plain words with
  how it went and how long it took, and the answer under them.
- **The side panel says how**: a line for each thought, the one being written as it grows, and
  every command with its result. `Ctrl+B` or `/sidebar` hides it, `Shift+↑` `Shift+↓` or the wheel
  over it scroll it. A window narrower than 100 columns has no panel, and each step then carries
  its command.
- **The status row says what is going on**: the phase, the time and the actions so far while a
  task runs, how the last one ended after it, and how much of the model's context is in use.
- **The input box says what Enter will do**: its title is the mode. **Task** makes changes
  and proves them with your check; **Plan** (press `Tab`) only reads and explains. Under it are
  the keys that work right now — while you type a command, while a task runs, while you scroll
  back — instead of a manual.

![A task under way](screenshots/tui-working.png)

- **Each mode has its colour** — orange for Task, violet for Plan, teal for Auto — and everything
  turns amber while the agent waits for your answer. What moves says something: a light travels the
  header while a task runs and crosses it once, green or red, when it ends. `ui.motion: reduced`
  keeps it all still, see [the reference](REFERENCE.md#motion-in-the-terminal).
- **You stay in control while it works**: `Esc` stops the running task (on the gateway
  too), the conversation scrolls, and a message typed meanwhile is queued and sent when
  the task finishes.
- **`↑` `↓` and `Enter` choose everything**: the first screen, the commands (`/`), the models,
  the conversations, the git hosts, the reasoning level, the language, the saved files, the
  agent's questions and its approvals. Typing narrows a list, `Esc` goes back one step, and the
  names and letters still work for whoever knows them. The setup works the same way: `Esc`
  returns to the question before, and its review changes one answer without repeating the rest.
- **`?` shows every command and key**, and `Enter` runs the highlighted command. A plain word is
  always a message: typing `new` or `good` never runs a command by accident.
- **`Ctrl+P` and `Ctrl+N` bring back what you sent**, `Tab` and `Shift+Tab` go through the modes.
- **"Always" means the whole session**: approving a command that way runs every later one of this
  session without asking. The top bar says so while it lasts, and `/approvals` takes it back.
- **In English or in Spanish**: the terminal, the browser and the setup follow your
  system's language, or the one you choose (`ui.language`, see [the reference](REFERENCE.md#the-interface-language)). `/language es` switches
  at once, and the choice is saved for every interface.
- **A failed turn says what to do**: the error as it happened, plus a hint for the
  failures newcomers meet first — a local Ollama that is not running, a key the provider
  refused, a model that does not exist, a rate limit.

![A failed turn with its hint](screenshots/tui-error-hint.png)

**The same process is also a gateway.** It listens on **loopback** (`127.0.0.1:7477`) by
default, so only this machine reaches it. The terminal you are looking at is one of its
**clients**, so a web page or a phone can join the same conversation, with the same
procedure library and the same memory. The supported way to reach it from another
machine is a tunnel: `ssh -N -L 7477:127.0.0.1:7477 the-host`. To expose it on the network
instead, set `gateway.listen` to a LAN address or `0.0.0.0:7477` — it speaks **plain HTTP**
(there is **no TLS** in this version, and the gateway warns about it when it opens), so the
token travels unencrypted. Once exposed it enforces **no origin rules** until you add them to
`gateway.allow`:

```yaml
gateway:
  listen: "0.0.0.0:7477" # explicit: every interface, plain HTTP
  allow: ["lan"] # only the local network; everything else still gets in
  allow: ["lan", "!any"] # the local network ONLY — usually what you want
  allow: ["!any"] # this machine only
  allow: ["10.0.0.5"] # one machine, everything else still gets in
  allow: ["!192.168.1.0/24"] # everything except one network
```

Rules are an ordered list, the first one that matches decides, and loopback is always
allowed — so a rule set can never lock you out of the machine you configured it on. The
token is what stands between the network and an agent that runs commands here; the rules
say where that token may come from.

**The two halves come apart.** `-serve` runs the gateway and no interface; `-connect` runs the
interface and no gateway:

```bash
# on the machine that runs the commands
motita -serve -gateway 127.0.0.1:7477

# anywhere else — no sandbox, no reasoning engine, no agent in this process
motita -connect 127.0.0.1:7477 -tui
motita -connect 127.0.0.1:7477 -session s7f3a1c9e -tui
motita -connect 127.0.0.1:7477 -p "how many files are there?"
```

A process in `-connect` mode builds **no sandbox, no procedure library and no reasoning
engine** — all three belong to the machine running the gateway. That is what lets it run
where the agent could never run: a laptop, a phone, a tablet — through the tunnel
above.

Inside the interface, `/sessions` lists the conversations the gateway holds — marking the
one you are on and naming any with a run in flight — and `/attach <id>` moves to another
one. `/new` opens a new session of its own and `/back` returns to the one you left last.
Moving between sessions works while the agent is working: the run keeps going in its own
session, nothing of it shows up in the one you moved to, and the status line counts the
other sessions that are still working. `/sessions` also names each session's model and how
many of the gateway's sessions are in use.

**If your terminal goes away** (an ssh connection that drops, a window that closes), the work goes
on without it. Connect again and go back to where you were:

```bash
motita --continue      # this folder's conversation, or the last one you used in any folder
motita --resume        # choose it from the list
motita --resume <id>   # that one; motita prints the id when you leave
```

A turn that is still running is followed live from there. Inside the interface, `/resume` does the
same. See [when the terminal goes away](REFERENCE.md#when-the-terminal-goes-away).

The **model belongs to the session**: `/models <id>` (or the model picker in the web
interface) changes it for this conversation only, and every other session keeps its own,
across a restart too. Switching it in a conversation that already has turns is allowed and
comes with a warning: the new model takes over a transcript another one wrote, and a turn
still running finishes with the old one. `/new` is the clean way to try another model.

The token is **read** from `gateway.token`, never minted, and a `-session` the
gateway does not hold is refused at start with the list of the ones it does.

`/artifacts` lists the files the agent saved in the conversation (a report, a page, a
diagram); `/artifacts <name>` shows a text file and `/artifacts save <name>` writes it to
the current directory, never over a file that is already there. Artifacts older than
`gateway.artifact_days` (30 by default; `0` keeps them) are deleted, and so are the ones of
sessions and projects that no longer exist.

### The browser interface, from the same port

The gateway serves a web interface **from its own port** — no second server, no second
address, and no CORS, because the page and the API share an origin. It comes up with the
gateway (`gateway.webui: false` turns it off):

With `gateway.listen: "0.0.0.0:7477"` it reports both how far it reaches and where to open it:

```
$ motita gateway start
the gateway is running at http://127.0.0.1:7477 (pid 4211, v0.5.0-72-gcadb33f)

this gateway is listening on every interface (port 7477): any machine that can
reach this host may connect, subject to the rules below.
no origin rules are set, so EVERY origin is accepted (gateway.allow is empty).
add a rule to gateway.allow to narrow it: "lan", an address, a network, or
"!any" for this machine only.
there is no TLS, so the token travels in clear text to every one of them.
browsers only allow notifications over https (or localhost): use an SSH tunnel
or a TLS proxy in front of the gateway (docs/GUIDE.md, "Desktop notifications need https").

ACCESS TOKEN
  <token>
  (also kept in the token file; the page and every client ask for it once)

INTERFACE: open one of these in a browser and paste the token when it asks
  INTERFACE     ADDRESS
  this machine  http://127.0.0.1:7477
  eth0          http://192.168.1.20:7477
  wlan0         http://10.0.0.5:7477
```

Notice the two answers: **where the socket is open** and **who may use it**. The first row is a
loopback address because a wildcard bind has to be normalised into something a client can
actually dial — which is exactly why the exposure is reported separately rather than read
out of the address.

The other rows exist for the same reason. The address a _remote_ browser needs cannot be
derived from the listener, and asking the operator to substitute their own address is a
networking question asked at the moment they are least equipped to answer it — the symptom
being a page that reports `not connected` with nothing to explain why. So the addresses this
host actually answers on are printed instead, each next to its interface so you can tell
the networks apart, IPv4 first, with the container-only bridges left out because nothing
outside the machine can reach them. The token is printed **once**, above the table, and no
address carries it: an address can be read out or shared without handing over the key.

The page asks for the token the first time; pasting it there, or opening an address with
`#t=<token>` appended, has the same effect.

A token in the URL rides in the **fragment**, which a browser never sends to the server, and
the page immediately trades it for an `HttpOnly`, `SameSite=Strict` cookie whose value is
an **HMAC of the token** rather than the token itself. So a cookie lifted from a browser
is not a reusable credential, nothing is stored server-side, and **rotating the token
invalidates every cookie** with nothing to clean up. The page is served without a token —
like a login form — and therefore holds no secret at all.

The token is **not a setting to configure**. Nothing in the YAML mints it and nothing needs
to: the gateway generates one the first time it starts, keeps it in `gateway.token_file`
(mode 0600) and prints it when it starts. The page asks for that printed token, never for one
"to configure", because that reading sends people hunting for a key that was never meant to
exist.

The page paints the conversation the gateway already has, streams a turn live, resumes
from the last event it saw when the connection drops, and shows an approval with the
command **whole** (or, once you choose "allow all commands" for a session, says which
command ran on that standing answer). Around the conversation:

- **Answers rendered as Markdown**, and a conversation that does not move under you
  while you read.
- **A thinking drawer** with the model's reasoning as it streams, and **a terminal
  drawer** with every command and its output. While nothing runs in the session, the
  terminal drawer ends in a prompt: a line typed there runs like `!cmd` from the composer
  (the session's folder, the Security policy and sandbox, a lone `cd` kept, ↑/↓ for the
  lines typed before); while the agent works it says so instead.
- **A PTY drawer**, under the TTY tab: a real terminal on the session's shell (Linux), for
  commands that ask for input. Opening it starts the shell; it stays alive while the drawer
  is closed and ends with `exit`, its **end** button or a change of session. It waits while
  the agent works, and the agent waits while it is open.
- **An agents drawer** with the run's background agents: purpose, state, elapsed time,
  tokens (input, output, cache) and, once one finishes, its summary and the command that
  merges its branch; with ultracode on, what its reviews found and how each finding ended.
- **The steps of a turn collapse into a counter** ("12 actions") that opens on click;
  `gateway.show_actions: true` lists them instead.
- **A language selector** in the sidebar: Automatic (the browser's), English or Español.
  It is saved in the configuration, so the terminal changes with it.
- **A report you can check** at the end of a task: what changed, how it was verified,
  the risks, and the screenshots the agent saved under `.motita/previews/`, first.
- **Projects and sessions** in the sidebar, checkpoints to go back, the skill library
  and the schedules, and failures reported in a toast instead of a silent nothing.
- It installs as an app (PWA).

**Desktop notifications need https.** When a pull request's CI ends the page shows a
toast (Settings → Notifications → *Notice when a CI ends*, on by default, on any address). It
can also put up a desktop notification while its tab is in the background, but browsers only
allow those on a secure origin: `https://`, or `localhost`. Two ways to get one:

- **An SSH tunnel** (`ssh -N -L 7477:127.0.0.1:7477 the-host`) makes the page
  `http://localhost:7477`, which already counts as secure on a computer.
- **A reverse proxy that terminates TLS**, which is the way for a phone. Leave the gateway on
  loopback and put the proxy in front; with [Caddy](https://caddyserver.com) and a domain that
  points at the host, the certificate is obtained for you:

  ```
  motita.example.com {
  	reverse_proxy 127.0.0.1:7477
  }
  ```

  The gateway reads `X-Forwarded-Proto`, which Caddy sends, so the cookie is marked `Secure`
  and the page's own requests pass the origin check. Every request now reaches the gateway from
  loopback, so `gateway.allow` no longer says who gets in: the proxy and the token do. For a
  name only the local network knows, `tls internal` makes Caddy sign its own certificate, and
  each device has to trust Caddy's root certificate once.

Once allowed, **Send** under *Test notification* shows one on the spot. When the browser has
refused them, the same section lists where this browser, or the installed app, keeps the
permission.

**Phone notifications** (Settings → Notifications → *Phone notifications*) arrive even with the
page closed: the gateway itself sends them through the browser's push service (standard Web
Push, signed with a key the gateway creates in `~/.motita/push`), for the same steps of a pull
request the toast tells. They need the same secure address (Tailscale's `tailscale serve` gives
one), and on an iPhone or iPad the page added to the home screen (Share → *Add to Home Screen*,
iOS 16.4 or later) and opened from there. A tap opens the session. **Send** under *Test on this
device* sends one through the whole path: gateway, push service, phone.

It is compiled into the binary: the shell every visit downloads is **596 KiB**, against a
**1,120 KiB** budget, with the heavy parts (syntax highlighting, formulas, diagrams, the
emoji set) loaded only when a message needs them. A test fails if the assets outgrow it.

### More than one conversation at a time

A gateway holds **several conversations at once**, each with its own run slot, its
own transcript, and its own approval prompt. Two clients working at the same time
do not wait for each other, and a second run in the _same_ conversation is refused
with a `409` instead of being queued: one conversation has one slot, and saying so
is more useful than pretending otherwise.

Every conversation endpoint names the conversation it is about — the default one
included, because there is no second way in:

```sh
curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:7477/v1/sessions
# {"sessions":[{"id":"default","created":"...","last_used":"...","running":false}]}

curl -X POST -H "Authorization: Bearer $TOKEN" http://127.0.0.1:7477/v1/sessions
# {"id":"s7f3a1c9e"} — now drive /v1/sessions/s7f3a1c9e/task

curl -H "Authorization: Bearer $TOKEN" http://127.0.0.1:7477/v1/sessions/default/config
curl -X DELETE -H "Authorization: Bearer $TOKEN" \
  http://127.0.0.1:7477/v1/sessions/s7f3a1c9e
```

| Endpoint                                                                                                       | What it does                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| -------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GET /v1/health`                                                                                               | the only one that needs no token: liveness                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `GET` `POST /v1/projects` · `DELETE /v1/projects/{id}`                                                         | the repositories motita works on; adding one runs `git init` when it is not a repository yet                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `GET /v1/sessions/{id}/artifacts` · `GET` `PUT` `DELETE /v1/sessions/{id}/artifacts/{name}`                    | the files the agent saved for you under `.motita/artifacts/` (a report, a page, a diagram) or you uploaded (`PUT`, raw body), kept in `~/.motita/artifacts/` after the run ends and until the session is deleted; `?scope=project` reads what every session of the project saved; `?download=1` serves one as an attachment; `POST .../{name}/pin` (`{"pinned":true}`) exempts a file from the retention, and the list says when each unpinned one expires. A run's `done` event lists the artifacts it made. Limits: 50 files and 5 MB each per folder, 500 MB in all |
| `GET /v1/memory` · `GET` `PUT` `DELETE /v1/memory/entry?path=` · `DELETE /v1/memory/folder?path=` · `POST /v1/memory/rename` · `GET /v1/memory/search?q=` · `GET /v1/memory/graph` | the memory in `~/.motita/memory/`: the list of entries with their `namespaces` and the folder; one entry with `meta` (author, date, tags), its `links` (each with the `path` it resolves to, absent while the entry does not exist) and `backlinks`; `PUT` with `{"body":"…","create":true}` saves it (`create` refuses to replace one) and makes the folders; `rename` takes `{"from","to"}`, rewrites the `[[links]]` that led to the entry and answers `{"updated":n}`; `search` answers `hits` (each with `namespace`, `heading`, `snippet`, the whole section as `block`, `author`, `date`), `related` (through links) and a `warning`; it takes `namespace`, `author`, `since`, `until`, `graph=1` and `limit`, which win over the same filters written inline in `q`; `graph` answers `nodes` (path, title, links in and out), `edges` and how many links point at entries that do not exist yet |
| `GET /v1/boxes`, `DELETE /v1/boxes`, `DELETE /v1/boxes/{id}` | the service containers Motita started to test a project (`{"runtime": "podman", "boxes": [{id, name, image, status, created}]}`); remove one by id or name, or all of them. Only containers carrying the `motita.box` label are touched. Settings → Security shows them |
| `GET /v1/fs/dirs?path=` | the folders inside `path` (the user's home when empty), `{path, parent, home, root, dirs:[{name,path,git}]}`: folders only, hidden ones left out, for the folder browser of the project dialogs. With `sandbox.disk_access: full` it reaches the whole disk; otherwise it only lists the workspace and answers 403 elsewhere; `sensitive` marks the system's own trees. On Windows `path=@drives` lists the drives (`C:\`, `D:\`…), the top of each drive has it above, and macOS and Linux share the one tree from `/`. `POST /v1/fs/dirs` `{"path","name"}` makes a folder inside one (full disk only) |
| `POST /v1/projects` `{"path":"/abs/folder"}` · `PATCH /v1/projects/{id}` `{"path":…}` | a project in a folder outside the workspace, only with `sandbox.disk_access: full` (403 otherwise). The folder must exist and cannot be the disk's root, the workspace or another project's folder; it is used as it is (an empty one becomes a repository) and is never deleted with the project. `PATCH` re-anchors a project without moving anything: 409 while it has sessions or other repositories |
| Main branch refresh | nothing updates a project's main branch by itself: the project menu's "Update main branch" (`POST /v1/projects/{id}/main/refresh`) brings it up to date from origin (fetch and fast-forward only). A clean checkout on the branch moves forward, a checkout on another branch has the branch advanced in place without switching, and one with uncommitted work or a diverged history is left untouched. Why it could not be done is `main_warning` in `GET /v1/projects`, and the sidebar marks the project as outdated. It answers 200 with the `main_warning` that remains, 404 for an unknown project, 409 while another update of it runs. A project in a folder of the user's own outside the workspace (`sandbox.disk_access: full`) is not switched back to its main branch by itself when its last session closes either |
| Session branches | every session of a project has a base branch (`base_branch` in its status: the project's main branch, as configured, when the repository has it) and a branch of its own (`motita/<id>` in a worktree of its own; a session in the project's folder works on whatever work branch it makes). A new thread's branch starts from the main branch, brought up to date from origin first (forward only, never a dirty checkout), never from whatever the folder has checked out. `mergeable` compares with the base. When a pull request opened from the project's folder (or from a repository inside a plain project folder) ends, merged or closed, that checkout goes back to its main branch and is brought up to date, if it has no uncommitted changes; after a merge the session's own branch is deleted even when the host squashed it, unless it holds commits that are nowhere else (made after the last push), a branch of the user's own only when git agrees it is merged. A thread's worktree keeps its branch until the thread is deleted, and a deleted thread takes its branch with it, in each repository where every commit of the branch is somewhere else too; where one is not, the branch stays. Integrating a session is only done when no repository is left behind: with a conflict in one of several, the session goes on and can be integrated again. The agent is told its branch and its base in the session's context note. The sidebar shows each session's branch (`branch motita/<id> → main`). A thread whose pull request was merged gives its worktree back at once when the checkout is clean and no run is in flight (`worktree_released` in its status, "worktree released" in its row); it continues isolated and a restart does not recreate the checkout. The project menu offers "Return to main branch" (`POST /v1/projects/{id}/main/return`) when the folder is on another branch: a checkout of the main branch by the user's word, carrying uncommitted changes when git can and answering 409 with git's reason when it cannot, then a fast-forward from origin (`{branch, main_warning}`) |
| `missing_deps` in `GET /v1/projects` | the dependency folders the project's repositories need and do not have, read live: `[{path,manager,dir,command}]` for a `composer.json` with no `vendor/` or a `package.json` with no `node_modules/` (at the root or one folder down; a manifest that lists no dependencies needs none). The sidebar shows a "no deps" notice with the commands, and the session's agent is told to install them first and, when it cannot (no network), to report the check as not run instead of faking a pass |
| `no_gate`, `tests_lost` in `GET /v1/projects` · `POST /v1/projects/{id}/tests/accept` | `no_gate` (read live) marks a project whose folder declares no gate for the anchor (no `.motita/anchor`, Makefile `check`/`test`, `go.mod`, `package.json`, `Cargo.toml` or `pyproject.toml`): its sessions finish unverified, and the sidebar shows a "no gate" tag. `tests_lost` `{was,now}` appears when the tests the folder declares fell below the most it has had (`go test` over no tests exits 0, so deleting them is a green run); it is found on the 15-minute look at origin, shown as a "−N tests" tag and pushed to the phones once. `tests/accept` takes today's count as the new floor (the project menu's "Accept the lower test count"). Every task starts from that floor, so a PASS over fewer tests is refused even when they were lost between tasks. The gate also runs a Makefile `cover`/`coverage` target (when only `test` exists) and the `test:coverage`/`coverage` npm scripts, so lowering a coverage minimum fails the task |
| `DELETE /v1/projects/{id}/main` | moves the project's own repository into a folder of its own (`<project>/<name>`) and leaves the project as a plain folder that holds its repositories, nothing deleted; refused with 409 while a session is running or has its own copy of the repository (merge or delete those sessions first) |
| `GET /v1/projects/{id}/deletion-preview`                                                                       | what deleting a project would discard, before you confirm with `?force=1`; with `?folder=delete` also the commits no remote has in the repositories the folder holds                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `GET /v1/git/accounts` · `DELETE /v1/git/accounts/{id}`                                                        | the git hosts, who you are on each, and how each can be connected; disconnect one                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `POST /v1/git/connect` · `GET` `DELETE /v1/git/flows/{id}` · `POST …/paste`                                    | log in to a host (device code, browser code, or a token); poll, cancel or finish a login in progress                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `GET /v1/git/repos?service=&q=&page=`                                                                          | your repositories on a connected host, for the new-project picker (`409 git_auth_required` when a login is missing)                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `GET` `POST /v1/sessions`                                                                                      | list what is held, or open one more (in a project: its own worktree and branch; the project's main branch is brought up to date in the background, without delaying the answer)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `GET` `PATCH` `DELETE /v1/sessions/{id}`                                                                       | that conversation's figures (`running`, `agents_running`, branch, changes), rename it, or close it and give its worktree back                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `GET /v1/sessions/{id}/deletion-preview`                                                                       | the work a deletion would lose (uncommitted changes, and in a session of a plain folder the files and repositories made at its top), and in `kept_branches` the commits that stay on the session's branch; `DELETE …?force=1` confirms                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `POST /v1/sessions/{id}/task` `/plan`                                                                          | run a task (or a read-only one), streamed as server-sent events                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `GET /v1/sessions/{id}/events?from=<seq>` `/run`                                                               | re-attach to the run in flight from the last event seen, or ask whether there is one                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `POST /v1/sessions/{id}/cancel`                                                                                | stop the run                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `POST /v1/sessions/{id}/runs/approval` `/auto-approve`                                                         | answer a pending confirmation, or allow every command for this session                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `GET /v1/sessions/{id}/agents`                                                                                 | the run's agents: purpose, state, elapsed time, tokens, branch, reviews                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `GET /v1/sessions/{id}/checkpoints` · `POST …/checkpoints/{turn}/restore`                                      | the turns you can go back to; the conversation always rewinds, the files only with `{"files":true}`                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `PUT /v1/sessions/{id}/checkpoints/{turn}/answers`                                                              | how the suggestions of that turn's report were answered (buttons pressed, the turn sent to apply them), kept once so the card shows them again                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `PUT /v1/sessions/{id}/checkpoints/{turn}/question-answers`                                                     | how the questions that turn asked were answered (one answer per question, the turn sent with them), kept once so the card shows them again                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `POST /v1/sessions/{id}/merge` `/continue`                                                                     | the agent integrates the session's branch (the session becomes read-only), or a fresh session starts from the updated base                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `POST /v1/sessions/{id}/project`                                                                               | moves a session that has no project into one (`{"project_id"}`): same conversation, its own worktree there; refused while it works                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `GET /v1/sessions/{id}/pr` · `POST …/pr` `/pr/fix` `/pr/merge`                                                 | the session's pull request and its CI (with whether the host would merge it, and what the gateway is doing about it); open it with the agent; send the agent to fix a failing CI again; merge it once the CI passed                                                                                                                                                                                                                                                                                                                                                    |
| `GET /v1/sessions/{id}/messages` `/report`                                                                     | the transcript, and the conversation so far                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `GET` `PUT /v1/sessions/{id}/plan`                                                                             | the plan the conversation keeps word for word through compactions and restarts (`{"plan"}`; empty drops it)                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `GET /v1/sessions/{id}/config` `/models` `/model-list` `/providers` `/questions` `/skills`                     | the read-only views                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `PATCH /v1/sessions/{id}/config` · `POST …/reasoning` `/ultracode` `/reset`                                  | change the provider or the model, the thinking budget, ultracode (`{"enabled"}`), start over                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `POST /v1/sessions/{id}/config/reload`                                                                         | apply the configuration file as it is now (what `/config` calls after the setup)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `GET /v1/sessions/{id}/ws`                                                                                     | **WebSocket**: bidirectional, flag-based message protocol (see below)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `GET` `POST /v1/schedules` · `PATCH` `DELETE /v1/schedules/{id}` · `POST …/run`                                | tasks that fire on their own: list, add, pause, retarget, remove, run now                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `GET` `POST /v1/skills` · `GET` `DELETE /v1/skills/{name}` · `GET /v1/skills/archived` · `/v1/skills/proposed` | the procedure library: index, write, read, delete (a shipped one is refused with `409`), the archive, and the background review's proposals to accept or reject                                                                                                                                                                                                                                                                                                                                                                                                        |
| `POST /v1/skills/{name}/pin` `/restore` `/disable`                                                             | exempt one from curation, bring it back, or turn it off                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `GET /v1/curator` `POST /v1/curator/run`                                                                       | the maintenance pass: report it, or run one                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `GET /v1/update/check` `POST /v1/update/run`                                                                   | is there a newer release, and install it (verified against `SHA256SUMS` and run once first; the old binary stays as `motita.old`)                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `POST /v1/shutdown`                                                                                            | stop this gateway gracefully; what `gateway stop` uses on Windows (bearer token only, not the browser cookie)                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `GET /v1/commands`                                                                                             | the slash commands, for a client that offers them                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `GET` `PUT /v1/ui`                                                                                             | the interface language: auto, en or es, saved in the configuration                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| `GET /v1/llm` · `PUT /v1/llm/default` · `PUT` `DELETE /v1/llm/providers/{id}` · `POST …/test`                  | the LLM providers: list, save a key or endpoint, remove it, test it, pick the default model                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |

The default conversation belongs to the process that started the gateway: closing it
is refused, because that process would be left talking to a conversation that no
longer exists. `gateway.max_sessions` caps how many a process holds IN MEMORY (`0`
means the built-in default, 64); the ceiling bounds how many transcripts are
resident — conversations beyond it stay on disk and are re-materialised on demand.

**Tasks that fire on their own** live in `~/.motita/schedules/`, one JSON file each, and are
driven through `/v1/schedules`. The cadence is a duration (`30m`, `24h`), not a cron
expression, and a task fires **into a conversation that already exists** — so a scheduled turn
appears in that session's transcript and is attachable like any other. A scheduled run has
nobody to ask, so a command the policy wants to confirm is **refused** and the record says why;
the documented escape hatch for unattended work is `agent.policy.enforce=false`.

**The port is 7477 by default**, chosen because IANA leaves it unassigned, nothing
well known uses it, and it sits below the ephemeral range a Linux box hands out by
default. Some hosts widen that range (this one goes down to 1024), in which case a
fixed port can occasionally collide with an outgoing connection — if a start fails
with `address already in use`, pick another with `-gateway 127.0.0.1:<port>`.

### Memory: collections, chunks and hybrid recall

The **Memory** button in the web interface's sidebar opens what you and Motita want to remember
(it replaces the old Notes window). It is still plain `.md` files, now in `~/.motita/memory/`
(no database, and nothing but your Markdown in that folder), so the same folder opens in Obsidian.
The first start after the upgrade renames `~/.motita/notes/` to `~/.motita/memory/`; nothing is
rewritten and nothing is lost. The old scan that wrote project, session and architecture notes is
gone: the memory holds what you or the agent write, and what the agent writes it signs.

How it is organised (a hybrid retrieval architecture):

1. **Collections (namespaces).** The first folder of an entry is its collection, so `Engineering/`
   and `HR/` never mix; entries at the top are `General`. A search can be limited to one
   (`ns:HR` in the text, or the collection selector); with none, all are searched.
2. **Contextual chunks and metadata.** An entry is cut into passages at its headings and every
   passage is indexed with the entry title and its heading trail in front, so "Rollback" under
   "Deploys" is found as such. Optional front matter gives **author**, **date** and **tags**
   (`---` block; an entry without one uses the file's modified time). Filter with `author:Ana`,
   `since:2026-01-01`, `until:2026-06-30`, or the filters of the window.
3. **Parent-child.** The small passage (child, up to about 480 characters) is what is matched;
   the answer carries the whole section it belongs to (parent, up to about 2400 characters), so
   the agent reads context, not a fragment, and cites `[[Title]] (path) › Heading`.
4. **Graph (optional).** `graph:1`, or **Follow links**, also returns the entries linked from the
   best three answers (one hop, up to four), each marked with the entry it was reached through.

Recall is **hybrid**: BM25 word search and a *holographic* memory, merged by reciprocal rank fusion.
The holographic memory is a vector-symbolic (hyperdimensional) one: every word has a random
512-dimension code, a passage is the superposition of its words' contexts, and title and heading
are bound to their role by element-wise product, so similar passages have a high cosine without any
model, any download or any network.

**The index survives a restart.** The search index (passages, word postings, vectors, link graph)
is derived from the files and kept as a cache in `~/.motita/cache/memory/`, one file per memory
folder, outside the memory itself. A restart starts from that copy instead of building the index
again (seconds on a large memory); a copy that is missing, unreadable or of another version is just
rebuilt from the files. When entries change only those files are read again, and a large memory
(2000 passages or more) keeps the vector space it learned and encodes only the new passages in it,
until they reach a tenth of the whole; then it learns the space again. Deleting the cache folder is
always safe.

**Per project.** A session that works in a project sees the memory through that project: what the
agent writes under a bare title goes into the project's collection (named after the project's
title, its folder when it has none, never a session's worktree: e.g. `Motita/Decisions.md`; a new
entry there records `project:` and the `repos:` it holds), a bare title it reads or adds to is looked for there first,
and a search ranks that collection's passages first without hiding the rest. A title that starts
with `/` (`/Preferences`) is written at the top of the memory, for what holds in every project. A
search that names a collection (`ns:Name`) is answered as asked, and sessions outside a project
see the memory as before.

- **Tree and editor.** Collections and entries on the left; the open entry is a preview you can
  switch to a text editor. A draft is saved with the Save button, when you open another entry and
  when you close the window. A byline says, in words, what kind of memory the entry is, who wrote it
  ("Motita" for the agent), when, and its project and repositories; the front matter they come
  from is only shown in the editor.
- **Kinds of memory.** Like a brain, every entry is one kind: fact, episode ("What happened"),
  decision, preference, person, procedure ("How it is done") or lesson. It is the `type:` property
  of the front matter; the agent sets it when it remembers (`type:decision Deploys :: …` in task
  mode, the `type` argument in plan mode), and a search narrows by it (`type:decision`, or the
  "Kind of memory" filter).
- **Associations.** Entries are tied by named properties: `related`, `replaces`, `contradicts`,
  `depends_on`, `caused_by`, `part_of`, `example_of` (`replaces: "[[Old plan]]"`). A new entry the
  agent writes is associated with the closest ones on its own (`related`), and a fact remembered
  without a title goes into the entry that already covers it. The open entry lists them under
  "Associated with", grouped by how.
- **Wiki links.** `[[Peru]]`, `[[trips/Peru]]`, `[[Peru#Food|the food]]` resolve as in Obsidian
  (a bare name matches an entry of that name in any folder, the shallowest wins). A link to an
  entry that does not exist yet creates it. Backlinks are listed under each entry.
- **Map.** The Map button draws the entries as spheres joined by their links (3D where the browser
  has WebGL), coloured by kind of memory once any entry has one (by collection before that). The
  look at an entry beside the map shows its kind, author and associations.
- **Reorganize the memory.** From the "⋯" menu: a copy of the whole memory is kept first (in
  `~/.motita/memory-backups/<date>`), then the summary model sorts every entry without a kind,
  gives a clear title to the ones without one, merges duplicates, ties a newer fact to the one it
  replaces, marks contradictions and associates related entries; the old `Projects/<folder>`
  lessons move to `<project>/Lessons`. Links follow every move. It shows its progress, can be
  stopped, and ends with a summary and an Undo that puts the copy back. Without a model it only
  moves the lessons and associates close entries. API: `POST`/`GET`/`DELETE
  /v1/memory/reorganize`, `POST /v1/memory/reorganize/undo {"backup": "<name>"}`.
- **Review the memory.** Opens a conversation that runs the `reviewing-the-memory` skill over the
  whole memory: contradictions, stale entries, no source, broken links, orphans. It changes
  nothing until you agree.
- **The agent reads and writes it too.** Both modes have the same two tools over everything the
  agent knows: `recall` searches this conversation, the project's lessons, the memory and the
  procedure library (or one of them, with `in: memory`, `procedures`, `project` or `conversation`)
  and opens one entry or procedure in full; `remember` keeps something in one of them. In plan mode
  they are tools with `query`/`open`/`in` and `entry`/`content`/`in`; in task mode they are actions
  whose command starts with `in:<place>` (`"in:memory open: Japan"`, `"Trips/Japan :: the
  Markdown"`). In the memory, `remember` adds to the end of an entry or creates it, never replacing
  or deleting; it stamps `author: motita` and the date, and text goes through the secret redactor
  first. The older names (`search_memory`, `memory_append`, `search_skills`...) are still answered
  but no longer offered. The built-in skills `using-the-memory` and `reviewing-the-memory` teach
  the agent when to search, cite and record.
- **Rename.** Gives an entry another name in the same folder and rewrites the `[[links]]` that
  led to it.
- **Limits.** 5000 entries, 192 KB each; only `.md` files, no hidden folders, and no path that
  leaves the memory, symbolic links included.

### Projects, sessions, and going back

Point motita at a repository and it becomes a **project**. Every session in a project
works in **its own git worktree on its own branch** (`motita/<session>`), with the
project's dependency folders (`node_modules`, `.venv`, `vendor`, …) linked rather than
reinstalled. Two sessions never step on each other's files, and your own checkout is
never touched while they work.

- **Every turn is a checkpoint.** Go back to any of them: the conversation always
  rewinds, and the files too when you ask, after the current state is saved where it can
  be recovered.
- **The agent integrates its own work.** Ask for it (the button in the browser, or
  `POST …/merge`) and the agent commits what is left and merges the branch into the
  project's; the session then becomes read-only, and _continue_ opens a fresh session
  from the updated base.
- **Deleting asks first.** A session or project with uncommitted work shows exactly
  which files would be lost, and nothing is discarded until you confirm.
- **Procedures can belong to a project.** `<project>/.motita/skills/` is searched first
  and shadows the shared library.
- **Instruction files are read.** A session in a project reads `AGENTS.md` (or `CLAUDE.md`
  when a folder has no `AGENTS.md`) from the git root down to its working folder, plus your own
  `~/.motita/AGENTS.md`, up to 16 KB in all. They guide how to work; they never override your
  request, Settings → Security or the project's scope. Symbolic links are ignored.

### Git hosts: your computer's git, or connect once

**If git already works on your computer, there is nothing to connect.** motita uses the git it
finds there, in the terminal and in the browser alike: your global configuration, your saved
logins (the system keychain, `git-credential-store`, Git Credential Manager, `gh auth login`), your
SSH keys, `~/.ssh/config` and agent, and the key a folder names in its own `core.sshCommand`. The same logins open
the host's API, so listing your repositories, opening pull requests and following their CI work too
when git or `gh` keeps a token for the host. motita reads a login when it needs it and never stores
it. Settings → Git connections and `/git` say when a host is used this way.

Connect a host when git cannot sign in to it, when you only use SSH keys and want pull requests
(a key does not open the API), or to use another account. For that, connect motita to **GitHub,
GitLab, Bitbucket** or [any git server of your own](#a-git-server-of-your-own) from **Settings → Git connections** in the browser, or with
`/git connect` in the terminal. GitHub logs in with one click (a device code: open the
page, type the code, done); the other hosts do the same as soon as you give motita an OAuth
application of yours (`MOTITA_GITLAB_CLIENT_ID`, `MOTITA_BITBUCKET_CLIENT_ID` +
`MOTITA_BITBUCKET_CLIENT_SECRET`, or
`MOTITA_GITHUB_CLIENT_ID` to replace the default), and a token you create by hand always
works — it is checked against the host before it is saved.

**No OAuth application? Use a token.** Only GitHub has one-click login out of the box.
GitLab and Bitbucket need an OAuth application registered by whoever runs motita
(there is no public one to borrow), and until that exists those hosts say so in the
settings and offer a token instead. A token does everything the login does — clone, push,
list your repositories in the project dialog, open pull requests, read the CI — and is checked
against the host before it is saved. Create one at the page the dialog links to, and paste it in
Settings → Git connections, or run `/git connect <host> token` in the terminal:

| Host                | Create it at                                           | What it needs                                                                                                                                    |
| ------------------- | ------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| GitHub              | Settings → Developer settings → Personal access tokens | classic: `repo` and `workflow`; fine-grained: Contents, Pull requests (read and write), Actions and Metadata (read)                              |
| GitLab              | Preferences → Access tokens                            | `api`, `read_repository`, `write_repository`                                                                                                     |
| Bitbucket           | Personal settings → App passwords                      | Repositories and Pull requests (read and write), Account (read). It also asks for your **account name**: Bitbucket sends an app password with it |
| Gitea (self-hosted) | Settings → Applications                                | `repository` (read and write)                                                                                                                    |

Tokens are stored in `~/.motita/auth/` (`git-<host>.json`, mode 0600), never in the
configuration file. Disconnecting a host deletes its file.

#### A git server of your own

A repository can live on any server git can reach: a GitLab, Gitea, Forgejo or GitHub Enterprise of
your company, or a plain git server with nothing around it. Give its address where motita asks for a
repository, in any spelling git takes (`https://`, `http://`, `ssh://`, `user@server:path`, a folder).

- **If git on your computer already signs in to it, there is nothing to connect.** motita then asks
  the server what it is, and when it is a GitLab, a Gitea or a GitHub Enterprise it opens pull requests
  and follows their CI with the login git has.
- **If it does not, creating the project asks for the login** and goes on once you give it. You can also
  connect the server beforehand, with **Any git server** in Settings → Git connections or
  `/git connect git.example.com:8443` in the terminal: a user name, and a password or an access token.
  Write the port when it has one, and start with `http://` when it has no https. An access token is
  what lets motita open pull requests; a password signs git in and no more.
- **On a server with no API motita speaks**, everything git does works (clone, branches, commits, push)
  and the pull request, if the server has them, is opened on its own page.
- **Over SSH** the server has to know your key and your computer has to know the server: the first time,
  run `ssh git@git.example.com` in a terminal and accept its key.
- **A certificate of your own authority** works when git is told about it:
  `git config --global http.https://git.example.com/.sslCAInfo /path/to/ca.pem`. motita uses the same file
  to reach the server's API.

A login connected over https is never sent over http.

#### What a connection gives you

- **Creating a project** from a private repository asks for its login when git has none, and retries.
- **Worktrees see your credentials.** A session's git used to run with a `HOME` of its own
  and so found neither your `~/.gitconfig` nor any login. Now your global git configuration
  is passed through and motita acts as a credential helper (`motita git-credential`) for the
  hosts you connected, passing on to your own helpers what it has no login for, so `git clone`,
  `git pull` and `git push` work inside a session's worktree. Prompts for a password are turned off: a missing login fails fast and says so.
  The logins go only to a command you approved (a pull or a push asks first): a command
  that runs confined, unasked, gets neither the helper nor a way to read the login files,
  the configuration with its key, or your `~/.git-credentials`.
- **Commits and pull requests are semantic.** A `git commit -m` whose subject is not
  `type(scope): description` is refused before it is made, and so is a pull request title.
- **Pull requests, with the link.** The agent opens one with `motita forge pr create` (you
  are asked first, as for a push) and tells you where it is — `[owner/repo#12](url)`, never a
  bare number. It then offers to follow the pull request with `motita forge pr watch`, which
  waits **without the model**: motita reads the CI, the reviews and the merge state itself, with
  a pace that slows while nothing moves, and wakes the agent only when something needs it (a
  failed job with its log, a new comment or review, a conflict with the base). Waiting costs no
  tokens; only acting on an event does.
- **Create PR, and the CI followed for you.** A session with work shows **Create PR**. From
  then on the _gateway_ follows the CI (not the browser tab), and it also starts following a
  pull request the agent opened by itself when its run ends: when the CI fails it sends the agent
  to fix it, push after push, up to the project's limit (5 by default). New comments or reviews,
  and a branch that starts to conflict with its base, send the agent too, out of the same
  attempts. It stops when the CI passes,
  when the same checks also fail on the base branch, or when there is no CI. A toast (and a
  browser or terminal notification) tells you; **Merge** appears once the host would accept it,
  and a project can merge by itself (`auto_merge`), open the next session by itself
  (`auto_continue`), have the host merge the base into the branch when the base moves on
  (`auto_update_pr`, never a rebase or force-push; a conflict goes to the agent), choose merge/squash/rebase, and set the attempts. Reads of the host are
  conditional (ETag), slow down while nothing moves and back off when the host limits them. A merge done on the host's own page is noticed too. To try it end to end against a
  real repository, see [docs/PR-CI-MANUAL-TEST.md](PR-CI-MANUAL-TEST.md).
- **All the pull requests at a glance.** **Pull requests** in the sidebar lists the open pull
  requests of every project's repository (`GET /v1/pull-requests`): the CI of each (passed of
  total checks), whether the host would merge it (behind, conflict, blocked, draft) and the
  session that follows it. Failing ones come first. The gateway remembers the answer for 30 seconds;
  the refresh button asks the hosts again, and an open list refreshes itself every 30 seconds. It
  includes the other repositories of each project. A pull request that is behind its base has an
  **Update branch** button (the host merges the base in; no rebase, no force-push; GitHub and
  Gitea). The sidebar button shows how many have a failing CI, and a phone notification says when
  one turns red (checked every 15 minutes).

### Background agents, side by side

A task with independent pieces doesn't have to be done one piece at a time. The agent
can start **background agents** (`spawn_agent`) and collect them later (`wait_agents`):

- Each one starts from a snapshot of the current tree (uncommitted work included) and
  works in **its own worktree, on its own branch** (`motita/sub/…`). When it finishes,
  its report says what it did, how many files changed, and the command that merges it.
- At most `agent.max_parallel` run at once (3 by default; `0` turns the feature off). A
  claim of done while one is still running is sent back once; a second one cancels it.
- A background agent is held to **the project's own gate**, not to a check that states
  the whole task's goal, which one piece of it could never pass; the main agent's check
  judges the merged result.
- Nobody is watching a background agent, so it **never opens a question**: in a session
  where you allowed every command it runs what the main agent could, and otherwise a
  command that needs approval is refused with a reason.
- **You see all of it**: purpose, state, elapsed time, round, current activity and the
  tokens each one has spent, in the terminal (`Ctrl+G` or `/agents`, and a
  `≡ 2 running · 48.2k tok` segment in the footer) and in the browser's agents drawer.

Outside a repository there is nothing to branch, so a background agent runs read-only
and is good for research and review.

### Ultracode: more eyes on every task

Ultracode trades tokens and time for a result more agents have been on. It is **off by
default**, and it is a way of working, not one more reasoning level. With it on:

- **The work is shared.** The agent is told to plan a substantial request as a workflow of
  background agents: some to understand, some to change, some to verify. A question or a
  small edit is still just done.
- **The change is reviewed before it is done.** Once the project's checks pass, Motita itself
  starts three reviewers that did not write it, each looking for one kind of problem (bugs,
  what the request asked for and is missing, safety), and one more agent that tries to refute
  what they found. What stands goes back to the agent, which fixes it or says why it does not
  apply, and a fix is reviewed once more. The result says how many agents looked at it, what
  was left open and which reviewer did not finish.
- **You see what became of each finding**, in the terminal's agents panel and at the top of the
  browser's agents drawer: who found it and how it ended (see below).
- **The model thinks harder.** A session at `high` asks for the level above it for that task.
  A model that does not have it is asked again at `high`, so any provider works.

Nothing else is widened: the agents follow the same policy, approvals and sandbox, at most
`agent.max_parallel` at a time. With `0` there are no agents, and the task runs as usual and
says so.

| To use it | In the terminal | In the browser |
| --- | --- | --- |
| In this session | `/ultracode on`, `/ultracode off` (or `/effort ultracode`) | the **Ultracode** box behind the model's name, or the same commands |
| For one task | `/ultracode <text>`, or the word `ultracode` in the request | the same |
| In every new session | `agent.ultracode: true` | **Settings → Security → Ultracode in new sessions** |

Each finding ends in one of these, and only the program writes them:

| It says | It means |
| --- | --- |
| **refuted** | another agent showed it is wrong, so it was dropped; its reason is beside it |
| **fixed** | the next review read the change again and found it gone |
| **found again** | the next review found it still there; what came of it is in that review |
| **left open** | it stands, and the agent left the change as it was |
| **not checked again** | the change was edited after it, and no review says whether it is gone |
| **not passed on** | the review found more than the 8 it hands on |

While the run works, a finding is *being checked* or *sent back to be fixed*. *No second agent
confirmed it* marks one nobody could try to refute. A review that a reviewer did not finish names
that reviewer and never reads as clean. The panel has a line for each: in the terminal,
`/agents review` writes them in full in the conversation, and `/agents a2` does the same with what
agent `a2` said. In the browser, a click unfolds them. API keys, tokens and passwords of a known
shape show as `[REDACTED]`.

While it is on, the terminal's top bar and the page's header say `ultracode`. The word counts
only in what you type: not in backticks, a file name or a longer word, and not in a scheduled
task, a pull request's comment or a message from another session. Plan mode changes nothing,
so there it has no effect.

### Your other computers, from the same page

Every computer running a gateway can be opened from any other one: the sidebar lists them
under **Other computers**, and picking one shows its sessions and projects as if you had
opened its page, with how many runs it has in flight.

- **Found on its own** on the local network (a beacon every 15 seconds) and in your
  tailnet when Tailscale runs. Across any other VPN, **Add a computer** takes its address.
- **Connected by asking.** Leave the token empty and the other computer shows a card with a
  six-digit code that this one shows too: compare them and pick *Allow*. A computer with no
  screen (a server over SSH or a VPN) answers from its terminal:

  ```bash
  motita gateway computers        # who is asking, with the codes
  motita gateway allow 123 456    # lets in the one whose page shows that code (deny turns it away)
  ```

  Or type its gateway token (`motita gateway start -token-only` there prints it).
- **Encrypted and pinned.** Gateways speak TLS to each other and pin each other's
  certificate, so a machine in the middle makes the two codes differ.
- **Only private networks** are dialled: the LAN, unique-local and link-local ranges and
  the tailnet. The other computer must answer the network (`motita gateway setup`, *the
  local network*, which counts the tailnet's `100.64.x.x` too, on a computer that is itself on the tailnet) and let its port through
  its firewall; when nothing answers, the error says which of those to check.

**This computer's desktop.** With *Settings → Security → Control of this computer's
desktop* set to *Allowed, asking each step* (it is off, and asks for confirmation), the
agent can look at the screen and use the mouse, the keyboard and the windows, on Linux
(X11 or Wayland), macOS and Windows. Every step, a picture of the screen included, is
asked about first; allowing every command for the session allows them all. It never
reaches a background agent or a read-only session. The pictures are saved under
`.motita/previews/` and shown with the result.

### WebSocket: a bidirectional flag protocol

The SSE stream (`POST /task`, `GET /events`) is the existing way to follow a run. The
gateway also speaks **WebSocket** at `GET /v1/sessions/{id}/ws` — a persistent,
bidirectional connection for a client that wants a structured protocol with flags,
heartbeat, and push, rather than a one-shot HTTP request. It shares the same
conversation, the same token, and the same run slot as the HTTP API: a second transport,
not a second agent.

The WebSocket implementation is **standard library only** — the RFC 6455 handshake and
frame layer are hand-written (~200 lines), because a WebSocket library costs +150-200 KB
against a binary whose ceiling is a runaway-growth guard, not a per-feature budget.

**Every message — inbound and outbound — is a JSON envelope:**

```json
{
  "msg_id": "550e8400-e29b-41d4-a716-446655440000",
  "type": "query",
  "flags": ["PROCESSING"],
  "timestamp": "2026-09-25T12:00:00.000Z",
  "payload": {}
}
```

| Field       | Type     | Description                                  |
| ----------- | -------- | -------------------------------------------- |
| `msg_id`    | string   | UUID v4 — unique per message                 |
| `type`      | string   | Message type (see table below)               |
| `flags`     | string[] | State/condition indicators (see table below) |
| `timestamp` | string   | ISO-8601                                     |
| `payload`   | object   | Type-specific data                           |

**Message types:**

| Type             | Direction       | Description                                    |
| ---------------- | --------------- | ---------------------------------------------- |
| `auth`           | Client → Server | Initial authentication                         |
| `auth_response`  | Server → Client | Authentication result                          |
| `query`          | Client → Server | A query or request                             |
| `query_response` | Server → Client | Answer to a query (ack, partial, or completed) |
| `heartbeat`      | Bidirectional   | Keep-alive probe                               |
| `heartbeat_ack`  | Bidirectional   | Keep-alive confirmation                        |
| `notification`   | Server → Client | Push notification                              |
| `error`          | Server → Client | Error message                                  |

**Flags:**

| Flag                | Meaning                                     |
| ------------------- | ------------------------------------------- |
| `AUTHENTICATED`     | The client is authenticated                 |
| `UNAUTHORIZED`      | Authentication failed                       |
| `IDLE`              | The agent is idle / waiting                 |
| `BUSY`              | The agent is processing a task              |
| `PROCESSING`        | The query is being processed                |
| `COMPLETED`         | The task / query finished successfully      |
| `PARTIAL`           | The response is partial (streaming)         |
| `ERROR_RECOVERABLE` | An error the connection can recover from    |
| `FATAL_ERROR`       | A critical error; the connection will close |
| `LOW_MEMORY`        | The agent is low on memory                  |
| `RATE_LIMITED`      | The client exceeded the rate limit          |
| `CACHE_HIT`         | The response came from cache                |
| `CACHE_MISS`        | The response was generated in real time     |
| `ENCRYPTED`         | The payload is encrypted                    |

**Connection flow:**

```
1. Client connects to /v1/sessions/{id}/ws (bearer token, or the web interface's cookie, in the upgrade request)
2. Server sends a welcome:  { type: "auth_response", flags: ["IDLE"] }
3. Client sends auth:       { type: "auth", payload: { "token": "..." } }
4. Server responds:         { type: "auth_response", flags: ["AUTHENTICATED","IDLE"] }
   — or on failure:         { type: "auth_response", flags: ["UNAUTHORIZED"] }
5. Client sends a query:    { type: "query", payload: { "query": "..." } }
6. Server acks immediately:  { type: "query_response", flags: ["PROCESSING"] }
   — progress lines stream:  { type: "query_response", flags: ["PARTIAL","PROCESSING"] }
   — on completion:          { type: "query_response", flags: ["COMPLETED"], payload: { "result": "..." } }
   — on error:               { type: "error", flags: ["ERROR_RECOVERABLE"], payload: { "error": "..." } }
7. Server sends heartbeat every 30s; client must respond with heartbeat_ack in 10s
   — no ack → the connection is closed
8. Malformed JSON → error with ERROR_RECOVERABLE
   Unknown type → error with ERROR_RECOVERABLE
   Query before auth → error with UNAUTHORIZED
```

Multiple clients may connect simultaneously — each runs in its own goroutine and is
independent. The conversation's one-run-at-a-time guard still applies: a second client
that tries to start a run while one is in flight gets a `query_response` with `BUSY`.

**Who may connect.** The endpoint is behind the same token as the rest of the API: an
upgrade with no credential is refused with `401` before any WebSocket exists. There are
two layers, and both are required:

1. **The upgrade request** carries the gateway token as `Authorization: Bearer <token>`.
   A browser cannot add that header to a WebSocket handshake, so the web interface's own
   session cookie is accepted instead, and a request authorised by the cookie must also
   come from this server's own origin (a page on another origin is refused with `403`).
2. **The `auth` message** repeats the token inside the protocol. Until it succeeds, a
   `query` is answered with `UNAUTHORIZED`; a wrong token gets `UNAUTHORIZED` and the
   connection stays open so the client can retry.

There is no switch to turn the endpoint off: it exposes nothing the authenticated HTTP API
does not already expose (`query` runs the same read-only planner as `POST /plan`).

**What the server sends today.** `auth_response`, `query_response`, `heartbeat`,
`heartbeat_ack` and `error`. The `notification` type, and the flags `FATAL_ERROR`,
`LOW_MEMORY`, `RATE_LIMITED`, `CACHE_HIT`, `CACHE_MISS` and `ENCRYPTED`, are **reserved**:
they are part of the vocabulary but nothing emits them yet, so a client should accept
them and must not wait for them.

**Transport details a client has to follow:**

- Only **text** frames carrying JSON. A binary frame, or a fragmented message, is answered
  with `error` / `ERROR_RECOVERABLE` and the connection stays open.
- Every client-to-server frame must be **masked** (RFC 6455 §5.1); an unmasked frame closes
  the connection with code 1002. Any WebSocket client library does this for you.
- **Ping** frames are answered with a pong. A client **pong** also counts as the answer to
  a heartbeat.
- A connection that sends nothing for **90 seconds** is dropped; the heartbeat (every 30 s,
  ack within 10 s) is what keeps an idle one alive.
- Closing: code 1000 when the client closes, 1001 when the gateway shuts down or the
  heartbeat is not answered. A client should reconnect after a 1001.
- A `query` is **read-only** and runs on the connection: if the client disconnects, the
  query is cancelled.

**A minimal client** (Python, with `pip install websocket-client`, which masks the frames
and sends the header for you):

```python
import json, uuid, datetime, websocket

TOKEN = "…"  # the gateway token (`motita gateway start -token-only` prints it)

def send(ws, type_, payload):
    ws.send(json.dumps({
        "msg_id": str(uuid.uuid4()), "type": type_, "flags": [],
        "timestamp": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "payload": payload,
    }))

ws = websocket.create_connection(
    "ws://127.0.0.1:7477/v1/sessions/default/ws",
    header=[f"Authorization: Bearer {TOKEN}"],
)
json.loads(ws.recv())                       # welcome: auth_response / IDLE
send(ws, "auth", {"token": TOKEN})
json.loads(ws.recv())                       # auth_response / AUTHENTICATED
send(ws, "query", {"query": "what does this project do?"})
while True:
    msg = json.loads(ws.recv())
    if msg["type"] == "heartbeat":          # answer the keep-alive within 10 s
        send(ws, "heartbeat_ack", {})
    elif "COMPLETED" in msg["flags"]:
        print(msg["payload"]["result"])
        break
    elif msg["type"] == "error" or "BUSY" in msg["flags"]:
        raise SystemExit(msg["payload"])
```

It is a **fixed** port rather than an ephemeral one because the gateway can now be a
service that outlives the process that started it, and a later process has to be able to
find it. An ephemeral port is chosen at bind time: it exists in the memory of one process
and nowhere else.

That is also why `motita gateway start` exists:

```sh
motita gateway start    # the gateway as a service, in the background
motita gateway status   # is one running, and where?
motita gateway stop     # stop the one the service file names
```

And why plain `motita` now **attaches** instead of always starting its own:

| Situation                    | What you get                                                                                                                      |
| ---------------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| a gateway is already running | the interface connects to it and shuts nothing down — a service you started on purpose is not killed because a terminal connected |
| nothing is running           | one is brought up for this interface, in-process, and goes away with it                                                           |
| `-gateway off`               | no gateway: the direct path, as before                                                                                            |

The interface's gateway is in-process on purpose, which is the opposite of what
`gateway start` does: the service exists to outlive its shell, while this one exists _for_
the interface and must die with it however the process dies. A re-executed child would
survive a `SIGKILL` and leak. Two terminals against one service are not two agents on two
ports — they are **two views of one conversation**.

| Command                                                                            | What it does                                                                                                                                                                                                                                                                                                                                                                      |
| ---------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `/task` `/plan` `/auto` `[text]`                                                   | switch between doing work, read-only exploration and letting each message pick; with text after it, the text is sent in that mode                                                                                                                                                                                                                                                 |
| `/goal [--all] <text>` | autonomous task: never asks, takes the recommended option, continues past the step budget without asking (up to its ceiling), is audited against every success criterion and, when split into subtasks, is checked whole at the end. `--all` runs every command the policy would ask about without asking, for that goal only (what the policy denies stays denied). Its end, and any approval it waits for, reach the phone even with the page open |
| `/init` | runs a task that reads the project and writes (or fixes) its `AGENTS.md`, which later sessions load |
| `/models` `/models <id>`                                                           | your provider, your key status and the models it really publishes; with an id, switch to that model for this session                                                                                                                                                                                                                                                              |
| `/reasoning` `/reasoning <level>`                                                  | choose how hard the model thinks: off, low, medium or high                                                                                                                                                                                                                                                                                                                        |
| `/ultracode` `/ultracode on` `off` `<text>`                                        | turn ultracode on or off for this session, or run one task with it: background agents share the work and review the result, which spends many more tokens                                                                                                                                                                                                                         |
| `/agents` or `Ctrl+G`                                                              | open or close the panel of the run's agents: purpose, state, elapsed time, round, tokens, activity. `/agents a2` writes in full what one agent said, and `/agents review` what an ultracode review found                                                                                                                                                                                                                                                                                |
| `/sidebar` or `Ctrl+B`                                                             | show or hide the side panel: what the model is thinking and the commands it runs                                                                                                                                                                                                                                                                                                  |
| `/sessions` `/resume [id]` `/attach <id>` `/back`                                  | the conversations the gateway holds, move to another one, or back to the one you left last (a run in flight keeps going)                                                                                                                                                                                                                                                          |
| `/config`                                                                          | run the setup again; the new configuration applies to the session you are in                                                                                                                                                                                                                                                                                                      |
| `/git` `/git connect [host] [token]` `/git disconnect <host>` `/git repos [query]` | connect GitHub, GitLab, Bitbucket or a git server of your own (`git.example.com`) so motita can clone, push and open pull requests: a browser login with a code when the host offers it, otherwise a token typed in without echo; `/git` alone shows who you are connected as, `/git repos` lists the repositories you can reach. motita says so on start when git has no login yet |
| `/approvals [ask\|all]`                                                            | ask before the commands that need your approval, or run every one without asking for the rest of this session                                                                                                                                                                                                                                                                     |
| `/language [en\|es\|auto]`                                                         | choose the language of the interfaces, or set it at once; it is saved in the configuration                                                                                                                                                                                                                                                                                        |
| `/update`                                                                          | install the newest release (the welcome screen says when there is one; the download must match the release's `SHA256SUMS` and run on this system, or nothing is installed; the binary it replaces stays as `motita.old`); a `-serve` gateway restarts itself on the new binary, an interface tells you to restart it                                                              |
| `/session` `/find` `/new` `/help` `/quit`                                          | context, search, a new session (behind a gateway the old one keeps its history and its run), help, leave                                                                                                                                                                                                                                                                          |

A long turn shows its last six steps under a line that counts the earlier ones;
`gateway.show_actions: true` lists every one instead.

**Plan mode is structurally read-only**, and that word is doing real work:

```mermaid
flowchart LR
    Q["Your question"] --> P["Plan mode"]
    P --> TL["Tools reached through a path<br/>that never invokes a shell"]
    TL --> ANS["An answer grounded<br/>in your actual files"]

    M["Metacharacters,<br/>redirections"] -.->|"not <b>blocked</b> —<br/>syntactically impossible"| TL

    style P fill:#1f6feb22,stroke:#1f6feb
    style M fill:#8b949e22,stroke:#8b949e
```

Redirections and shell metacharacters aren't filtered out in plan mode: there is
nothing to filter _and_ nothing to bypass, because the shell is never in the path.
A line can still chain programs with `;`, `&&` and `||`, and end one in a pipe into
`head`, `tail`, `wc` or `grep`: motita splits the line itself, checks every program
before any of them runs, and runs each one directly.

## It learns from you, not from a retraining pipeline

motita keeps a **library of procedures**: documents describing how a kind of
work is done — the steps, the commands that work, the pitfalls someone already
paid for. The model looks one up when it needs it, and **writes a new one when it
learns something**. They're files, so you can read them, fix them, and version
them. The built-ins ship inside the binary, so a fresh install starts with a
library instead of an empty shelf.

Eight procedures ship with it: running commands, files and directories, git in a
repository, calling an HTTP API, searching the web, installing a toolchain, verifying a
change, and diagrams and reports.

The shelf is not only about tools. Two of the documents that ship are about the
**shape of the answer**: one for showing the work — a diagram of the flow, a
`gitGraph` of the branches, the files a commit touched, a before/after that can be
read at a glance — and one for **verifying** a change rather than announcing it,
because a command that exited `0` is a statement about the program running and not
about the effect existing. Both apply to nearly every task, so the model searches
for them the way it searches for the rest of the shelf.

Four more are for a change that needs **design decisions before code**, adapted from
Google's [Elephant-Goldfish Model](https://github.com/google/elephant-goldfish-model)
(Apache-2.0, see `third_party/elephant-goldfish-model`). The agent that holds your
context (the elephant) brainstorms the idea with you and writes the design document
section by section (`designing-a-change`); then background agents started with
`"role": "review"`, which begin with **no** conversation, read only the document and
the code it cites through one lens each (`design-review-lenses`) and report what a
newcomer would trip over (`reviewing-a-design`). You decide which findings to fix.
After the code lands, `checking-design-drift` reports where it went another way than
the design. It runs on whichever model and provider you use, because the fresh
readers are motita's own background agents; with background agents off
(`agent.max_parallel: 0`) the review stops and says so instead of reviewing in the
same context.

No fine-tuning, no API, no extra bill. Just a shelf of Markdown, and a ledger
beside it that counts how each procedure is used.

### You can see the shelf, and the shelf keeps itself tidy

A library you cannot look at is a library you have to trust. `motita` serves it:
the browser interface has a **Skill library** window — every document with what it
is for and how often it has been used, a filter, the document itself rendered, and
the archive behind it with a way back — and a switch on every row to turn one **off**
without losing it. `GET /v1/skills` is the same thing for
anything else you want to build on top.

Left alone, a shelf rots: procedures that stopped being true stay listed as if they
still were. So a **curator** runs on its own — a week apart, and only when nobody
has been talking for two hours, because a maintenance pass that fights your
conversation for the process is a maintenance pass you will turn off. It touches
**only the documents the agent wrote**: one you wrote by hand is yours, and the
curator never ages it. And it uses **no model** for the work that matters:

```mermaid
flowchart LR
    A["a document nobody<br/>has used in 14 days"] -->|"marks it"| S["<b>stale</b><br/>still listed, still searchable,<br/>now visibly suspect"]
    S -->|"30 days later"| R["<b>archived</b><br/>out of the way, never deleted<br/>— one command brings it back"]
    P(["<b>pinned</b><br/>you said so"]) -.->|"exempt from<br/>every one of these"| S
    O(["<b>off</b><br/>you turned it off"]) -.->|"exempt too, and out of<br/>the agent's index"| S

    style A fill:#ffffff08,stroke:#ffffff22
    style S fill:#d2992222,stroke:#d29922
    style R fill:#ffffff08,stroke:#ffffff22
    style P fill:#3fb95022,stroke:#3fb950
    style O fill:#ffffff08,stroke:#ffffff22
```

**No automatic transition ever deletes**, and **pinning is the veto**: a document you
pinned is skipped by every automatic transition, forever. That is the whole point of
the feature — it is your library, and the machine's job is to keep it in order without
ever being able to quietly throw away the part you care about.

You are the one who can, in the one place that asks first: **Turn off** takes a
document out of the agent's index and its search while leaving it in the list, badged
`off` and one click from coming back, and **Delete** is the only operation that keeps
nothing at all — the document and its usage history both go. A procedure that ships
inside the binary is refused, because reporting success for a deletion that did not
happen is worse than the refusal.

From the terminal it is one command away:

```bash
motita curator status   # the thresholds, the last pass, how many of each
motita curator run      # a pass right now; --dry-run shows the plan first
motita curator pin build-firmware
```

None of those need an API key. Tidying a shelf is filesystem work, and requiring a
model to sort files would be requiring a model to do something that does not use
one.

## Guardrails that can't be switched off

There are two layers, and only one of them is yours.

```mermaid
flowchart TD
    L(["The model proposes a line"]) --> FL

    subgraph FL ["THE FLOOR — nobody owns this. Refused, always."]
        direction LR
        F1["mkfs · the partition editors · shred<br/>dd whenever it names an output<br/>the commands that change the power state"]
        F2["rm / mv / cp / ln aimed at /, at ~, at a system path, or at<br/><b>the tree that CONTAINS your workspace</b> — and their<br/>payloads after sudo, xargs or find -exec"]
    end

    FL -->|"no key, no variable,<br/>no flag can reach this"| K{"Can the policy<br/>place this line?"}

    K -->|"it changes nothing, or it changes<br/>the workspace you pointed at"| AL["<b>allow</b><br/>it runs silently — this is<br/><code>make</code>, <code>go build</code>, <code>npm test</code>,<br/>your own <code>./scripts/*</code>"]
    K -->|"it reaches the network or the system, writes<br/>outside the workspace, or nobody can classify it"| AS["<b>ask</b><br/><b>YOU are asked</b><br/>before anything runs"]
    K -->|"strict mode, and the line<br/>cannot be placed"| DN["<b>deny</b><br/>refused instead of<br/>asked about"]

    AL --> RUN(["It runs — or it does not.<br/>Either way it is on the record."])
    AS --> RUN
    DN --> RUN

    style FL fill:#f8514911,stroke:#f85149
    style AL fill:#3fb95022,stroke:#3fb950
    style AS fill:#d2992222,stroke:#d29922
    style DN fill:#f8514922,stroke:#f85149
```

The subtle middle row is the whole design. `make`, `go build`, `npm test`,
`python3 build.py` and your own `./scripts/*` are recognised as the project's own
work and run **without a question** — because a policy that asks about those gets
switched off in a week, and then it protects nothing. What gets asked about is
what nobody can predict: an infrastructure tool, a binary nobody knows, an
interpreter handed code that does more than compute and read, or a script from
outside the workspace. `python3 -c 'import json, sys; print(json.load(sys.stdin))'`
runs; `python3 -m pytest` is judged as pytest and `python3 -m pip install` as pip;
`node --version` and the like only print what the tool is, so they run too.

A shell handed a line is judged by the line: `bash -lc 'go test ./...'` runs like
`go test ./...`, `sh -c 'git push'` is asked like `git push`, and
`sh -c 'rm -rf /'` is refused like `rm -rf /`. It stays a question when the policy
cannot see through it: arguments after the line (`sh -c '...' _ x` hands them in
as `$1`), an option it does not know, or PowerShell/cmd.exe reading the lines.
Handed a file it runs too: `sh scripts/deploy.sh` runs as silently as
`./scripts/deploy.sh`, because the policy can see the script is yours. The GitHub
CLI's reads (`gh pr view`, `gh pr checks`, `gh run view`, `gh issue list`...) run
without a question; what acts on your account (`gh pr create`, `gh api`, `--web`)
is still asked. An in-place `sed -i 's/a/b/' file` on a file
of the workspace is a write inside the workspace and runs too; one whose script
writes or runs something else (`w`, `e`) is still a question.

There is no YAML key, no environment variable and no flag that relaxes the floor.
**That's the point.** A guardrail an operator can switch off is a guardrail that
_will_ be switched off — during the incident it was meant for, by whoever wants
the task to finish.

And it isn't a claim on a slide: a test in the repository asserts the sentences
above against the classifier's real verdicts, so this page cannot drift away from
the behaviour.

## Why you can believe the numbers

This is tested the way you'd test something you were about to bet on.

|                           |                                                                                                                                                                                                           |
| ------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **Statement coverage**    | **100% in every package that ships** — 61 of 61 (`./internal/... ./cmd/...`), checked package by package so a gap can't hide behind an average. `tools/` holds the CI harnesses and is counted separately |
| **Test functions**        | 6,093 across 732 files                                                                                                                                                                                    |
| **Code vs tests**         | 112,944 lines of Go · 167,538 lines of test                                                                                                                                                               |
| **External dependencies** | 0                                                                                                                                                                                                         |
| **Platforms CI builds**   | 10 — every one gets `-version` run in its own container on Linux, and a PE/Mach-O header + size check on Windows and macOS                                                                                |

That coverage number isn't a badge. It's the mechanism that found the bugs
documented in the reference: the `RLIMIT_CPU` that never fired, the process group
that kept a 1-second deadline waiting for five, the sandbox directory that got
deleted before the validator could look inside it. Every one of them is a test
now.

```mermaid
flowchart LR
    F["gofmt"] --> V["go vet"] --> R["go test -race"]
    R --> CV["Per-package coverage gate<br/><i>a gap cannot hide<br/>behind an average</i>"]
    CV --> X["Cross-build all<br/>10 targets"]
    X --> E["Read the ELF header<br/><i>proves the i386 binary<br/>really is 32-bit</i>"]
    E --> E2["End-to-end tests inside<br/>a 32-bit container"]
    E2 --> P["Publish"]

    style CV fill:#1f6feb22,stroke:#1f6feb
    style E fill:#1f6feb22,stroke:#1f6feb
    style P fill:#3fb95022,stroke:#3fb950
```

## Three workloads it's built for

|                   |                                                                                                        |
| ----------------- | ------------------------------------------------------------------------------------------------------ |
| **Development**   | task in a file → LLM → networkless sandbox → **`go test` + `go vet` + `gofmt` as the anchor** → commit |
| **Data analysis** | task from an API → isolated analysis → **report invariants as the anchor** → publish the result        |
| **Automation**    | file queue → bounded script (256 MB, 30 s CPU, no network) → **effect check as the anchor** → notify   |

Everything is configured in YAML, validated without running anything
(`-validate-config`), and every setting has a `MOTITA_*` environment override
for containers and secrets.

---

## Going deeper

**[motita.kodingvibes.com](https://motita.kodingvibes.com/)** (mirrored at
[madkoding.github.io/motita](https://madkoding.github.io/motita/)) — the same
pitch as a landing page, with the architecture as an interactive diagram you can
explore: switch themes, trace a relationship, export it as SVG or PNG.

The prose version, and the engineering in full:

**[docs/REFERENCE.md](REFERENCE.md)** — the architecture in detail, the
sandboxing layers and why the limits are applied by the shell rather than the
agent, the guardrail floor command by command, every configuration key, the
prompt variables, the JSON logging format, the i386 troubleshooting table, and
how to extend the agent with your own task source, provider or final action.

**[docs/TUI-DESIGN-REVIEW.md](TUI-DESIGN-REVIEW.md)** — how the interface
was designed against the standard library alone.

## Licence

motita is free software under the **GNU General Public License, version 3 or
later** (GPL-3.0-or-later). Take it, ship it, run it on hardware everyone else
wrote off — and if you ship a modified version, the licence stays with it.

The full text is in [LICENSE](../LICENSE). To save you reconstructing the notice,
this is the one to carry in a modified version:

```text
motita — an autonomous agent whose anchor decides, not the model
Copyright (C) 2026 madkoding

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
GNU General Public License for more details.

You should have received a copy of the GNU General Public License
along with this program.  If not, see <https://www.gnu.org/licenses/>.
```

```sh
curl -fsSL https://motita.kodingvibes.com/install.sh | sh
```

```powershell
irm https://motita.kodingvibes.com/install.ps1 | iex
```

## Automatic releases

Every push to `main` runs semantic-release (`.github/workflows/release.yml`). Commits follow Conventional Commits: `feat` bumps minor, `fix` bumps patch, `BREAKING CHANGE` or `!` bumps major. It tags and publishes a GitHub release with notes. Preview locally with `make release-dry-run`; test the bump rules with `make test-release`.
