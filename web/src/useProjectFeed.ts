// Changes under a project (a branch switched, a file edited, a repository that moved) reach an open
// page as they happen: the gateway sends an event when what a project shows differs, and the page
// reads the projects again. The feed also reads them when it (re)connects and when the tab comes
// back to the front, which is when a page may have missed something.
//
// Only a tab on screen holds the connection. A browser opens at most six to one HTTP/1.1 server, for
// all its tabs together: with one kept per tab, the sixth tab left none for anything else and every
// request of every tab waited for good. A hidden tab shows nothing that the feed keeps current, and
// what notifies while it is hidden (web push, the run's own stream) does not come down here.
//
// The sessions have the same feed: a turn started or ended from another browser or computer, a
// session renamed or created there. Without it a page polled the list only while a run of its own
// was in flight, and a conversation open on two machines drifted apart until it was reloaded.
//
// Both feeds come down one stream (/v1/events), so a tab holds one connection, not one per feed. A
// gateway from before that stream (a remote computer not yet updated) answers 404, and the page
// falls back to the projects' own stream there.
import { useEffect } from "preact/hooks";
import { PROJECT_FEED_RETRY_MS } from "./appConst";
import { readFrames } from "./useUpdates";
import type { Api } from "./prApi";
import { sessionFeed, visible } from "./poll";

export const EVENTS_URL = "/v1/events";
export const PROJECT_EVENTS_URL = "/v1/projects/events";
const HTTP_NOT_FOUND = 404;

// nextUrl is where to listen after an answer that was not a stream: a gateway without the
// combined one (404) is followed on the projects' own.
function nextUrl(status: number, url: string): string {
  if (status === HTTP_NOT_FOUND) {
    return PROJECT_EVENTS_URL;
  }
  return url;
}

type Refresh = () => Promise<unknown>;

// FEED_FRESH_MS is how old the last full read may be for a connect to skip reading again.
export const FEED_FRESH_MS = 2000;

// useChangeFeed follows the gateway's change stream: "projects" reads the projects again,
// "sessions" the sessions, and both are read when it (re)connects and when the tab is shown again.
// A hidden tab does not follow it.
export function useChangeFeed(
  api: Api,
  fetchProjects: Refresh,
  fetchSessions: Refresh,
  authOk: boolean,
) {
  useEffect(() => {
    if (!authOk) {
      return undefined;
    }
    let ctrl = new AbortController();
    let retry: ReturnType<typeof setTimeout> | undefined;
    let url = EVENTS_URL;
    // The lists were just read when the app started or the tab was shown: a connect soon after has
    // nothing new to fetch (audit W10). A later one might have missed a change.
    let readAt = Date.now();
    const both = () => {
      readAt = Date.now();
      void fetchProjects();
      void fetchSessions();
    };
    const onFrame = (frame: string) => {
      if (frame.includes("event: projects")) {
        void fetchProjects();
      }
      if (frame.includes("event: sessions")) {
        void fetchSessions();
      }
    };
    const follow = async (signal: AbortSignal) => {
      try {
        const res = await api(url, { signal });
        if (res.ok && res.body) {
          if (Date.now() - readAt >= FEED_FRESH_MS) {
            both();
          }
          // Only the combined stream carries "sessions": the projects' own does not.
          sessionFeed.live = url === EVENTS_URL;
          await readFrames(res.body.getReader(), onFrame);
        } else {
          url = nextUrl(res.status, url);
        }
      } catch {
        /* dropped: listen again below */
      }
      if (!signal.aborted) {
        sessionFeed.live = false;
        retry = setTimeout(() => void follow(signal), PROJECT_FEED_RETRY_MS);
      }
    };
    const start = () => {
      ctrl = new AbortController();
      void follow(ctrl.signal);
    };
    const stop = () => {
      sessionFeed.live = false;
      ctrl.abort();
      clearTimeout(retry);
    };
    const onVisibility = () => {
      stop();
      if (visible()) {
        both();
        start();
      }
    };
    if (visible()) {
      start();
    }
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      stop();
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [authOk, fetchProjects, fetchSessions]);
}
