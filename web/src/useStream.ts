// A run: sending a task, reading the stream of what the agent does, following it again when the
// connection drops, and the messages sent to a run that is already in flight.
import { useCallback, useEffect, useRef } from "preact/hooks";
import { t } from "./i18n";
import { parseFrame } from "./appParse";
import {
  handleStreamEvent,
  typedCommandOnly,
  withoutDraft,
  type StreamPayload,
} from "./streamEvents";
import { cutLink, endDraft, isLive, openLink, type RunLink } from "./runLink";
import { placeholder, restartFollow, type RunState } from "./useRunState";
import { choose } from "./choose";
import { withSession, type SessionList } from "./useSessionList";
import type { Conversation } from "./useConversation";
import type { Api } from "./prApi";
import type { SetStatus, SetToast } from "./appTypes";
import {
  HANDOFF_RELOAD_MS,
  HTTP_CONFLICT,
  HTTP_GONE,
  HTTP_NOT_FOUND,
  JSON_HEADERS,
  NO_RESULT,
  RECONNECT_MS,
  SESSIONS_PATH,
  SSE_FRAME_END,
  TURN_REFUSED,
} from "./appConst";

interface Deps {
  api: Api;
  rs: RunState;
  lists: SessionList;
  conv: Conversation;
  setState: SetStatus;
  setToast: SetToast;
}

// refusalOf reads why the gateway refused a turn, and whether it was because the session was
// already integrated.
async function refusalOf(
  res: Response,
): Promise<{ msg: string; merged: boolean }> {
  let msg = TURN_REFUSED;
  let merged = false;
  try {
    const err = await res.json();
    if (err.error) {
      msg = err.error;
    }
    merged = err.error?.includes("already been integrated");
  } catch {
    /* keep generic */
  }
  return { msg, merged };
}

// turnRefused tells the user why the gateway would not take the turn, and finishes the run.
// The session on screen is read once the answer is in, as it always was.
async function turnRefused(
  res: Response,
  sessionsRef: { current: SessionList["sessions"] },
  sessionRef: { current: string },
  setToast: SetToast,
  setState: SetStatus,
  finish: () => void,
) {
  const { msg, merged } = await refusalOf(res);
  // Read from the list as it is now: submit is made only once, so a list captured when it was
  // made would be the empty one of the first render, and the session would never be found.
  const s = sessionsRef.current.find((x) => x.id === sessionRef.current);
  if (merged && s?.continuable) {
    setToast({
      message: t("This session is already integrated"),
      type: "warning",
      detail: t(
        "Click Continue in the session menu to keep working from the latest project branch.",
      ),
    });
  } else {
    setToast({ message: msg, type: "error" });
  }
  setState(msg, true);
  finish();
}

// closeOpenCommands closes as "no result" the commands that never reported a result.
function closeOpenCommands<E extends { exit?: number | null }>(prev: E[]): E[] {
  if (!prev.some((e) => e.exit == null)) {
    return prev;
  }
  return prev.map((e) => {
    if (e.exit == null) {
      return { ...e, exit: NO_RESULT };
    }
    return e;
  });
}

// RUN_OVER are the answers to a reconnection that say the run it followed is over.
const RUN_OVER = new Set([HTTP_NOT_FOUND, HTTP_GONE, HTTP_CONFLICT]);

// eventsPath is where a dropped stream is followed again: from the last event seen and, once the
// stream named its run, for that run only. Without the run the gateway would attach the tab to
// whatever run is current, and show another turn's result as the one it was following.
function eventsPath(sid: string, from: number, run: string): string {
  let path = SESSIONS_PATH + sid + "/events?from=" + from;
  if (run) {
    path += "&run=" + encodeURIComponent(run);
  }
  return path;
}

// useReadStream answers readStream, which consumes an SSE response body and draws each event.
function useReadStream(rs: RunState, finish: () => void) {
  const { lastIdRef, linkRef, sessionRef } = rs;
  // live says whether a stream may still draw: see runLink.ts.
  const live = (link: RunLink) => isLive(link, linkRef, sessionRef.current);

  // dispatchEvent handles one parsed SSE event.
  // An event of a stream that is no longer the one on screen is dropped: it belongs to another
  // conversation, and drawing it here is how two sessions ended up mixed in one view.
  const dispatchEvent = useCallback(
    (link: RunLink, name: string, data: string, id: string | null) => {
      if (!live(link)) {
        return;
      }
      if (id) {
        lastIdRef.current = Number.parseInt(id, 10) || lastIdRef.current;
      }
      let payload: StreamPayload;
      try {
        payload = JSON.parse(data);
      } catch {
        rs.setMessages((prev) => [
          ...prev,
          { id: rs.nextId(), role: "agent", text: data },
        ]);
        return;
      }
      handleStreamEvent({ rs, draft: link.draft, finish }, name, payload);
    },
    [finish],
  );

  // readStream consumes an SSE response body and dispatches each frame.
  const readStream = useCallback(
    async (res: Response, link: RunLink) => {
      const reader = res.body!.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      const dispatchFrame = (raw: string) => {
        const frame = parseFrame(raw);
        if (frame.data !== null) {
          dispatchEvent(link, frame.event || "message", frame.data, frame.id);
        }
      };
      for (;;) {
        const { done, value } = await reader.read();
        if (done) {
          break;
        }
        if (!live(link)) {
          void reader.cancel().catch(() => {});
          return;
        }
        buffer += decoder.decode(value, { stream: true });
        let idx: number;
        while ((idx = buffer.indexOf(SSE_FRAME_END)) !== -1) {
          const raw = buffer.slice(0, idx);
          buffer = buffer.slice(idx + SSE_FRAME_END.length);
          dispatchFrame(raw);
        }
      }
      if (buffer.trim()) {
        dispatchFrame(buffer);
      }
    },
    [dispatchEvent],
  );

  return readStream;
}

// useDetach answers detach, and hands it to the conversation through its detachRef.
function useDetach(rs: RunState, lists: SessionList, conv: Conversation) {
  const {
    runSessionRef,
    runningRef,
    reconnectTimer,
    handoffRef,
    liveTurnRef,
    linkRef,
  } = rs;
  const { setSessions } = lists;
  const { detachRef } = conv;

  // detach lets go of the run this tab is following, because the reader is leaving its session.
  //
  // The run is NOT stopped: it belongs to the gateway, and it keeps working while the reader looks
  // at another conversation. What is dropped is this tab's view of it - the stream, the reconnect
  // timer and the `running` flag - so the conversation the reader opens next starts idle and its
  // composer can send. The row of the session that is still working keeps its spinner until the
  // gateway's own list says the run is over, and opening that session again follows it from the
  // start (showTranscript asks the gateway whether a run is in flight).
  const detach = useCallback(() => {
    const linked = cutLink(linkRef);
    if (reconnectTimer.current) {
      clearTimeout(reconnectTimer.current);
      reconnectTimer.current = null;
    }
    if (!runningRef.current) {
      return;
    }
    const runSid = runSessionRef.current || linked;
    runningRef.current = false;
    rs.setRunning(false);
    runSessionRef.current = "";
    handoffRef.current = false;
    liveTurnRef.current = null;
    rs.setActivity(null);
    rs.setLiveThought(null);
    if (runSid) {
      setSessions((prev) => withSession(prev, runSid, { running: true }));
    }
  }, []);

  useEffect(() => {
    detachRef.current = detach;
  }, [detach]);

  return detach;
}

// runMessages is what the reader sends to a run already in flight: a message, or a stop.
function runMessages(api: Api, rs: RunState, setToast: SetToast) {
  const { sessionRef, handoffRef } = rs;

  // sendWhileRunning sends a message to the session on screen while a run is in flight. The
  // turn (a chat or a task) cuts the model's reply in progress, reads the message at once and
  // shows it in its trail; when nothing can read it the gateway queues it for the end of the
  // turn, and the next run is followed.
  // It answers whether the gateway took the message: one it did not is the sender's to give back.
  const sendWhileRunning = async (text: string): Promise<boolean> => {
    const sid = sessionRef.current;
    handoffRef.current = true;
    const res = await api(SESSIONS_PATH + encodeURIComponent(sid) + "/steer", {
      method: "POST",
      headers: JSON_HEADERS,
      body: JSON.stringify({ task: text }),
    }).catch(() => null);
    if (!res?.ok) {
      handoffRef.current = false;
      setToast({ message: t(TURN_REFUSED), type: "error" });
      return false;
    }
    const body = (await res.json().catch(() => ({}))) as { steered?: boolean };
    if (body.steered) {
      // Read by the run on screen: there is no next run to follow.
      handoffRef.current = false;
    }
    return true;
  };

  // stopRun stops the current turn of the session on screen, with nothing queued behind it.
  const stopRun = () => {
    void api(
      SESSIONS_PATH + encodeURIComponent(sessionRef.current) + "/interrupt",
      {
        method: "POST",
        headers: JSON_HEADERS,
        body: "{}",
      },
    ).catch(() => {});
  };

  return { sendWhileRunning, stopRun };
}

export function useStream({ api, rs, lists, conv, setState, setToast }: Deps) {
  const {
    sessionRef,
    runSessionRef,
    runningRef,
    lastIdRef,
    runIdRef,
    reconnectTimer,
    handoffRef,
    liveTurnRef,
    linkRef,
  } = rs;
  const { setRunningState, fetchSessions } = lists;
  // sessionsRef follows the session list on every render, for the callbacks made only once.
  const sessionsRef = useRef(lists.sessions);
  sessionsRef.current = lists.sessions;
  const {
    loadCheckpoints,
    loadAgents,
    switchSessionRef,
    transcript,
    followRef,
  } = conv;

  // live says whether a stream may still draw: see runLink.ts.
  const live = (link: RunLink) => isLive(link, linkRef, sessionRef.current);

  // finish marks the run as done.
  const finish = useCallback(() => {
    // Cleared against the session the run was STARTED in, not against whatever
    // is on screen now: a user who switched away mid-turn must not have the
    // finished run's flag land on the conversation they switched to.
    setRunningState(false, runSessionRef.current || sessionRef.current);
    runSessionRef.current = "";
    rs.setActivity(null);
    // The turn is over: its steps stay where they are, and the gateway is asked for its side
    // (whether the files were checkpointed) now that the run has ended.
    liveTurnRef.current = null;
    void loadCheckpoints(sessionRef.current);
    // A command that never reported a result (refused, declined, or cut off by a cancel)
    // must not read "running" for ever: it is closed as "no result".
    rs.setShellLog(closeOpenCommands);
    rs.setLiveThought(null);
    // A question the run was waiting on went with it (stopped, cut off): the gateway would refuse
    // its answer.
    rs.setApproval(typedCommandOnly);
    // An answer still being written when the run ended without one (stopped, cut off) is not an
    // answer: it goes, and so does the draw of it that was waiting.
    if (linkRef.current) {
      endDraft(linkRef.current.draft);
    }
    rs.setMessages(withoutDraft);
    setState("ready");
    // The agents' final states and costs, as the gateway has them now that the run is over.
    void loadAgents(sessionRef.current);
    // After a run finishes, refresh the session list so the auto-title shows up.
    fetchSessions();
    // A message sent mid-run starts the next run in the gateway, not through this tab: reload
    // the conversation and follow it. Asked twice because the gateway starts it a beat later.
    if (handoffRef.current) {
      handoffRef.current = false;
      const sid = sessionRef.current;
      const reload = () => {
        if (sessionRef.current === sid && !runningRef.current) {
          void switchSessionRef.current?.(sid, "none", true);
        }
      };
      for (const delay of HANDOFF_RELOAD_MS) {
        setTimeout(reload, delay);
      }
    }
  }, [fetchSessions, loadCheckpoints]);

  const readStream = useReadStream(rs, finish);

  // runOver answers a reconnection refused because the run it followed is over. Gone (404, 410):
  // what it said is in the history, which is read again. Another run in flight (409): the
  // conversation is read again softly, which follows that run from its start as opening the
  // session does. Retrying would only be refused again.
  const runOver = useCallback(
    async (sid: string, status: number) => {
      if (!runningRef.current) {
        return;
      }
      finish();
      if (status === HTTP_CONFLICT) {
        await switchSessionRef.current?.(sid, "none", true);
      } else {
        await transcript();
      }
    },
    [finish, transcript],
  );

  // followReconnect reattaches to a dropped stream.
  //
  // It follows the session ON SCREEN, so a timer left over from a session the reader has left must
  // not fire into the one they are on now: detach() clears it, and a call with no run in flight is
  // a no-op.
  const followReconnect = useCallback(async () => {
    if (!runningRef.current) {
      return;
    }
    const link = openLink(linkRef, sessionRef.current);
    const retry = () => {
      if (live(link) && runningRef.current) {
        setState("reconnecting", true);
        reconnectTimer.current = setTimeout(followReconnect, RECONNECT_MS);
      }
    };
    let res: Response;
    try {
      res = await api(
        eventsPath(link.sid, lastIdRef.current, runIdRef.current),
        { signal: link.ctrl.signal },
      );
    } catch {
      retry();
      return;
    }
    if (!live(link)) {
      return;
    }
    if (RUN_OVER.has(res.status)) {
      await runOver(link.sid, res.status);
      return;
    }
    if (!res.ok) {
      retry();
      return;
    }
    try {
      await readStream(res, link);
    } catch {
      // Stream broke mid-read.
    }
    retry();
  }, [runOver, readStream]);

  useEffect(() => {
    followRef.current = followReconnect;
  }, [followReconnect]);

  const detach = useDetach(rs, lists, conv);

  const refused = (res: Response) =>
    turnRefused(res, sessionsRef, sessionRef, setToast, setState, finish);

  // submit sends a message in auto mode and reads the SSE response: the gateway picks plan or task
  // from the wording (or a leading /plan or /task) and says which in the first progress line.
  // `shown`, when given, is what the conversation draws for the message instead of its text.
  // It answers false when the gateway did not take the message: it leaves the conversation then,
  // as it does on the next reload, and the sender decides what to do with it.
  const submit = useCallback(
    async (
      text: string,
      endpoint?: string,
      shown?: string,
    ): Promise<boolean> => {
      const sid = sessionRef.current;
      const id = rs.nextId();
      const link = openLink(linkRef, sid);
      // The notes of a conversation with nothing in it yet go with its first message, whoever
      // sends it.
      rs.setMessages((prev) => [
        ...prev.filter((m) => m.kind !== "kind"),
        { id, role: "user", text, shown },
      ]);
      const notTaken = () => {
        rs.setMessages((prev) => {
          const rest = prev.filter((m) => m.id !== id);
          return choose(rest.length, rest, [placeholder(rs.nextId)]);
        });
        return false;
      };
      rs.setLiveThought(null);
      // A new run numbers its events from 1 again: a cursor left over from the last one would
      // ask a reconnection for events that do not exist yet.
      restartFollow(rs);
      // Pinned BEFORE the run starts, so the spinner and its clearing are both
      // addressed to the conversation this turn belongs to.
      runSessionRef.current = sid;
      setRunningState(true);
      setState("working");
      let res: Response;
      try {
        res = await api(endpoint || SESSIONS_PATH + sid + "/run", {
          method: "POST",
          headers: JSON_HEADERS,
          body: JSON.stringify({ task: text }),
          signal: link.ctrl.signal,
        });
      } catch {
        // Cut because the reader left the session: the run goes on in the gateway, nothing failed.
        if (!live(link)) {
          return true;
        }
        setToast({ message: t(TURN_REFUSED), type: "error" });
        setState(TURN_REFUSED, true);
        finish();
        return notTaken();
      }
      if (!live(link)) {
        return true;
      }
      if (!res.ok) {
        await refused(res);
        return notTaken();
      }
      try {
        await readStream(res, link);
      } catch {
        // Stream broke mid-flight — try to reconnect.
        if (live(link) && runningRef.current) {
          setState("reconnecting", true);
          reconnectTimer.current = setTimeout(followReconnect, RECONNECT_MS);
        }
        return true;
      }
      // Stream ended normally. If finish() was already called by the done/error
      // event, runningRef is false and this is a no-op. A stream that closed
      // without a terminal event was cut on the way (a proxy, a sleeping phone, a
      // network change), not ended: the run goes on in the gateway, so it is
      // followed again from the last event, and the gateway says whether it is over.
      if (live(link) && runningRef.current) {
        setState("reconnecting", true);
        reconnectTimer.current = setTimeout(followReconnect, RECONNECT_MS);
      }
      return true;
    },
    [finish, readStream, followReconnect],
  );

  const { sendWhileRunning, stopRun } = runMessages(api, rs, setToast);

  return {
    finish,
    readStream,
    followReconnect,
    detach,
    submit,
    sendWhileRunning,
    stopRun,
  };
}

export type Stream = ReturnType<typeof useStream>;
