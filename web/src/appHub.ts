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
      // One reader that fails is not told; the ones after it still are, or the page would freeze.
      try {
        read();
      } catch (err) {
        console.error(err);
      }
    }
  });
  return h;
}

type Seen = Map<string, unknown>;

type Fields = Record<string, unknown>;

// PRESENT marks the path that notes a part being there at all ("?session"), whatever is read of it:
// a part can go away (the last session deleted) while the one field read of it was already empty.
const PRESENT = "?";

// valueAt reads a path ("lists", "lists.sessions" or "?lists") from the store. A field of a part
// that is no longer there reads as undefined.
function valueAt(store: unknown, path: string): unknown {
  const fields = store as Fields;
  if (path.startsWith(PRESENT)) {
    return isPart(fields[path.slice(PRESENT.length)]);
  }
  const [top, field] = path.split(".");
  if (field === undefined) {
    return fields[top];
  }
  return (fields[top] as Fields | undefined | null)?.[field];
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

// isPart says a value of the store is a part of it, read field by field.
function isPart(v: unknown): v is object {
  return typeof v === "object" && v !== null && !Array.isArray(v);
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
      if (isPart(value)) {
        // The part itself is not noted, only that it is there: what of it is read is.
        note(seen.current, PRESENT + key, true);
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

// useHubValue is one value worked out from the store, for a component that draws again only when
// that value changes. A row of a list wants to know whether it is the open one: reading the open
// row's id (useHubStore) draws every row each time it moves, and asking "is it me?" draws two.
export function useHubValue<S, T>(
  ctx: Context<unknown>,
  pick: (store: S) => T,
): T {
  const value = useContext(ctx);
  const [, redraw] = useReducer((n: number) => n + 1, 0);
  const hub = choose(isHub<S>(value), value as Hub<S>, null);
  const picked = pick((hub ?? { current: value as S }).current);
  // What the last draw saw, and how it asked: the function may close over newer props.
  const last = useRef({ pick, picked });
  last.current = { pick, picked };
  useLayoutEffect(() => {
    if (!hub) {
      return undefined;
    }
    const read = () => {
      if (!Object.is(last.current.pick(hub.current), last.current.picked)) {
        redraw(0);
      }
    };
    hub.readers.add(read);
    return () => {
      hub.readers.delete(read);
    };
  }, [hub]);
  return picked;
}

function choose<T>(cond: boolean, a: T, b: T): T {
  return cond ? a : b;
}
