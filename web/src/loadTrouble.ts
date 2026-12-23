// What the page knows about code it could not load. The page's parts are files named by their
// content, so a gateway updated under an open page no longer has the ones that page asks for: every
// dialog not opened yet stays closed until the page is loaded again, and the person has to be told.
// The same failure on a bad connection only needs another try.
import { useEffect, useState } from "preact/hooks";

// LoadTrouble is "updated" when the gateway serves another build than this page's, "failed" when a
// part on screen could not be loaded for any other reason, and "" when there is none.
export type LoadTrouble = "" | "updated" | "failed";

let trouble: LoadTrouble = "";
const listeners = new Set<() => void>();
// waiting are the parts on screen without their code: how to ask for each again.
const waiting = new Set<() => void>();

function setTrouble(next: LoadTrouble) {
  trouble = next;
  for (const tell of listeners) {
    tell();
  }
}

// pageIsOld says whether the gateway serves another build than the one this page runs: its
// document names another bundle. A gateway that does not answer proves nothing.
export async function pageIsOld(): Promise<boolean> {
  const bundle = document
    .querySelector('script[type="module"][src]')
    ?.getAttribute("src");
  if (!bundle) {
    return false;
  }
  try {
    const res = await fetch("/", { cache: "no-store" });
    return res.ok && !(await res.text()).includes(bundle);
  } catch {
    return false;
  }
}

// noteLoadFailure looks into code that did not load, and says what the page should show.
export async function noteLoadFailure(): Promise<void> {
  if (await pageIsOld()) {
    setTrouble("updated");
  } else if (waiting.size > 0 && trouble !== "updated") {
    setTrouble("failed");
  } else {
    // What the page goes on without (the colours of a block of code): nothing to say.
  }
}

// partFailed notes a part on screen whose code did not load.
export function partFailed(retry: () => void) {
  waiting.add(retry);
  void noteLoadFailure();
}

// partSettled takes a part off the list: its code arrived, or it is no longer on screen.
export function partSettled(retry: () => void) {
  waiting.delete(retry);
  if (waiting.size === 0 && trouble === "failed") {
    setTrouble("");
  }
}

// retryParts asks again for the code of every part on screen that lacks it.
export function retryParts() {
  for (const retry of [...waiting]) {
    retry();
  }
}

// useLoadTrouble is the trouble to show. It also listens to the failures Vite reports: every
// import() of the page, whoever asked.
export function useLoadTrouble(): LoadTrouble {
  const [, redraw] = useState(0);
  useEffect(() => {
    const tell = () => redraw((n) => n + 1);
    const failed = () => void noteLoadFailure();
    listeners.add(tell);
    window.addEventListener("vite:preloadError", failed);
    return () => {
      listeners.delete(tell);
      window.removeEventListener("vite:preloadError", failed);
    };
  }, []);
  return trouble;
}
