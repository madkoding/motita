// The composer: what is typed, the slash commands shown as tags above it, the autocomplete popup,
// and what Enter and the send button do with it.
import { useState } from "preact/hooks";
import { choose } from "./choose";
import { isImeKey } from "./a11y";
import { shellCommandOf, ultracodeSwitch } from "./appParse";
import type { RunState } from "./useRunState";
import type { Drawers } from "./useDrawers";
import type { Stream } from "./useStream";
import type { ActiveTag, SlashCommand } from "./appTypes";
import { SLASH_POPUP_MAX, TASK_INPUT_ID } from "./appConst";
import type { Api } from "./gitApi";
import { withAttachments } from "./attachments";
import { useAttachments } from "./useAttachments";

// tagSeq numbers the tags as they are added, so removing one never renames the others.
let tagSeq = 0;

// tagOf makes a command a tag of the composer.
function tagOf(c: { name: string; group: string }): ActiveTag {
  tagSeq += 1;
  return { name: c.name, group: c.group, key: tagSeq };
}

// composedText is what is sent: the tags first, then what was typed after them.
function composedText(input: string, tags: ActiveTag[]): string {
  const argText = input.trim();
  if (tags.length === 0) {
    return argText;
  }
  const tagText = tags.map((tag) => tag.name).join(" ");
  return choose(argText, tagText + " " + argText, tagText);
}

// putBack is the field with a message that could not be sent back in it: ahead of what was typed
// since, never in its place.
export function putBack(message: string, typedSince: string): string {
  return [message, typedSince].filter((part) => part.trim()).join("\n");
}

// namedBy says whether a command is the one a word names, by its name or by an alias.
function namedBy(c: SlashCommand, word: string): boolean {
  return (
    c.name.toLowerCase() === word ||
    (c.aliases || []).some((a) => a.toLowerCase() === word)
  );
}

// startsWith says whether a command's name or one of its aliases begins with what was typed.
function startsWith(c: SlashCommand, query: string): boolean {
  return (
    c.name.toLowerCase().startsWith(query) ||
    (c.aliases || []).some((a) => a.toLowerCase().startsWith(query))
  );
}

// blockedBy says whether the tags already on the composer keep a command off it: plan and task
// are mutually exclusive, so one blocks the other.
function blockedBy(tags: ActiveTag[], cmdName: string): boolean {
  if (cmdName === "/plan") {
    return tags.some((tag) => tag.name === "/task");
  }
  if (cmdName === "/task") {
    return tags.some((tag) => tag.name === "/plan");
  }
  return false;
}

// isAccept says whether a key takes the highlighted command of the popup.
function isAccept(e: KeyboardEvent): boolean {
  const plain = !e.shiftKey && !e.ctrlKey && !e.metaKey;
  return e.key === "Tab" || (e.key === "Enter" && plain && !e.altKey);
}

// keepsLine says whether an Enter leaves the line alone instead of sending it: Shift, Ctrl, Meta
// or Alt insert a newline.
function keepsLine(e: KeyboardEvent): boolean {
  return e.shiftKey || e.ctrlKey || e.metaKey || e.altKey;
}

// takesSuggestion says whether an unmodified ArrowRight takes the hint of an empty field.
function takesSuggestion(e: KeyboardEvent, canTake: unknown): boolean {
  const plain = !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey;
  return e.key === "ArrowRight" && plain && !!canTake;
}

interface Deps {
  api: Api;
  rs: RunState;
  drawers: Drawers;
  stream: Stream;
  runShellLine: (command: string) => Promise<void>;
  // startSession opens a conversation when a message is sent with none on screen, and says
  // which; nothing when it could not.
  startSession: () => Promise<string | undefined>;
  // ultracode is whether the session works with it, and switchUltracode turns it on or off there.
  ultracode: boolean;
  switchUltracode: (sessionId: string, on: boolean) => Promise<void>;
  // nextSuggestion is what the empty field hints at after a turn; "" when there is none.
  nextSuggestion: string;
}

export function useComposer({
  api,
  rs,
  drawers,
  stream,
  runShellLine,
  startSession,
  ultracode,
  switchUltracode,
  nextSuggestion,
}: Deps) {
  const { runningRef, sessionRef } = rs;
  const [input, setInput] = useState("");
  // Slash commands loaded from the backend, and the autocomplete popup state.
  const [slashCommands, setSlashCommands] = useState<SlashCommand[]>([]);
  const [slashPopup, setSlashPopup] = useState<{
    items: SlashCommand[];
    index: number;
  } | null>(null);
  // Active slash command tags: when set, the composer shows them as pills
  // above the textarea. Multiple tags can be active at once.
  const [activeTags, setActiveTags] = useState<ActiveTag[]>([]);

  const files = useAttachments(api, sessionRef, startSession, rs.sessionId);

  const isCommandBlocked = (cmdName: string) => blockedBy(activeTags, cmdName);

  // Choosing a slash command from the popup (by click, or Enter/Space on the row) adds it as a tag.
  const pickSlash = (c: { name: string; group: string }) => {
    if (isCommandBlocked(c.name)) {
      return;
    }
    setActiveTags((prev) => [...prev, tagOf(c)]);
    setInput("");
    setSlashPopup(null);
    document.getElementById(TASK_INPUT_ID)?.focus();
  };

  // removeTag takes one tag off the composer.
  const removeTag = (key: number) =>
    setActiveTags((prev) => prev.filter((tag) => tag.key !== key));

  // onInput keeps the text and drives the autocomplete: when the input starts with / and has no
  // space, the commands are filtered. When it gets a space, a first word that is a valid command
  // is turned into a tag.
  const onInput = (val: string) => {
    setInput(val);
    if (!val.startsWith("/")) {
      setSlashPopup(null);
      return;
    }
    if (!val.includes(" ")) {
      const query = val.toLowerCase();
      const matches = slashCommands.filter(
        (c) => !isCommandBlocked(c.name) && startsWith(c, query),
      );
      setSlashPopup(
        choose(
          matches.length > 0,
          { items: matches.slice(0, SLASH_POPUP_MAX), index: 0 },
          null,
        ),
      );
      return;
    }
    // Check if the first word is a valid command.
    const firstWord = val.split(" ")[0].toLowerCase();
    const match = slashCommands.find((c) => namedBy(c, firstWord));
    if (match && !isCommandBlocked(match.name)) {
      setActiveTags((prev) => [...prev, tagOf(match)]);
      setInput(val.substring(firstWord.length + 1).replace(/^\s+/, ""));
    }
    setSlashPopup(null);
  };

  // giveBack puts a message that did not reach the gateway back in the field.
  const giveBack = (message: string) =>
    setInput((since) => putBack(message, since));

  // take empties the composer once what it held is on its way, and answers how to give it back
  // (the text with its commands, and the files) when it does not get there: nothing typed is lost.
  const take = () => {
    const message = composedText(input, activeTags);
    const returnFiles = files.takeAttachments();
    setInput("");
    setActiveTags([]);
    return () => {
      giveBack(message);
      returnFiles();
    };
  };

  // deliver empties the composer, sends what it held, and gives it back when the gateway did not
  // take it.
  const deliver = async (sending: () => Promise<boolean>) => {
    const undo = take();
    if (!(await sending())) {
      undo();
    }
  };

  // sendInNewSession opens a conversation for a message typed with none on screen, then sends
  // it there: the first message IS the start of the conversation, with nothing to click first.
  // It answers false when no conversation could be opened.
  const sendInNewSession = async (text: string) => {
    if (!(await startSession())) {
      return false;
    }
    return stream.submit(text);
  };

  // setUltracode turns ultracode on or off in the session on screen, or in one it opens for it.
  const setUltracode = async (on: boolean) => {
    const sid = sessionRef.current || (await startSession());
    if (sid) {
      await switchUltracode(sid, on);
    }
  };

  // send does what the composer holds: /agents opens the agents drawer, /ultracode on or off is
  // this page's to do (with a task after it, it is a message like any other), a shell line runs in the
  // shell, a message to a run in flight goes to the run (the model's reply in progress is cut and
  // asked again with the message; a command already running finishes first), and anything else
  // starts a run. Stopping is Escape, or the turn's menu: typing never throws the work away.
  const send = () => {
    const typed = composedText(input, activeTags);
    if (/^\/agents(\s|$)/.test(typed)) {
      drawers.showAgents();
      take();
      return;
    }
    const ultra = ultracodeSwitch(typed, ultracode);
    if (ultra !== null) {
      take();
      void setUltracode(ultra);
      return;
    }
    if (!typed && files.attachments.length === 0) {
      return;
    }
    const shellLine = shellCommandOf(typed);
    if (shellLine && files.attachments.length === 0) {
      take();
      void runShellLine(shellLine);
      return;
    }
    const text = withAttachments(typed, files.attachments);
    if (runningRef.current) {
      void deliver(() => stream.sendWhileRunning(text));
    } else if (sessionRef.current) {
      void deliver(() => stream.submit(text));
    } else {
      void deliver(() => sendInNewSession(text));
    }
  };

  // handleSubmit is called when the form is submitted.
  const handleSubmit = (e: Event) => {
    e.preventDefault();
    send();
  };

  // acceptSlash takes the highlighted command of the popup.
  const acceptSlash = (items: SlashCommand[], index: number) => {
    const selected = items[index];
    if (selected?.name === "/agents") {
      // A view of this page, not a request to the agent: it opens the agents drawer, as the
      // TUI's /agents opens its panel.
      drawers.showAgents();
    } else if (selected && !isCommandBlocked(selected.name)) {
      setActiveTags((prev) => [...prev, tagOf(selected)]);
    } else {
      return;
    }
    setInput("");
    setSlashPopup(null);
  };

  // slashKey handles the keys the popup answers, and says whether it did.
  const slashKey = (e: KeyboardEvent): boolean => {
    if (!slashPopup) {
      return false;
    }
    const n = slashPopup.items.length;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setSlashPopup({ ...slashPopup, index: (slashPopup.index + 1) % n });
      return true;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      setSlashPopup({ ...slashPopup, index: (slashPopup.index - 1 + n) % n });
      return true;
    }
    if (isAccept(e)) {
      e.preventDefault();
      acceptSlash(slashPopup.items, slashPopup.index);
      return true;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      setSlashPopup(null);
      return true;
    }
    return false;
  };

  // acceptSuggestion: ArrowRight on an empty field takes the hint as the text, ready to send or edit.
  const acceptSuggestion = (e: KeyboardEvent) => {
    const canTake = input === "" && activeTags.length === 0 && nextSuggestion;
    if (!takesSuggestion(e, canTake)) {
      return false;
    }
    e.preventDefault();
    setInput(nextSuggestion);
    return true;
  };

  // handleKeydown: Enter sends on desktop (no modifier), Shift+Enter inserts newline.
  // On touch devices Enter always inserts a newline — a physical keyboard is
  // the signal that single-line Enter-to-send is expected.
  // When the slash command popup is open, ArrowUp/Down navigate and Tab/Enter
  // accept the selection.
  const handleKeydown = (e: KeyboardEvent) => {
    if (isImeKey(e)) {
      return;
    }
    if (slashKey(e)) {
      return;
    }
    if (e.key === "Escape" && runningRef.current) {
      e.preventDefault();
      stream.stopRun();
      return;
    }
    if (acceptSuggestion(e)) {
      return;
    }
    if (e.key !== "Enter") {
      return;
    }
    // Coarse pointer = touch device; skip Enter-to-send there.
    if (window.matchMedia("(pointer: coarse)").matches || keepsLine(e)) {
      return;
    }
    e.preventDefault();
    send();
  };

  // shellMode: what is typed is a shell command (`!ls` or `/shell ls`), so the send button says so.
  const shellMode = activeTags.length === 0 && /^\s*(!|\/shell\s)/.test(input);

  return {
    input,
    setInput,
    giveBack,
    slashCommands,
    setSlashCommands,
    slashPopup,
    setSlashPopup,
    activeTags,
    pickSlash,
    removeTag,
    onInput,
    handleSubmit,
    handleKeydown,
    // sendQueued sends what the composer holds: for a message nobody pressed send on.
    sendQueued: send,
    shellMode,
    nextSuggestion,
    ...files,
  };
}

export type Composer = ReturnType<typeof useComposer>;
