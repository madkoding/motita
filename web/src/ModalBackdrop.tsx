// The dimmed layer under a dialog, and what makes it one: a screen reader is told it is a dialog and
// its name, the keyboard moves into it, stays in it and goes back where it was, and Escape closes it
// (useDialog). A click on the layer (and not inside the dialog) closes it too, and a click inside
// never reaches the page's own click listeners. However the dialog is closed, it leaves the way it
// came: the backdrop fades and the dialog shrinks away (motion.ts).
import { useRef } from "preact/hooks";
import type { ComponentChildren } from "preact";
import { useBackdropClose } from "./useBackdropClose";
import { useDialog } from "./useDialog";
import { useLeave } from "./motion";

// The backdrop most dialogs share.
export const BACKDROP_CLASS =
  "fixed inset-0 bg-black/60 backdrop-blur-xs z-50 flex items-center justify-center p-4";

interface Layer {
  onClose: () => void;
  class?: string;
  "data-testid"?: string;
  children: ComponentChildren;
}

// label is the dialog's name. A layer that is not a dialog (a menu's click catcher) has none: it
// says modal={false}, keeps the keyboard behaviour and is not announced, nor does the toast move
// out of its way (see .toast-layer in index.css).
type Props = Layer &
  ({ modal?: true; label: string } | { modal: false; label?: undefined });

export function ModalBackdrop({
  onClose,
  class: cls = BACKDROP_CLASS,
  modal = true,
  label,
  children,
  ...rest
}: Props) {
  const ref = useRef<HTMLDivElement>(null);
  useDialog(ref, onClose);
  useBackdropClose(ref, onClose);
  useLeave(ref, "fade", "pop");
  return (
    <div
      {...rest}
      {...(modal && {
        role: "dialog",
        "aria-modal": "true",
        "data-modal": true,
      })}
      ref={ref}
      class={cls}
      aria-label={label}
      data-dialog-root
    >
      {children}
    </div>
  );
}
