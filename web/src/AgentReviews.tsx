// What the reviews of an ultracode run found, at the top of the agents drawer: a section per review
// and, in it, each finding with who found it and how it ended. A finding unfolds its detail.
import { t, tf, plural } from "./i18n";
import { choose } from "./choose";
import type { AgentInfo, AgentReview, ReviewFinding } from "./appTypes";

// OUTCOMES is how a finding's state reads, and whether it is settled well ("ok"), still asks to be
// looked at ("warn") or needs nothing (""). The words are the terminal's.
const OUTCOMES: Record<string, [words: string, tone: string]> = {
  checking: ["being checked", ""],
  refuted: ["refuted", ""],
  not_passed_on: ["not passed on", ""],
  sent_back: ["sent back to be fixed", "busy"],
  fixed: ["fixed", "ok"],
  found_again: ["found again", "warn"],
  not_checked_again: ["not checked again", "warn"],
  open: ["left open", "warn"],
};

// lenses names reviewers by what they look for.
const lenses = (names: string[]) => names.map((n) => t(n)).join(", ");

// foundIn says what a review found. One that a reviewer did not finish never reads as clean.
function foundIn(r: AgentReview): string {
  const n = (r.findings || []).length;
  const missing = (r.missing || []).length;
  if (n > 0) {
    return plural(n, "1 finding", "{n} findings");
  }
  if (!r.done) {
    return t("the reviewers are reading");
  }
  if (missing === 0) {
    return t("nothing found");
  }
  return choose(
    missing >= r.reviewers,
    t("NOT reviewed: no reviewer finished"),
    t("nothing found by the ones that finished"),
  );
}

function Finding({ f }: { f: ReviewFinding }) {
  // A state this page does not know, from a newer gateway, is shown as it came.
  const [words, tone] = OUTCOMES[f.outcome] || [f.outcome, ""];
  return (
    <details class="review-finding">
      <summary>
        <span class="review-title">{f.title}</span>
        <span class={`review-outcome is-${tone}`}>{t(words)}</span>
      </summary>
      <div class="review-facts">
        {f.file && <code>{f.file}</code>}
        {f.severity && <span>{t(f.severity)}</span>}
        {f.found_by && (
          <span>{tf("found by: {who}", { who: lenses(f.found_by) })}</span>
        )}
        {f.unchecked && <span>{t("no second agent confirmed it")}</span>}
      </div>
      {f.detail && <pre class="agent-summary">{f.detail}</pre>}
      {f.why && <p class="review-why">{tf("why: {text}", { text: f.why })}</p>}
    </details>
  );
}

function Review({ r }: { r: AgentReview }) {
  const missing = r.missing || [];
  const none = r.done && missing.length >= r.reviewers;
  return (
    <section class="agent-review">
      <h4>
        {tf("Review {n}", { n: r.round })} · {foundIn(r)}
        {missing.length > 0 && !none && (
          <span class="review-warn">
            {" · "}
            {tf("did not finish: {who}", { who: lenses(missing) })}
          </span>
        )}
        {r.edited && (
          <span class="review-warn">
            {" · "}
            {t("the change was edited after it")}
          </span>
        )}
      </h4>
      {(r.findings || []).map((f, i) => (
        <Finding key={i} f={f} />
      ))}
    </section>
  );
}

export function AgentReviews({ agents }: { agents: AgentInfo[] }) {
  const reviews = agents.flatMap((a) => a.reviews || []);
  return (
    <>
      {reviews.map((r) => (
        <Review key={r.round} r={r} />
      ))}
    </>
  );
}
