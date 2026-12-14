// The app's store reaches its components through a hub instead of as the context value itself.
//
// Measured (2026-12-13): the store is a new object on every render of the app, and it was the
// context value, so every component that read it drew again on any change anywhere: each key typed
// in the input, each event of a run, each poll. With 60 sessions a single key was ~450 component
// renders, the whole sidebar included.
//
// The hub is one object for the life of the page. Each component reads the store through a proxy
// that notes which fields it read (`lists.sessions`, `rs.running`, `isMerged`...), with the value it
// saw. After each render of the app the hub tells every reader, and a reader draws again only when
// one of the values it read is no longer the same one. A field that changes identity on every render
// (a function that is not memoised) still makes its readers draw every time, as before: the hub can
// only save work, never hide a change.
import { useContext, useLayoutEffect, useReducer, useRef } from "preact/hooks";
import type { Context } from "preact";

// Hub holds the latest store and who reads it.
export interface Hub<S> {
  readonly isHub: true;
  current: S;
  readers: Set<() => void>;
}

export function makeHub<S>(store: S): Hub<S> {
  return { isHub: true, current: store, readers: new Set() };
}

// isHub tells the hub from a plain store, which tests (and any caller that wants every change)
// may still hand the context.
function isHub<S>(v: unknown): v is Hub<S> {
  return typeof v === "object" && v !== null && (v as Hub<S>).isHub === true;
}

// useHub keeps a hub on the store of this render and tells its readers once the render is done.
export function useHub<S>(store: S): Hub<S> {
  const hub = useRef<Hub<S> | null>(null);
  if (!hub.current) {
    hub.current = makeHub(store);
  }
  const h = hub.current;
  // Set during the render, so the components drawn in this same pass read this store.
  h.current = store;
  useLayoutEffect(() => {
    for (const read of [...h.readers]) {
      read();
    }
  });
  return h;
}

type Seen = Map<string, unknown>;

// valueAt reads a path ("lists" or "lists.sessions") from the store.
function valueAt(store: unknown, path: string): unknown {
  const dot = path.indexOf(".");
  const top = (store as Record<string, unknown>)[
    path.slice(0, dot < 0 ? undefined : dot)
  ];
  if (dot < 0) {
    return top;
  }
  return (top as Record<string, unknown>)[path.slice(dot + 1)];
}

// stale says whether any value a reader saw is no longer the one the store holds.
export function stale(store: unknown, seen: Seen): boolean {
  for (const [path, value] of seen) {
    if (!Object.is(valueAt(store, path), value)) {
      return true;
    }
  }
  return false;
}

function isObject(v: unknown): v is object {
  return typeof v === "object" && v !== null;
}

// note records a value the first time a path is read in this render.
function note(seen: Seen, path: string, value: unknown) {
  if (!seen.has(path)) {
    seen.set(path, value);
  }
}

// Views are one reader's proxies: the store's and, per part, the part's. A part keeps its proxy
// while it is the same object, so a part used as a hook dependency changes exactly when it did.
interface Views {
  store: object | null;
  storeView: object | null;
  parts: Map<string, { target: object; view: object }>;
  // calls are the stand-ins for the store's functions, by path (see callAt).
  calls: Map<string, (...args: unknown[]) => unknown>;
  // latest is the store as it is now.
  latest: () => unknown;
}

type Fn = (...args: unknown[]) => unknown;

// RAW are the store's functions handed out as they are: `api` is made once per computer shown,
// and callers pass it on and compare it as the value it is.
const RAW = new Set(["api"]);

// callAt is a function of the store, by path, that always calls the store's latest one.
//
// A function is not what a component draws: it is what a click calls later. Many of the store's
// functions are made anew on every render, so noting them would make every reader draw on every
// change, which is what the hub is for avoiding. Not noting them, a component that did not draw
// again would still hold the function of an older render, which closes over older state. The
// stand-in solves both: one identity for the reader's whole life, and the latest function on call.
function callAt(views: Views, path: string): Fn {
  let call = views.calls.get(path);
  if (!call) {
    call = (...args: unknown[]) =>
      (valueAt(views.latest(), path) as Fn)(...args);
    views.calls.set(path, call);
  }
  return call;
}

function partView(
  views: Views,
  seen: { current: Seen },
  key: string,
  part: object,
): object {
  const had = views.parts.get(key);
  if (had && had.target === part) {
    return had.view;
  }
  const view = new Proxy(part, {
    get(target, field, receiver) {
      const value = Reflect.get(target, field, receiver);
      if (typeof field !== "string") {
        return value;
      }
      const path = key + "." + field;
      if (typeof value === "function") {
        return callAt(views, path);
      }
      note(seen.current, path, value);
      return value;
    },
  });
  views.parts.set(key, { target: part, view });
  return view;
}

function storeView<S>(views: Views, seen: { current: Seen }, store: S): S {
  if (views.store === store) {
    return views.storeView as S;
  }
  const view = new Proxy(store as object, {
    get(target, key, receiver) {
      const value = Reflect.get(target, key, receiver);
      if (typeof key !== "string") {
        return value;
      }
      if (typeof value === "function" && !RAW.has(key)) {
        return callAt(views, key);
      }
      if (isObject(value) && !Array.isArray(value)) {
        // The part itself is not noted: what of it is read is.
        return partView(views, seen, key, value);
      }
      note(seen.current, key, value);
      return value;
    },
  });
  views.store = store as object;
  views.storeView = view;
  return view as S;
}

// useHubStore is the store for one component: drawn again only when what it read changed.
export function useHubStore<S>(ctx: Context<unknown>): S {
  const value = useContext(ctx);
  const [, redraw] = useReducer((n: number) => n + 1, 0);
  const seen = useRef<Seen>(new Map());
  const hub = choose(isHub<S>(value), value as Hub<S>, null);
  const views = useRef<Views>({
    store: null,
    storeView: null,
    parts: new Map(),
    calls: new Map(),
    latest: () => undefined,
  });
  views.current.latest = () => hub?.current;
  // What this render reads is what it depends on: start the list again.
  seen.current = new Map();
  useLayoutEffect(() => {
    if (!hub) {
      return undefined;
    }
    const read = () => {
      if (stale(hub.current, seen.current)) {
        redraw(0);
      }
    };
    hub.readers.add(read);
    return () => {
      hub.readers.delete(read);
    };
  }, [hub]);
  if (!hub) {
    return value as S;
  }
  return storeView(views.current, seen, hub.current);
}

function choose<T>(cond: boolean, a: T, b: T): T {
  return cond ? a : b;
}
