// keepIfSame answers prev when next holds the same data, so a state setter given it changes
// nothing and nothing re-renders. A poll that reads an unchanged list every few seconds otherwise
// hands Preact a new object each time, and every component that reads the state draws again.
export function keepIfSame<T>(prev: T, next: T): T {
  if (JSON.stringify(prev) === JSON.stringify(next)) {
    return prev;
  }
  return next;
}

// visible says whether the page is on screen: a poll skips its tick while it is not, and the
// change feed or the next visible tick brings the page up to date.
export function visible(): boolean {
  return document.visibilityState !== "hidden";
}

// sessionFeed says whether the page is following the gateway's combined change stream, the one
// that sends a "sessions" event when a session starts or stops running. While it is, the session
// list needs no poll of its own: the feed already reads it again when anything a row shows moves.
export const sessionFeed = { live: false };
