// The commands a person types (`!ls`, `/shell ls`) and the approval panel: the question the agent
// or a typed command is waiting on, and the "allow every command" switch of a session.
import { useCallback, useEffect, useRef } from "preact/hooks";
import { t } from "./i18n";
import { choose } from "./choose";
import { isWriting } from "./a11y";
import { withSession, type SessionList } from "./useSessionList";
import type { RunState } from "./useRunState";
import type { Drawers } from "./useDrawers";
import type { Api } from "./prApi";
import type { SetStatus, SetToast } from "./appTypes";
import {
  APPROVAL_ALL,
  APPROVAL_ARM_MS,
  APPROVAL_NO,
  APPROVAL_OPTIONS,
  HTTP_CONFLICT,
  JSON_HEADERS,
  NEEDS_APPROVAL,
  NOT_KEPT,
  NO_RESULT,
  SESSIONS_PATH,
  SHELL_LOG_MAX,
  TASK_INPUT_ID,
} from "./appConst";

// The header a gateway answers a typed command's "always allow" with. A gateway from before the choice
// existed sends none: it took the yes and kept nothing.
const KEPT_HEADER = "Motita-Always-Allow";

// keptNowhere says an "always allow" went to a gateway that does not keep it.
function keptNowhere(res: Response, always: boolean): boolean {
  return always && res.headers.get(KEPT_HEADER) === null;
}

interface Deps {
  api: Api;
  rs: RunState;
  lists: SessionList;
  drawers: Drawers;
  setState: SetStatus;
  setToast: SetToast;
}

// approvalMove is how far an arrow key moves the highlighted option, or null for any other key.
function approvalMove(key: string): number | null {
  if (key === "ArrowRight" || key === "ArrowDown") {
    return 1;
  }
  if (key === "ArrowLeft" || key === "ArrowUp") {
    return APPROVAL_OPTIONS - 1;
  }
  return null;
}

// startsTyping says a key pressed on the panel itself (not on one of its buttons, where Space is a
// press) is the first letter of something being written.
function startsTyping(e: KeyboardEvent): boolean {
  return (
    e.key.length === 1 &&
    !e.ctrlKey &&
    !e.metaKey &&
    !e.altKey &&
    e.target === e.currentTarget
  );
}

export function useShellApproval({
  api,
  rs,
  lists,
  drawers,
  setState,
  setToast,
}: Deps) {
  const {
    sessionRef,
    runningRef,
    nextId,
    setShellLog,
    setApproval,
    approval,
    approvalSel,
    setApprovalSel,
    approvalRef,
  } = rs;
  const { setSessions } = lists;

  // runShellLine runs a command the person typed (`!ls`, `/shell ls`) in the session's workspace,
  // under the same policy as the agent's commands. Its output goes to the terminal drawer, where
  // the agent's commands are. When the policy would ask, the question is the approval panel's,
  // and the answer comes back through answerApproval with a "shell:" id. The question is kept with
  // the session it was asked in: a yes after a switch must not run the command somewhere else.
  const shellPendingRef = useRef<{ sid: string; command: string } | null>(null);
  // allowedAll shows that every command of the session now runs without asking, with the pill that
  // takes it back.
  const allowedAll = (sid: string) =>
    setSessions((prev) => withSession(prev, sid, { auto_approve: true }));

  // `always` allows every later command of the session, as the panel's second answer does for the
  // agent's own commands.
  const runShellLine = useCallback(
    async (command: string, approved = false, always = false) => {
      const sid = sessionRef.current;
      const entryId = nextId();
      setShellLog((prev) =>
        [...prev, { id: entryId, cmd: command, exit: null, out: "" }].slice(
          -SHELL_LOG_MAX,
        ),
      );
      drawers.showTerm();
      const settle = (exit: number, out: string) =>
        setShellLog((prev) =>
          prev.map((e) => {
            if (e.id === entryId) {
              return { ...e, exit, out };
            }
            return e;
          }),
        );
      try {
        const res = await api(
          SESSIONS_PATH + encodeURIComponent(sid) + "/shell",
          {
            method: "POST",
            headers: JSON_HEADERS,
            body: JSON.stringify(
              choose(
                always,
                { command, approved, scope: "session" },
                { command, approved },
              ),
            ),
          },
        );
        const body = await res.json().catch(() => ({}));
        if (sessionRef.current !== sid) {
          // The person left the session while the gateway answered: its terminal and its
          // question are gone with it.
          return;
        }
        if (!res.ok) {
          settle(NO_RESULT, body.error ?? "");
          setToast({
            message: t("The command could not be run"),
            type: "error",
            detail: body.error,
          });
          return;
        }
        if (keptNowhere(res, always)) {
          setToast({ message: t(NOT_KEPT), type: "warning" });
        } else if (always) {
          allowedAll(sid);
        } else {
          // A plain yes covers this command alone.
        }
        if (body.needs_approval) {
          // Nothing ran: the line leaves the terminal and waits for the person's yes.
          setShellLog((prev) => prev.filter((e) => e.id !== entryId));
          shellPendingRef.current = { sid, command };
          setApproval({
            id: "shell:" + entryId,
            question: body.reason || t(NEEDS_APPROVAL),
            command,
          });
          return;
        }
        const out = [body.output, body.error].filter(Boolean).join("\n");
        settle(
          choose(body.error && !body.output, NO_RESULT, body.exit ?? 0),
          out,
        );
      } catch {
        settle(NO_RESULT, "");
        setToast({ message: t("The command could not be run"), type: "error" });
      }
    },
    [],
  );

  // answerShell answers a typed command's question: it has no run to answer, so it is asked again
  // with the yes in hand.
  const answerShell = (approve: boolean, always: boolean) => {
    const pending = shellPendingRef.current;
    shellPendingRef.current = null;
    if (!approve || pending?.sid !== sessionRef.current) {
      return;
    }
    void runShellLine(pending.command, true, always);
  };

  const answerFailed = () => {
    setState("could not answer the approval", true);
    setToast({
      message: t("The approval could not be answered"),
      type: "error",
    });
  };

  // askedRef is the question on screen, for answerApproval, which is made only once.
  const askedRef = useRef(approval);
  askedRef.current = approval;

  // answerApproval sends the approval response.
  //
  // `always` is "always allow in this session": the gateway answers every later command of this
  // session with a yes, until the pill in the header takes it back.
  // An answer that did not reach the gateway leaves the question unanswered, so it comes back.
  const answerApproval = useCallback(
    async (id: string, approve: boolean, always = false) => {
      const asked = askedRef.current;
      setApproval(null);
      if (id.startsWith("shell:")) {
        answerShell(approve, always);
        return;
      }
      // The session is pinned now: the answer is for the question asked in it.
      const sid = sessionRef.current;
      try {
        const res = await api(SESSIONS_PATH + sid + "/runs/approval", {
          method: "POST",
          headers: JSON_HEADERS,
          body: JSON.stringify(
            choose(always, { id, approve, scope: "session" }, { id, approve }),
          ),
        });
        // Refused because that question is over (answered elsewhere, or its run is gone): the panel
        // stays closed, and the user hears that this answer did not land.
        if (res.status === HTTP_CONFLICT) {
          answerFailed();
          return;
        }
        if (!res.ok) {
          throw new Error(String(res.status));
        }
        if (approve && always) {
          allowedAll(sid);
        }
      } catch {
        answerFailed();
        if (sessionRef.current === sid && runningRef.current) {
          setApproval((now) => now ?? asked);
        }
      }
    },
    [runShellLine],
  );

  // shownAtRef is when the question on screen came up: see APPROVAL_ARM_MS.
  const shownAtRef = useRef(0);
  const approvalId = approval?.id;
  useEffect(() => {
    if (!approvalId) {
      return;
    }
    shownAtRef.current = Date.now();
    setApprovalSel(APPROVAL_NO);
    // The panel takes the keyboard only from someone who is not using it: half a sentence typed in
    // the composer would go on as keys of the panel, and its Enter would be an answer. The question
    // is said aloud either way (role="alert"), and Shift+Tab from the composer reaches it.
    if (!isWriting(document.activeElement)) {
      approvalRef.current?.focus();
    }
  }, [approvalId]);

  // onApprovalKey: arrows move between the options, Enter takes the highlighted one, and a letter
  // is the start of a message: it goes to the composer, which is where it was meant for.
  const onApprovalKey = (e: KeyboardEvent) => {
    if (!approval) {
      return;
    }
    const move = approvalMove(e.key);
    if (move !== null) {
      e.preventDefault();
      setApprovalSel((i) => (i + move) % APPROVAL_OPTIONS);
    } else if (e.key === "Enter") {
      e.preventDefault();
      // A held key, or one typed before the question could be read, is not an answer.
      if (e.repeat || Date.now() - shownAtRef.current < APPROVAL_ARM_MS) {
        return;
      }
      answerApproval(
        approval.id,
        approvalSel !== APPROVAL_NO,
        approvalSel === APPROVAL_ALL,
      );
    } else if (startsTyping(e)) {
      document.getElementById(TASK_INPUT_ID)?.focus();
    } else {
      // Any other key is not the approval's: the browser handles it.
    }
  };

  // stopAutoApprove takes back "allow all commands": the next command is asked again.
  const stopAutoApprove = useCallback(async () => {
    const sid = sessionRef.current;
    try {
      const res = await api(SESSIONS_PATH + sid + "/auto-approve", {
        method: "POST",
        headers: JSON_HEADERS,
        body: JSON.stringify({ enabled: false }),
      });
      if (!res.ok) {
        throw new Error("HTTP " + res.status);
      }
      setSessions((prev) => withSession(prev, sid, { auto_approve: false }));
    } catch {
      setState("could not stop allowing all commands", true);
    }
  }, []);

  return { runShellLine, answerApproval, onApprovalKey, stopAutoApprove };
}
