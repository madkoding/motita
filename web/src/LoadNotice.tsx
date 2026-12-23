// The notice of a page whose code could not be loaded: Motita was updated under it and it has to be
// opened again, or a part did not arrive and can be asked for once more. It is a bar at the top like
// the connection's, over any open dialog, and it leaves by itself.
import { t } from "./i18n";
import { choose } from "./choose";
import { retryParts, useLoadTrouble } from "./loadTrouble";

export function LoadNotice() {
  const trouble = useLoadTrouble();
  if (!trouble) {
    return null;
  }
  const updated = trouble === "updated";
  return (
    <div
      role="alert"
      class="fixed top-0 inset-x-0 z-90 flex flex-wrap items-center justify-center gap-x-3 gap-y-1 px-3 py-1.5 text-xs bg-accent text-[var(--on-accent)]"
    >
      {choose(
        updated,
        t("Motita was updated. Reload the page to keep using all of it."),
        t("A part of the page could not be loaded."),
      )}
      <button
        type="button"
        class="font-semibold underline min-h-[24px]"
        onClick={() => choose(updated, reloadPage, retryParts)()}
      >
        {choose(updated, t("Reload page"), t("Try again"))}
      </button>
    </div>
  );
}

function reloadPage() {
  window.location.reload();
}

// PartFailed stands where a part of a dialog should be, while its code could not be loaded.
export function PartFailed() {
  return (
    <p class="text-sm text-[#9a9aaa]">
      {t("A part of the page could not be loaded.")}
    </p>
  );
}
