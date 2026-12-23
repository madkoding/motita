import { useEffect, useRef } from "preact/hooks";
import type { RefObject } from "preact";
import { isImeKey } from "./a11y";

const FOCUSABLE =
  'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),summary,[tabindex]:not([tabindex="-1"])';

// AUTOFOCUS is the element a dialog says it starts on.
const AUTOFOCUS = "[data-autofocus],[autofocus]";

// useDialog gives a modal its keyboard behaviour: focus moves inside when it opens (to the element
// marked data-autofocus, else the first focusable one), Tab stays inside, Escape closes, and focus
// returns to whatever had it before. The listener runs in the capture phase and stops the event, so
// Escape closes only the topmost dialog when one is stacked on another.
// isTopmost tells whether a dialog is the one on top: later siblings in the document are on top.
function isTopmost(el: HTMLElement): boolean {
  const all = document.querySelectorAll("[data-dialog-root]");
  return !all.length || all[all.length - 1] === el;
}

// trapTab keeps Tab inside the dialog: past its last element focus wraps to the first, and
// Shift+Tab before the first wraps to the last.
function trapTab(e: KeyboardEvent, el: HTMLElement) {
  const items = Array.from(el.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    (n) => n.offsetParent !== null || n === document.activeElement,
  );
  if (!items.length) {
    return;
  }
  const a = items[0];
  const z = items[items.length - 1];
  if (
    e.shiftKey &&
    (document.activeElement === a || !el.contains(document.activeElement))
  ) {
    e.preventDefault();
    z.focus();
  } else if (
    !e.shiftKey &&
    (document.activeElement === z || !el.contains(document.activeElement))
  ) {
    e.preventDefault();
    a.focus();
  } else {
    /* inside the dialog the browser moves the focus itself */
  }
}

export function useDialog(
  ref: RefObject<HTMLElement | null>,
  onClose: () => void,
) {
  const closeRef = useRef(onClose);
  closeRef.current = onClose;
  // Read while the dialog is drawn: by the time the effect runs, a field with autofocus may already
  // have taken the focus from what opened it.
  const opener = useRef(document.activeElement as HTMLElement | null);
  useEffect(() => {
    const prev = opener.current;
    const root = ref.current;
    if (root) {
      const first =
        root.querySelector<HTMLElement>(AUTOFOCUS) ||
        root.querySelector<HTMLElement>(FOCUSABLE);
      first?.focus();
    }
    const onKey = (e: KeyboardEvent) => {
      const el = ref.current;
      if (!el || !isTopmost(el)) {
        return;
      }
      // An Escape that drops an IME candidate is the field's: the dialog and what was typed stay.
      if (e.key === "Escape" && !isImeKey(e)) {
        // An open listbox takes its own Escape (it closes the list); the dialog stays.
        const from = e.target as Partial<Element> | null;
        if (
          from?.closest?.('[aria-haspopup="listbox"][aria-expanded="true"]')
        ) {
          return;
        }
        e.preventDefault();
        e.stopPropagation();
        closeRef.current();
        return;
      }
      if (e.key === "Tab") {
        trapTab(e, el);
      }
    };
    document.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("keydown", onKey, true);
      try {
        prev?.focus();
      } catch {
        /* gone */
      }
    };
  }, []);
}
