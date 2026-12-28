// The shapes the web interface reads from the gateway and keeps in its own state.
import type { TaskReport } from "./Report";
import type { PRWatch, ToastType } from "./prApi";
import type { SuggestionAnswers } from "./proposals";
import type { AskItem, QuestionAnswers } from "./questions";
import type { SelfHosted } from "./GitConnect";
import type { TurnTimings } from "./TurnTimings";

export interface Message {
  id: number;
  role: "user" | "agent" | "activity";
  text: string;
  kind?: string;
  // changes is what the run changed: pictures first, files as a summary.
  changes?: ChangeReport;
  // report is the answer as structure, when the run produced one: drawn as a card.
  report?: TaskReport;
  // artifacts are the files this run saved for the person, offered under the answer.
  artifacts?: { name: string; type: string; size: number }[];
  // timings is how the turn that ended in this answer divided its time.
  timings?: TurnTimings;
  // turn, on a message of the user's, is the checkpoint that input became: the number the
  // gateway knows it by. It is unset until the gateway has said which one it is. On an answer it
  // is the turn that answer ended.
  turn?: number;
  // shown, on a message of the user's, is what is drawn instead of the text sent: the turn that
  // applies accepted suggestions reads "Applying suggestions", not the prompt it carries.
  shown?: string;
  // answers, on an answer with suggestions, is how they were answered.
  answers?: SuggestionAnswers;
  // questions, on an answer, are what the agent asked before doing anything: drawn as a card to
  // answer. origin is the request they are about, sent again with the answers.
  questions?: AskItem[];
  origin?: string;
  // questionAnswers, on an answer with questions, is how they were answered.
  questionAnswers?: QuestionAnswers;
  // draft marks the answer while it is being written: it grows with each snapshot and becomes the
  // answer itself, the same message, when the run ends. A draft is not read aloud.
  draft?: boolean;
}

export interface ChangeReport {
  files?: { path: string; status: string; added: number; deleted: number }[];
  previews?: { name: string; url: string }[];
}

export interface PendingApproval {
  id: string;
  question?: string;
  reason?: string;
  command?: string;
}

export interface SessionInfo {
  id: string;
  title: string;
  project_id?: string;
  // parent_id is the project's main session when this one is a thread of it.
  parent_id?: string;
  branch?: string;
  /** The project's main branch the session's work is compared with and proposed into. */
  base_branch?: string;
  mergeable?: boolean;
  pr_ready?: boolean;
  merged?: boolean;
  merged_sha?: string;
  // worktree_released marks a merged session whose own checkout was given back after the merge.
  worktree_released?: boolean;
  continuable?: boolean;
  changes?: number;
  worktree?: string;
  // pr_watch is what the gateway is doing about the session's pull request: following its CI,
  // fixing it, or done. It is what the pull request toasts are drawn from.
  pr_watch?: PRWatch;
  // auto_approve is set while the user has allowed every command in this session.
  auto_approve?: boolean;
  created: string;
  last_used: string;
  running: boolean;
  // rev moves when a turn starts or ends in the session, from this page or any other. Older
  // gateways do not send it.
  rev?: number;
  // agents_running counts the background agents the session's run started that are still
  // working. Older gateways do not send it.
  agents_running?: number;
  // model_unserved: the session's model is the local one and its server is not running.
  model_unserved?: boolean;
  // queued counts the messages waiting behind the run in flight.
  queued?: number;
  // awaiting_approval is set while the run is blocked on a question about a command.
  awaiting_approval?: boolean;
  // provider and model are what this session's next turn runs with: each session keeps its own.
  // Older gateways do not send them.
  provider?: string;
  model?: string;
}

// AgentInfo is one agent of a run, as the gateway reports it (agent.AgentInfo). The row with no
// parent is the main agent; the others are background agents it started.
export interface AgentTokens {
  input: number;
  output: number;
  cache_read?: number;
  cache_write?: number;
}

export interface AgentInfo {
  id: string;
  parent?: string;
  purpose: string;
  state: string; // running | passed | failed | cancelled
  started: string;
  finished?: string;
  elapsed_ms: number;
  tokens: AgentTokens;
  calls: number;
  round?: number;
  activity?: string;
  branch?: string;
  summary?: string;
  // The ultracode reviews of the run's change, on the main agent's row.
  reviews?: AgentReview[];
}

// AgentReview is one review of a run's change (agent.ReviewInfo). missing are the reviewers that did
// not finish: with any there, one that found nothing is not a clean one.
export interface AgentReview {
  round: number;
  done: boolean;
  reviewers: number;
  missing?: string[];
  edited?: boolean;
  findings?: ReviewFinding[];
}

// ReviewFinding is one problem a review found, and what became of it (see AgentReviews.tsx).
export interface ReviewFinding {
  title: string;
  file?: string;
  severity?: string;
  detail?: string;
  found_by?: string[];
  outcome: string;
  why?: string;
  unchecked?: boolean;
}

// NestedRepo is a git repository found inside a project's folder, by its path in it.
export interface NestedRepo {
  path: string;
  branch?: string;
  main_branch?: string;
  changes?: number;
}

// RepoStatus is what the git panel of a repository inside a project's folder shows.
export interface RepoStatus {
  path: string;
  branch: string;
  main_branch?: string;
  changes: { path: string; kind: string }[];
  log: { sha: string; subject: string }[];
  ahead: number;
  behind: number;
  unpublished: number;
  merged: string[];
}

// RemoteChange is news on origin for one repository of a project (repo is empty for its own).
export interface RemoteChange {
  repo?: string;
  branch: string;
  behind: number;
  ahead?: number;
  commit: string;
  latest?: string[];
}

export interface ProjectInfo {
  id: string;
  title: string;
  description?: string;
  dir: string;
  git_url?: string;
  branch?: string;
  // main_branch is the branch the project goes back to when it has no sessions.
  main_branch?: string;
  // main_warning is why the last background update of the main branch (a session opened or
  // closed) could not be done; absent when it worked.
  main_warning?: string;
  // remote_changes is what origin has that the project's branches do not, as of the gateway's last
  // look; absent when it is up to date.
  remote_changes?: RemoteChange[];
  // tests_lost is how far the project's tests fell below the most it has had, as of the gateway's
  // last look; absent when they did not.
  tests_lost?: { was: number; now: number };
  // no_gate marks a folder that declares no gate for the anchor to run: its sessions finish
  // unverified.
  no_gate?: boolean;
  // nested_repos are the git repositories inside the folder of a project that is not one itself.
  nested_repos?: NestedRepo[];
  // merge_method is how its pull requests are merged from here: merge, squash or rebase.
  merge_method?: string;
  // pr_max_fixes is how many times the agent is sent to fix a failing CI (0: the default).
  pr_max_fixes?: number;
  // auto_merge merges a pull request by itself once its CI passes.
  auto_merge?: boolean;
  // auto_update_pr brings a pull request up to date by itself when its base branch moved on.
  auto_update_pr?: boolean;
  // auto_continue opens a new session from the updated branch when a pull request is merged.
  auto_continue?: boolean;
  changes?: number;
  created: string;
  // missing_deps are the dependency folders its repositories need and do not have (vendor/,
  // node_modules/): sessions cannot run the project's tests until they are installed.
  missing_deps?: MissingDep[];
}

// MissingDep is one dependency folder a manifest asks for and the project lacks.
export interface MissingDep {
  // path is the folder that holds the manifest, relative to the project: "." for its root.
  path: string;
  manager: string;
  dir: string;
  // command installs it, from path.
  command: string;
}

export interface ConfigView {
  provider: string;
  model: string;
  reasoning: string;
  reasoning_enabled: boolean;
  api_key_present: boolean;
  // Whether the session works with ultracode. Missing from a gateway older than the setting.
  ultracode?: boolean;
  // Set only on the answer to a model change: "history" when the conversation so far was written
  // with another model, "running" when the turn in flight finishes with the old one.
  warnings?: string[];
  previous_model?: string;
}

export interface ProviderInfo {
  id: string;
  name: string;
  models: string[];
  fetch_models: boolean;
  key_present: boolean;
  is_current: boolean;
}

export interface ScheduledTask {
  id: string;
  title: string;
  task: string;
  kind: string;
  session_id: string;
  every: string;
  enabled: boolean;
  created: string;
  last_run?: string;
  last_outcome?: string;
  run_count: number;
  next_run: string;
}

// SkillInfo is one skill as /v1/skills publishes it: the index fields plus the lifecycle
// telemetry the curator keeps about it. There is no body here on purpose — the index stays
// cheap to fetch, and the body arrives when the user opens one document.
export interface SkillInfo {
  name: string;
  title: string;
  summary: string;
  path: string;
  created_by?: "agent" | "foreground";
  state?: "active" | "stale" | "archived";
  pinned?: boolean;
  disabled?: boolean;
  use_count: number;
  view_count: number;
  patch_count: number;
  last_used_at?: string;
}

// UpdateInfo is what /v1/update/check returns.
export interface UpdateInfo {
  current_version: string;
  latest_version: string;
  update_available: boolean;
  release_url?: string;
  release_name?: string;
  published_at?: string;
  error?: string;
}

// UpgradeProgressEvent is one SSE event from /v1/update/run.
export interface UpgradeProgressEvent {
  stage: string;
  percent?: number;
  message?: string;
  version?: string;
}

// StepView is one thing the agent did during a turn, as the gateway keeps it. Steps are the
// history of the work: they stay under the input that caused them, and survive a restart.
// A thought is a step too, but it is shown in the thinking drawer and not in the chat.
export interface StepView {
  kind: string;
  text: string;
  // exit is a command's result once it has finished: null while it runs.
  exit?: number | null;
  out?: string;
  // label is what a command was for, in plain words: the conversation shows it in place of the
  // command, which stays in the terminal drawer.
  label?: string;
  // key tells the steps of a trail apart when they are drawn. It is given once, when the step
  // is received, so it never changes while the trail is on screen.
  key?: number;
}

// CheckpointInfo is what the client needs to know about a checkpoint besides its steps.
export interface CheckpointInfo {
  // files: the checkpoint kept the state of the files, so they can be restored too.
  files: boolean;
}

// ShellEntry is one command the agent ran, with everything it printed. The conversation
// only shows that the command ran and whether it worked; the full input and output live
// in the terminal drawer, as a history.
export interface ShellEntry {
  id: number;
  cmd: string;
  exit: number | null;
  out: string;
}

// Toast is the notification at the bottom of the screen.
// `detail` is the second line a user reads — the human explanation.
// `technical` is the raw error text, shown small and collapsed behind a
// "Details" toggle: it names the file that conflicted, which is the one thing
// a user needs in order to act, without putting git's own words in their face.
// `update` marks the "new version" toast: it is clickable and stays longer. It is a flag and not
// a test on the text, because the text is translated.
export interface Toast {
  message: string;
  type: ToastType;
  detail?: string;
  technical?: string;
  update?: boolean;
}

// SetToast shows a toast, or takes it down with null.
export type SetToast = (
  t: Toast | null | ((prev: Toast | null) => Toast | null),
) => void;

// SetStatus drives the header pill; `bad` also announces the failure in a toast.
export type SetStatus = (text: string, bad?: boolean) => void;

// RowTarget is the session or project a row menu or a long press is about.
export interface RowTarget {
  type: "session" | "project";
  id: string;
  title: string;
}

// ContextMenuAt is the long-press menu: what it is about and where the finger was.
export interface ContextMenuAt extends RowTarget {
  x: number;
  y: number;
}

// ConfirmTarget is what the delete confirmation is about.
export interface ConfirmTarget {
  type: "session" | "project" | "skill";
  id: string;
  title: string;
}

// FileChange is one uncommitted change a deletion would discard.
export interface FileChange {
  path: string;
  kind: string;
  from?: string;
}

// DeletionPreview is what the gateway says a deletion would discard.
export interface DeletionPreview {
  worktree?: string;
  branch?: string;
  changes: FileChange[];
  sessions?: { id: string; title: string; changes: FileChange[] }[];
  count: number;
  inspection_failed?: boolean;
  folder?: string;
  folder_changes?: FileChange[];
  folder_protected?: string;
  error?: string;
}

// EditProjectDraft is what the edit-project dialog holds while it is open.
export interface EditProjectDraft {
  id: string;
  title: string;
  description: string;
  // git says the project's folder is a git repository: only then it has branches and pull requests
  // to set. A plain folder has none.
  git: boolean;
  main: string;
  branches: string[];
  current: string;
  mergeMethod: string;
  prMaxFixes: number;
  autoMerge: boolean;
  autoUpdatePR: boolean;
  autoContinue: boolean;
  // The folder the project is anchored to, and the one picked to move it to ("" keeps it).
  dir: string;
  path: string;
}

// GitConnectRequest opens the git host connect modal.
export interface GitConnectRequest {
  service?: string;
  selfHosted?: SelfHosted;
  // What was waiting for the login, done once the host is connected.
  then?: () => void;
}

// ArtifactItem is one file of the artifact list.
export interface ArtifactItem {
  name: string;
  size: number;
  type: string;
  modified: string;
  pinned?: boolean;
  expires_at?: string;
}

// ArtifactView is the file being looked at: `body` is the text of a text file, `url` a blob for an
// image or a PDF.
export interface ArtifactView {
  name: string;
  type: string;
  body?: string;
  url?: string;
}

export type ArtifactScope = "session" | "project";

// SlashCommand is one command the composer offers after a slash.
export interface SlashCommand {
  name: string;
  aliases: string[];
  help: string;
  arg: string;
  group: string;
}

// ActiveTag is a slash command the composer shows as a pill above the text. `key` is given when
// the tag is added, so removing one tag never renames the others.
export interface ActiveTag {
  name: string;
  group: string;
  key: number;
}

export type UrlMode = "push" | "replace" | "none";
