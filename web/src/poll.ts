// keepIfSame answers prev when next holds the same data, so a state setter given it changes
// nothing and nothing re-renders. A poll that reads an unchanged list every few seconds otherwise
// hands Preact a new object each time, and every component that reads the state draws again.
export function keepIfSame<T>(prev: T, next: T): T {
  if (JSON.stringify(prev) === JSON.stringify(next)) {
    return prev;
  }
  return next;
}

// keepRows is keepIfSame for a list, row by row: the rows that hold the same data keep their
// identity, and so does the list when all of them do and in the same order. One conversation that
// starts running then draws its own row of the sidebar instead of every one of them.
export function keepRows<T extends { id: string }>(prev: T[], next: T[]): T[] {
  const had = new Map(prev.map((row) => [row.id, row]));
  const rows = next.map((row) => keepIfSame(had.get(row.id) ?? row, row));
  if (rows.length === prev.length && rows.every((row, i) => row === prev[i])) {
    return prev;
  }
  return rows;
}

// visible says whether the page is on screen: a poll skips its tick while it is not, and the
// change feed or the next visible tick brings the page up to date.
export function visible(): boolean {
  return document.visibilityState !== "hidden";
}

// whenVisible wraps a poll's tick so it does nothing while the tab is hidden (audit W11): the
// settings polls only matter to someone looking at them.
export function whenVisible(tick: () => unknown): () => void {
  return () => {
    if (visible()) {
      void tick();
    }
  };
}

// sessionFeed says whether the page is following the gateway's combined change stream, the one
// that sends a "sessions" event when a session starts or stops running. While it is, the session
// list needs no poll of its own: the feed already reads it again when anything a row shows moves.
export const sessionFeed = { live: false };
