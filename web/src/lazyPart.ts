// lazyPart is a component whose code is loaded the first time it is drawn: the dialogs (settings,
// memory, git, pull requests...) are not on screen when the page opens, and in the main bundle
// they made it 734 KB (measured 2026-12-13). Until the code arrives the part draws nothing, which
// is what a closed dialog draws anyway. A load that fails is tried again on the next draw or when
// the reader asks (see loadTrouble.ts, which tells them); until then a part of an open dialog can
// draw `failed` in its place.
//
// preloadParts loads every part's code once the page has settled, so a dialog opens at once and
// the service worker holds its chunk for an offline visit.
import { h, type ComponentType } from "preact";
import { useEffect, useState } from "preact/hooks";
import { partFailed, partSettled } from "./loadTrouble";

type Loader = () => Promise<unknown>;
const loaders: Loader[] = [];

export function lazyPart<T extends ComponentType<any>>(
  load: () => Promise<T>,
  failed?: ComponentType,
): T {
  let loaded: T | null = null;
  let pending: Promise<T> | null = null;
  const fetchIt = (): Promise<T> => {
    pending ??= load().then(
      (c) => {
        loaded = c;
        return c;
      },
      (e: unknown) => {
        pending = null;
        throw e;
      },
    );
    return pending;
  };
  loaders.push(fetchIt);
  function Lazy(props: object) {
    const [broken, setBroken] = useState(false);
    const [, redraw] = useState(0);
    useEffect(() => {
      if (loaded) {
        return undefined;
      }
      let live = true;
      const ask = () =>
        fetchIt().then(
          () => {
            partSettled(ask);
            if (live) {
              redraw((n) => n + 1);
            }
          },
          () => {
            if (live) {
              setBroken(true);
              partFailed(ask);
            }
          },
        );
      void ask();
      return () => {
        live = false;
        partSettled(ask);
      };
    }, []);
    if (!loaded) {
      return broken && failed ? h(failed, {}) : null;
    }
    return h(loaded, props);
  }
  return Lazy as unknown as T;
}

// preloadParts loads the code of every lazy part; a failure is left for the part's own draw.
export function preloadParts(): Promise<void> {
  return Promise.all(loaders.map((l) => l().catch(() => undefined))).then(
    () => undefined,
  );
}
