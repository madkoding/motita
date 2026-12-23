// Follow the end of a scrolling box that keeps growing, until the reader takes the scroll.
//
// It is what both retro drawers (the terminal and the thinking one) do, so it lives once. The
// rules were each learned by measurement, and they are kept exactly as they were in App.tsx:
//   - a scroll event does not say who caused it, so the box is taken off the end only while the
//     READER is acting on it (wheel, touch, or a drag on the bar), never because it grew;
//   - whatever changes the box's content - a typed character, a new entry - is what asks to
//     follow, so no writer has to remember to;
//   - opening the drawer lands on the end at once; the glide is for what arrives afterwards.
import { useCallback, useEffect, useMemo, useRef } from "preact/hooks";
import { createFollower } from "./smoothscroll";

// How long after the reader's own wheel, touch or drag a scroll is still taken as theirs.
const USER_SCROLL_MS = 800;

export function useFollowEnd(open: boolean, tau = 110) {
  const ref = useRef<HTMLDivElement>(null);
  const pinned = useRef(true);
  const userAt = useRef(0);
  const dragging = useRef(false);
  const follower = useRef(
    createFollower(
      () => ref.current,
      () => pinned.current,
      tau,
    ),
  );

  const stick = useCallback(() => {
    follower.current.kick();
  }, []);
  const markUser = useCallback(() => {
    userAt.current = performance.now();
  }, []);
  const onScroll = useCallback(() => {
    const el = ref.current;
    if (!el) {
      return;
    }
    const theirs =
      dragging.current || performance.now() - userAt.current < USER_SCROLL_MS;
    if (pinned.current && !theirs) {
      // The follower's own scroll: it changes nothing, so the box is not measured for it.
      return;
    }
    const gap = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (theirs) {
      pinned.current = gap < 24;
      // The reader has taken the scroll: whatever glide is under way stops with it.
      if (!pinned.current) {
        follower.current.stop();
      }
    } else if (gap < 2) {
      pinned.current = true;
    } else {
      // The box grew under a reader who is away from the end: it stays where it is.
    }
  }, []);
  const onPointerDown = useCallback(() => {
    dragging.current = true;
    markUser();
  }, [markUser]);

  useEffect(() => {
    const up = () => {
      dragging.current = false;
    };
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
    return () => {
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", up);
    };
  }, []);

  useEffect(() => {
    const el = ref.current;
    if (!el || typeof MutationObserver === "undefined") {
      return undefined;
    }
    const mo = new MutationObserver(() => stick());
    mo.observe(el, { childList: true, subtree: true, characterData: true });
    return () => mo.disconnect();
  }, [stick]);

  useEffect(() => {
    if (!open) {
      return;
    }
    pinned.current = true;
    follower.current.jump();
  }, [open]);

  // One object for the box's whole life: it goes into the store, and a new one per render drew
  // both drawers again on every change of the page.
  return useMemo(
    () => ({
      ref,
      stick,
      handlers: {
        onScroll,
        onWheel: markUser,
        onTouchStart: markUser,
        onTouchMove: markUser,
        onPointerDown,
      },
    }),
    [stick, onScroll, markUser, onPointerDown],
  );
}
