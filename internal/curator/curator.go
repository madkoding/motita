// Package curator implements background maintenance for agent-created skills.
//
// Two phases, same as Hermes:
//  1. Deterministic (no LLM): skills unused for stale_after_days become stale;
//     skills unused for archive_after_days are moved to .archive/ (recoverable).
//  2. LLM consolidation (opt-in): a forked agent reviews all agent-created
//     skills, identifies prefix clusters, and merges overlapping skills into
//     class-level umbrellas.
//
// Only skills marked created_by="agent" (created by the background review fork)
// are eligible for curation. User-authored and foreground-created skills are
// off-limits. Pinned skills are exempt from all auto-transitions. The curator
// never deletes — the maximum destructive action is archival.
package curator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/logx"
	"github.com/madkoding/motita/internal/procedures"
	"github.com/madkoding/motita/internal/review"
	"github.com/madkoding/motita/internal/usage"
)

// Curator runs the periodic maintenance pass.
type Curator struct {
	cfg         config.Curator
	procs       *procedures.Store
	engine      *llm.Client // for the LLM consolidation pass (may be nil)
	log         *logx.Logger
	now         func() time.Time
	mu          sync.Mutex
	lastRun     time.Time
	buildRunner review.RunnerBuilder
}

// New creates a curator. The engine is used only for the opt-in LLM
// consolidation pass; the deterministic pass needs no LLM. buildRunner is the
// factory for the consolidation fork's SkillRunner (same as the review fork's).
func New(
	cfg config.Curator, procs *procedures.Store, engine *llm.Client, log *logx.Logger, buildRunner review.RunnerBuilder,
) *Curator {
	return &Curator{
		cfg:         cfg,
		procs:       procs,
		engine:      engine,
		log:         log,
		now:         time.Now,
		buildRunner: buildRunner,
	}
}

// MaybeRun triggers a curation pass if enough time has passed since the last
// run. Called on session start (like Hermes CLI). The deterministic pass is
// cheap (no LLM); the LLM consolidation only runs if cfg.Consolidate is true.
func (c *Curator) MaybeRun(ctx context.Context) error {
	c.mu.Lock()
	if !c.cfg.Enabled {
		c.mu.Unlock()
		return nil
	}
	// The in-memory time only knows about passes THIS process ran. The state file is what
	// carries the schedule across restarts (and across a `motita curator run` from another
	// process), so the later of the two is the last run. Without it, interval_hours would
	// mean "once per process", and every new session would pay for a pass.
	if persisted := c.persistedLastRun(); persisted.After(c.lastRun) {
		c.lastRun = persisted
	}
	if c.now().Sub(c.lastRun) < time.Duration(c.cfg.IntervalHours)*time.Hour {
		c.mu.Unlock()
		return nil
	}
	c.lastRun = c.now()
	c.mu.Unlock()

	return c.Run(ctx)
}

// RunOptions are the knobs of one maintenance run.
type RunOptions struct {
	// Consolidate forces the LLM pass even when the configuration leaves it off.
	Consolidate bool
	// DryRun reports what a pass would do and changes NOTHING at all.
	DryRun bool
}

// RunWith runs one pass with options.
//
// Run is RunWith with the zero value, so a caller that already used Run keeps exactly the
// behaviour it had: the switches are additive.
func (c *Curator) RunWith(ctx context.Context, opts RunOptions) (*PassReport, error) {
	if opts.DryRun {
		// A preview does not consolidate either: the consolidation pass writes to the
		// library through a model, and "change nothing" has to mean nothing.
		return c.Preview()
	}

	report, err := c.deterministicPass()
	if err != nil {
		return report, err
	}
	if c.log != nil {
		c.log.Info("curator deterministic pass", "stale", report.Stale, "archived", report.Archived)
	}

	switch {
	case opts.Consolidate && c.engine == nil:
		// Asked for and impossible: reported rather than skipped, because a silent skip
		// reads as "the consolidation ran and found nothing to merge".
		return report, fmt.Errorf("consolidation was asked for and no engine is configured for it")
	case c.cfg.Consolidate || opts.Consolidate:
		if err := c.consolidationPass(ctx); err != nil {
			if c.log != nil {
				c.log.Warn("curator consolidation failed", "error", err)
			}
		}
	default:
		// Consolidation is off and was not asked for: the deterministic pass is the whole run.
	}

	return report, c.saveState(report)
}

// Run executes one curation pass: deterministic transitions, then optional LLM
// consolidation. It is RunWith with the zero value.
func (c *Curator) Run(ctx context.Context) error {
	_, err := c.RunWith(ctx, RunOptions{})
	return err
}

// PassReport summarises one deterministic pass.
type PassReport struct {
	Stale    int
	Archived int
	RunAt    time.Time
}

// action is one transition the deterministic pass decided on.
//
// The decision is separate from the ACT, and that separation is the whole reason a dry run
// is trustworthy: a preview that reasoned on its own would eventually disagree with what the
// real pass does, which is the one thing a preview exists to prevent.
type action struct {
	name    string
	archive bool // false means "mark stale"
}

// decide returns the transitions the pass would take, in a stable order so a report and a
// preview are comparable.
//
// It reads and does not write. Every rule of the deterministic pass lives here:
//
//   - only created_by="agent" skills, because a person's own work is not the background's
//     to tidy;
//   - pinned skills are exempt, at ANY age;
//   - a skill that was never used gets stale_after_days of grace before it is judged at all;
//   - "idle" is measured from the last USE or the last PATCH, whichever is later, because a
//     procedure somebody just corrected was touched.
func (c *Curator) decide() []action {
	if c.procs.Usage == nil {
		return nil
	}
	entries := c.procs.Usage.All()
	staleAfter := time.Duration(c.cfg.StaleAfterDays) * 24 * time.Hour
	archiveAfter := time.Duration(c.cfg.ArchiveAfterDays) * 24 * time.Hour

	var out []action
	for name, entry := range entries {
		if !c.judged(entry, staleAfter) {
			continue
		}
		idle := c.now().Sub(lastActivity(entry))

		switch {
		case idle >= archiveAfter && entry.State != usage.StateArchived:
			out = append(out, action{name: name, archive: true})
		case idle >= staleAfter && entry.State == usage.StateActive:
			out = append(out, action{name: name})
		default:
			// Not idle long enough, or already in the state its idleness calls for.
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// judged reports whether the deterministic pass may age a skill at all.
func (c *Curator) judged(entry usage.Entry, staleAfter time.Duration) bool {
	// Only the agent's own skills. A skill the user turned off is not the curator's to age
	// either: "Disabled" is a decision about USING it, and archiving it would turn that
	// decision into a disappearance from the list the user asked to keep it in. Pinned skills
	// are exempt at any age.
	if entry.CreatedBy != usage.ByAgent || entry.Disabled || entry.Pinned {
		return false
	}
	// Never archive a never-used skill younger than stale_after_days.
	age := c.now().Sub(entry.CreatedAt)
	return entry.UseCount != 0 || age >= staleAfter
}

// lastActivity is when a skill was last touched: its last use or its last patch, whichever is
// later, and its creation when it has neither.
func lastActivity(entry usage.Entry) time.Time {
	last := entry.LastUsedAt
	if entry.LastPatchedAt.After(last) {
		last = entry.LastPatchedAt
	}
	if last.IsZero() {
		last = entry.CreatedAt
	}
	return last
}

// apply performs the actions and counts them.
//
// It is the only writer, so it is also where "no telemetry" is handled: a curator with no
// ledger has nothing to decide on and nothing to persist, and every caller gets the same
// answer instead of each of them guarding.
func (c *Curator) apply(actions []action) (*PassReport, error) {
	if c.procs.Usage == nil {
		return &PassReport{RunAt: c.now()}, nil
	}
	report := &PassReport{RunAt: c.now()}
	for _, a := range actions {
		if a.archive {
			if err := c.archiveSkill(a.name); err != nil {
				if c.log != nil {
					c.log.Warn("failed to archive skill", "skill", a.name, "error", err)
				}
				continue
			}
			report.Archived++
			continue
		}
		c.procs.Usage.SetState(a.name, usage.StateStale)
		report.Stale++
	}
	if err := c.procs.Usage.Save(); err != nil {
		return report, err
	}
	return report, nil
}

// Preview reports what a pass would do, and touches nothing.
//
// It is the only honest answer to "what is this about to do to my library", and it is a
// DRY RUN: the decision comes from decide, the same function the real pass uses.
func (c *Curator) Preview() (*PassReport, error) {
	report := &PassReport{RunAt: c.now()}
	for _, a := range c.decide() {
		if a.archive {
			report.Archived++
			continue
		}
		report.Stale++
	}
	return report, nil
}

func (c *Curator) deterministicPass() (*PassReport, error) {
	return c.apply(c.decide())
}

func (c *Curator) archiveSkill(name string) error {
	if err := c.procs.Library.Archive(name); err != nil {
		return err
	}
	c.procs.Usage.SetState(name, usage.StateArchived)
	if c.log != nil {
		c.log.Info("skill archived", "skill", name)
	}
	return nil
}

// Restore moves an archived skill back to the active directory.
func (c *Curator) Restore(name string) error {
	if err := c.procs.Library.Restore(name); err != nil {
		return err
	}
	c.procs.Usage.SetState(name, usage.StateActive)
	return c.procs.Usage.Save()
}

// Pin marks a skill as exempt from all auto-transitions.
func (c *Curator) Pin(name string) error {
	if c.procs.Usage == nil {
		return fmt.Errorf("no usage ledger configured")
	}
	c.procs.Usage.SetPinned(name, true)
	return c.procs.Usage.Save()
}

// Unpin removes the pin.
func (c *Curator) Unpin(name string) error {
	if c.procs.Usage == nil {
		return fmt.Errorf("no usage ledger configured")
	}
	c.procs.Usage.SetPinned(name, false)
	return c.procs.Usage.Save()
}

// ListArchived returns the names of skills in .archive/.
func (c *Curator) ListArchived() ([]string, error) { return c.procs.Library.Archived() }

// Status returns a human-readable summary for the CLI.
func (c *Curator) Status() string {
	var b strings.Builder
	fmt.Fprintf(&b, "curator: %s\n", enabledLabel(c.cfg.Enabled))
	fmt.Fprintf(&b, "  interval:       every %dh\n", c.cfg.IntervalHours)
	fmt.Fprintf(&b, "  stale after:    %dd unused\n", c.cfg.StaleAfterDays)
	fmt.Fprintf(&b, "  archive after:  %dd unused\n", c.cfg.ArchiveAfterDays)
	fmt.Fprintf(&b, "  consolidate:    %s\n", boolLabel(c.cfg.Consolidate, "on", "off (prune-only)"))
	if c.procs.Usage != nil {
		entries := c.procs.Usage.All()
		managed, active, stale, archived := 0, 0, 0, 0
		for _, e := range entries {
			if e.CreatedBy == usage.ByAgent {
				managed++
				switch e.State {
				case usage.StateActive:
					active++
				case usage.StateStale:
					stale++
				case usage.StateArchived:
					archived++
				default:
					// Any other state is counted in the total only.
				}
			}
		}
		fmt.Fprintf(&b, "\ncurator-managed skills: %d total (agent-created=%d)\n", managed, managed)
		fmt.Fprintf(&b, "  active     %d\n", active)
		fmt.Fprintf(&b, "  stale      %d\n", stale)
		fmt.Fprintf(&b, "  archived   %d\n", archived)
	}
	// `motita curator status` runs in a fresh process, so the state file is the only place
	// that knows about a pass an earlier process ran.
	c.mu.Lock()
	last := c.lastRun
	c.mu.Unlock()
	if persisted := c.persistedLastRun(); persisted.After(last) {
		last = persisted
	}
	if !last.IsZero() {
		fmt.Fprintf(&b, "\nlast run: %s\n", last.Format("2006-01-02 15:04"))
	}
	return b.String()
}

// jsonMarshalIndent is the one call to json.MarshalIndent in this package, held in a variable
// so that a test can make it fail. The state it encodes is always JSON-safe (time.Time, int,
// string), so the error is unreachable in a correct build — the same shape internal/usage
// documents for the same reason.
var jsonMarshalIndent = func(v any, prefix, indent string) ([]byte, error) {
	return json.MarshalIndent(v, prefix, indent)
}

func (c *Curator) saveState(report *PassReport) error {
	summary := fmt.Sprintf("auto: %d stale, %d archived; llm: %s",
		report.Stale, report.Archived, boolLabel(c.cfg.Consolidate, "ran", "skipped"))
	state := curatorState{
		LastRunAt:   report.RunAt,
		RunCount:    c.runCount(),
		LastSummary: summary,
	}
	if c.cfg.StateFile == "" {
		return nil
	}
	data, err := jsonMarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.cfg.StateFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(c.cfg.StateFile, data, 0o600)
}

// persistedLastRun reads last_run_at from the state file. Every failure (no state file
// configured, a missing, unreadable or corrupt file) reads as "never ran": the state is a
// convenience, and the worst a lost state can cost is one pass that runs early. A time in the
// future (a clock that went backwards, a file copied from another machine) is ignored for the
// same reason: trusting it would postpone every pass until the clock caught up.
func (c *Curator) persistedLastRun() time.Time {
	if c.cfg.StateFile == "" {
		return time.Time{}
	}
	data, err := os.ReadFile(c.cfg.StateFile)
	if err != nil {
		return time.Time{}
	}
	var state curatorState
	if err := json.Unmarshal(data, &state); err != nil {
		return time.Time{}
	}
	if state.LastRunAt.After(c.now()) {
		return time.Time{}
	}
	return state.LastRunAt
}

func (c *Curator) runCount() int {
	// Not tracked precisely; this is a best-effort counter.
	return 0
}

type curatorState struct {
	LastRunAt   time.Time `json:"last_run_at"`
	RunCount    int       `json:"run_count"`
	LastSummary string    `json:"last_run_summary"`
}

func (c *Curator) consolidationPass(ctx context.Context) error {
	if c.engine == nil {
		return fmt.Errorf("no engine configured for LLM consolidation")
	}
	if c.buildRunner == nil {
		return fmt.Errorf("no runner builder configured for LLM consolidation")
	}
	runner := c.buildRunner(c.engine, c.procs, curatorSystemPrompt, 16)

	candidates := c.buildCandidateList()
	result, err := runner.Run(ctx, candidates)
	if err != nil {
		return err
	}
	if c.log != nil {
		preview := result
		if len(preview) > 300 {
			preview = preview[:300] + "…"
		}
		c.log.Info("curator consolidation complete", "result", preview)
	}
	return c.procs.Usage.Save()
}

// buildCandidateList is what the consolidation reads: the documents it may work on. A pinned or
// disabled one, and one the background did not write, is left out, as the deterministic pass leaves
// it alone; save_skill refuses to write over them too (see plan.Planner).
func (c *Curator) buildCandidateList() string {
	entries := c.procs.Usage.All()
	var b strings.Builder
	b.WriteString("## CANDIDATE SKILLS\n\n")
	all, _ := c.procs.Library.List()
	for _, s := range all {
		e := entries[s.Name]
		if e.CreatedBy != usage.ByAgent || e.Pinned || e.Disabled {
			continue
		}
		fmt.Fprintf(&b, "### %s\n", s.Name)
		fmt.Fprintf(&b, "Title: %s\n", s.Title)
		fmt.Fprintf(&b, "Summary: %s\n", s.Summary)
		fmt.Fprintf(&b, "UseCount: %d, PatchCount: %d, State: %s\n",
			e.UseCount, e.PatchCount, e.State)
		fmt.Fprintf(&b, "LastUsed: %s, Created: %s\n\n",
			e.LastUsedAt.Format("2006-01-02"), e.CreatedAt.Format("2006-01-02"))
	}
	b.WriteString(curatorInstruction)
	return b.String()
}

const curatorSystemPrompt = `You are the skill CURATOR of an autonomous agent. This is an
UMBRELLA-BUILDING consolidation pass, not a passive audit. You have four tools:
list_skills, search_skills, read_skill, and save_skill. You have NO filesystem
access and NO command execution.

## Goal

The skill collection should be a LIBRARY OF CLASS-LEVEL INSTRUCTIONS. A
collection of hundreds of narrow skills where each captures one session's
specific bug is a FAILURE. One broad umbrella skill with labeled subsections
beats five narrow siblings for discoverability.

## Hard rules

1. Work ONLY on the skills in the candidate list. Any other skill you find with
   list_skills or search_skills was written, pinned or turned off by a person:
   you may read it, and save_skill refuses to write over it.
2. You cannot delete, rename or archive a skill, so do not try, and do not empty
   one with save_skill. Leave a skill you absorbed as it is: the maintenance
   pass archives it on its own when nobody uses it.
3. DO NOT use usage counters as a reason to skip consolidation. Judge overlap
   on CONTENT, not on use_count.

## How to work

1. Scan the candidate list. Identify PREFIX CLUSTERS (skills sharing a domain
   keyword).
2. For each cluster with 2+ members, ask: "Would a maintainer write this as N
   separate skills, or as one skill with N labeled subsections?" When the
   answer is the latter, MERGE. A cluster an umbrella already covers needs
   nothing.
3. Three ways to consolidate, all of them a save_skill:
   a. MERGE INTO EXISTING UMBRELLA — patch it to add sections for each sibling.
   b. CREATE A NEW UMBRELLA — no member is broad enough.
   c. FOLD — narrow-but-valuable depth goes into the umbrella's body.
4. When merging: DISTILL, do not copy. Absorbed content becomes rules. The same
   lesson stated twice becomes one rule. Drop incident narration.

## Read-before-write (ENFORCED)

Before patching an existing skill, call read_skill on it FIRST.`

const curatorInstruction = `
## YOUR TASK

Process every obvious cluster of the list above: write or extend one umbrella for each. If no
skills overlap, change nothing and say so. Write a summary of what you consolidated: each
umbrella, and the skills it now covers.`

func enabledLabel(b bool) string {
	if b {
		return "ENABLED"
	}
	return "DISABLED"
}

func boolLabel(b bool, on, off string) string {
	if b {
		return on
	}
	return off
}
