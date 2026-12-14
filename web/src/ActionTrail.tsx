import { useCallback, useState } from "preact/hooks";
import type { ComponentChildren } from "preact";
import { plural, t } from "./i18n";
import { choose } from "./choose";

// actionLabel is the counter shown while the list of actions is collapsed.
export function actionLabel(n: number): string {
  return plural(n, "1 action", "{n} actions");
}

// ActionCount is the counter of a turn's actions: a button that opens or closes their detail,
// wherever that detail is drawn.
export function ActionCount({
  count,
  open,
  onToggle,
}: {
  count: number;
  open: boolean;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      class="action-trail-toggle"
      aria-expanded={open}
      onClick={onToggle}
    >
      <span class="action-trail-caret" aria-hidden="true">
        {choose(open, "▾", "▸")}
      </span>
      <span class="action-trail-count">{actionLabel(count)}</span>
    </button>
  );
}

// useFold is whether a turn's actions are shown: open while the turn is live and folded once it
// is over, until the reader clicks the counter, whose choice then holds.
//
// Seen 2026-12-13: folded during the run too, the agent's work showed as "deciding the next
// step…" alone, with the actions behind a small counter nobody thinks to press while waiting.
export function useFold(live: boolean): [boolean, () => void] {
  const [chosen, setChosen] = useState<boolean | null>(null);
  const open = chosen ?? live;
  const toggle = useCallback(() => setChosen(!open), [open]);
  return [open, toggle];
}

// ActionTrail shows the commands and actions of a turn as a counter. The detail is open while
// the turn is live and collapsed after it, and opens or closes when the counter is clicked.
export function ActionTrail({
  count,
  live = false,
  children,
}: {
  count: number;
  live?: boolean;
  children: ComponentChildren;
}) {
  const [open, toggle] = useFold(live);
  return (
    <div class="action-trail">
      <ActionCount count={count} open={open} onToggle={toggle} />
      {open && (
        <div class="activity-trail" aria-label={t("steps")}>
          {children}
        </div>
      )}
    </div>
  );
}
