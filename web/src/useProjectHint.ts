// The offer to give a conversation a project: made when the person talks about a repository (see
// projectHints.ts), done only when they accept it, with the same requests the project dialogs send.
import { useCallback, useMemo, useState } from "preact/hooks";
import { t, tf } from "./i18n";
import { slugOf } from "./appParse";
import { errorMessage } from "./errors";
import { CloneError, connectionFor } from "./cloneErrors";
import {
  hintKey,
  projectHint,
  type ProjectHint,
  type RepoMention,
} from "./projectHints";
import type { Api } from "./prApi";
import type { GitConnectRequest, SetToast } from "./appTypes";
import type { RunState } from "./useRunState";
import type { SessionList } from "./useSessionList";
import { JSON_HEADERS, SESSIONS_PATH } from "./appConst";

const TURNED_DOWN_KEY = "motita.ui.projectHintsTurnedDown";
const TURNED_DOWN_MAX = 300;
// How much of the session id names the folder of a project whose title makes none.
const FOLDER_ID_CHARS = 6;

interface Deps {
  api: Api;
  rs: RunState;
  lists: SessionList;
  setToast: SetToast;
  setGitConnect: (request: GitConnectRequest) => void;
}

// send posts a JSON body and answers the project or session it returns, or throws the reason.
async function send(api: Api, path: string, body: object, method = "POST") {
  const res = await api(path, {
    method,
    headers: JSON_HEADERS,
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    throw new CloneError(await res.json().catch(() => ({})), res.status);
  }
  return res.json();
}

// newProjectOf is the title a new project gets and the repository it is cloned from, if any.
function newProjectOf(
  hint:
    { kind: "create"; repo: RepoMention } | { kind: "start"; title: string },
) {
  if (hint.kind === "start") {
    return { title: hint.title, gitUrl: undefined };
  }
  return { title: hint.repo.name, gitUrl: hint.repo.url };
}

// settle does what the hint offers and answers the toast to tell it with.
async function settle(
  api: Api,
  sessionId: string,
  hint: ProjectHint,
): Promise<string> {
  const move = (projectId: string) =>
    send(api, SESSIONS_PATH + encodeURIComponent(sessionId) + "/project", {
      project_id: projectId,
    });
  const { title, gitUrl } = newProjectOf(hint);
  const created = await send(api, "/v1/projects", {
    title,
    dir: slugOf(title) || "project-" + sessionId.slice(0, FOLDER_ID_CHARS),
    git_url: gitUrl,
  });
  try {
    await move(created.id);
  } catch (e) {
    throw new Error(
      tf(
        'The project "{title}" was created, but the session was not moved: {err}',
        {
          title,
          err: errorMessage(e),
        },
      ),
    );
  }
  return tf('Project "{title}" created and this session moved into it', {
    title,
  });
}

// readTurnedDown is the offers the person turned down, as this browser remembers them.
function readTurnedDown(): string[] {
  try {
    return JSON.parse(localStorage.getItem(TURNED_DOWN_KEY) ?? "[]");
  } catch {
    return [];
  }
}

// keepTurnedDown remembers them, the latest few hundred.
function keepTurnedDown(keys: string[]) {
  try {
    localStorage.setItem(
      TURNED_DOWN_KEY,
      JSON.stringify(keys.slice(-TURNED_DOWN_MAX)),
    );
  } catch {
    /* ignore */
  }
}

// useProjectHint is the offer for the conversation on screen, while it is idle and the person has
// not turned it down, and what accepting or turning it down does.
export function useProjectHint({
  api,
  rs,
  lists,
  setToast,
  setGitConnect,
}: Deps) {
  const { sessionId, running, messages, noSession } = rs;
  const [turnedDown, setTurnedDown] = useState<string[]>(readTurnedDown);
  const [busy, setBusy] = useState(false);
  const hint = useMemo(() => {
    const session = lists.sessions.find((s) => s.id === sessionId);
    const offer = projectHint(messages, session);
    if (
      !offer ||
      running ||
      noSession ||
      turnedDown.includes(hintKey(sessionId, offer))
    ) {
      return null;
    }
    return offer;
  }, [
    messages,
    sessionId,
    lists.sessions,
    lists.projects,
    running,
    noSession,
    turnedDown,
  ]);

  const dismiss = useCallback(() => {
    if (hint) {
      setTurnedDown((prev) => {
        const next = [...prev, hintKey(sessionId, hint)];
        keepTurnedDown(next);
        return next;
      });
    }
  }, [hint, sessionId]);

  const accept = useCallback(async () => {
    if (!hint || busy) {
      return;
    }
    setBusy(true);
    try {
      const message = await settle(api, sessionId, hint);
      setToast({ message, type: "success" });
    } catch (e) {
      const connection = e instanceof CloneError && connectionFor(e.refusal);
      if (connection) {
        // The repository needs a login: once its server is connected the offer goes on.
        setGitConnect({ ...connection, then: () => void accept() });
        return;
      }
      setToast({
        message: t("Could not set up the project"),
        type: "error",
        detail: errorMessage(e),
      });
    } finally {
      setBusy(false);
      await Promise.all([lists.fetchProjects(), lists.fetchSessions()]);
    }
  }, [
    hint,
    busy,
    api,
    sessionId,
    setToast,
    setGitConnect,
    lists.fetchProjects,
    lists.fetchSessions,
  ]);

  return { hint, busy, accept, dismiss };
}

export type ProjectHintState = ReturnType<typeof useProjectHint>;
