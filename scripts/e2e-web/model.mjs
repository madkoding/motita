// The model of the web end-to-end test: an OpenAI-compatible server whose answer is written in the
// task itself, so that each check says what it needs.
//
//   SLOW          the answer starts after a while
//   LONG          the answer comes in many pieces, for about three seconds
//   RUN:<command> it asks to run that command first, and answers once it has the result
//
// Any other task gets a one-line answer.
import http from "node:http";

const SLOW_MS = 1500;
const LONG_PIECES = 60;
const PIECE_MS = 50;

const pause = (ms) => new Promise((done) => setTimeout(done, ms));

async function readBody(req) {
  let body = "";
  for await (const chunk of req) {
    body += chunk;
  }
  return JSON.parse(body || "{}");
}

function json(res, value) {
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(value));
}

// lastTask is the text of the last message a person wrote.
function lastTask(messages) {
  const last = messages.findLast((m) => m.role === "user");
  return JSON.stringify(last?.content ?? "");
}

// answer is the pieces of the reply to a task.
function answer(task) {
  if (task.includes("LONG")) {
    return Array.from({ length: LONG_PIECES }, (_, i) => `piece-${i} `);
  }
  return ["A short ", "answer."];
}

async function stream(res, task, messages, tools) {
  res.setHeader("Content-Type", "text/event-stream");
  const send = (delta, finish = null) =>
    res.write(
      `data: ${JSON.stringify({ choices: [{ index: 0, delta, finish_reason: finish }] })}\n\n`,
    );
  if (task.includes("SLOW")) {
    await pause(SLOW_MS);
  }
  const command = /RUN:([^"\\]+)/.exec(task)?.[1];
  const tool = tools.find((t) => /command|shell|exec|run/.test(t));
  if (command && tool && messages.at(-1).role !== "tool") {
    const args = JSON.stringify({ command, reasoning: "the task asks for it" });
    send({
      role: "assistant",
      tool_calls: [
        {
          index: 0,
          id: `call-${Date.now()}`,
          type: "function",
          function: { name: tool, arguments: args },
        },
      ],
    });
    send({}, "tool_calls");
  } else {
    for (const content of answer(task)) {
      if (res.destroyed) {
        return;
      }
      send({ content });
      await pause(PIECE_MS);
    }
    send({}, "stop");
  }
  res.end("data: [DONE]\n\n");
}

// startModel listens on a free port of the loopback and returns its server.
export async function startModel() {
  const server = http.createServer(async (req, res) => {
    if (req.url.includes("models")) {
      json(res, { data: [{ id: "simulated" }] });
      return;
    }
    const body = await readBody(req);
    const messages = body.messages ?? [];
    if (!body.stream) {
      // The title of a conversation is asked for apart.
      const message = { role: "assistant", content: "A test conversation" };
      json(res, { choices: [{ message, finish_reason: "stop" }] });
      return;
    }
    const tools = (body.tools ?? []).map((t) => t.function?.name ?? "");
    await stream(res, lastTask(messages), messages, tools);
  });
  await new Promise((ready) => server.listen(0, "127.0.0.1", ready));
  return server;
}
