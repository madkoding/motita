// A project in the sidebar: a collapsible container with its sessions nested inside. The header
// toggles the session list; its action buttons are separate so they do not toggle on touch.
import { useCallback, useRef } from "preact/hooks";
import { memo } from "preact/compat";
import { t, tf } from "./i18n";
import { choose } from "./choose";
import { useApp, useAppValue } from "./appStore";
import { groupThreads } from "./threads";
import { useLongPress } from "./domHooks";
import { projectTooltip } from "./appFormat";
import { NewSessionButton } from "./NewSessionButton";
import { DeleteItem, RowMenu, SessionRow } from "./SessionRow";
import { IconDots, IconEdit, IconFolder, IconRefresh } from "./icons";
import type { ProjectInfo } from "./appTypes";
import { EDIT_PROJECT } from "./appConst";
import { NestedRepos } from "./NestedRepos";
import { ProjectPullRequests } from "./ProjectPullRequests";

const ITEM_PLAIN =
  "row-menu-item w-full flex items-center gap-2 px-3 py-2 text-sm text-[#e8e8ea] hover:bg-white/5";

// ProjectMenu is the "⋯" menu of a project.
function ProjectMenu({ p }: { p: ProjectInfo }) {
  const { menus, projects } = useApp();
  return (
    <RowMenu>
      <button
        class={ITEM_PLAIN}
        data-testid="edit-project"
        onClick={(e) => {
          e.stopPropagation();
          void projects.openEditProject(p);
          menus.closeRowMenu();
        }}
      >
        <IconEdit size={14} class="flex-none" />
        {t(EDIT_PROJECT)}
      </button>
      {p.main_branch && (
        <button
          class={ITEM_PLAIN}
          data-testid="refresh-main"
          onClick={(e) => {
            e.stopPropagation();
            void projects.refreshProjectMain(p.id);
            menus.closeRowMenu();
          }}
        >
          <IconRefresh size={14} class="flex-none" />
          {t("Update main branch")}
        </button>
      )}
      {p.main_branch && !!p.branch && p.branch !== p.main_branch && (
        <button
          class={ITEM_PLAIN}
          data-testid="return-main"
          title={t(
            "Checks the project's folder out on its main branch; uncommitted changes come along when git can carry them.",
          )}
          onClick={(e) => {
            e.stopPropagation();
            void projects.returnProjectMain(p.id);
            menus.closeRowMenu();
          }}
        >
          <IconRefresh size={14} class="flex-none" />
          {t("Return to main branch")}
        </button>
      )}
      {p.tests_lost && (
        <button
          class={ITEM_PLAIN}
          data-testid="accept-tests"
          title={t(
            "Takes today's number of tests as the one to measure from; use it when deleting them was on purpose.",
          )}
          onClick={(e) => {
            e.stopPropagation();
            void projects.acceptTests(p.id);
            menus.closeRowMenu();
          }}
        >
          <IconRefresh size={14} class="flex-none" />
          {t("Accept the lower test count")}
        </button>
      )}
      <DeleteItem type="project" id={p.id} title={p.title} />
    </RowMenu>
  );
}

// StaleFact says the project's main branch could not be brought up to date when a session opened or
// closed (offline, diverged, uncommitted work); the reason is its title.
function StaleFact({ p }: { p: ProjectInfo }) {
  if (!p.main_warning) {
    return null;
  }
  return (
    <span
      class="inline-flex items-center gap-1 flex-none px-1 py-px rounded-sm bg-[#f0a040]/10"
      title={tf("Main branch not updated: {reason}", {
        reason: p.main_warning,
      })}
      data-testid="project-stale"
    >
      <span class="text-[#f0a040] uppercase tracking-wide text-[9px]">
        {t("outdated")}
      </span>
    </span>
  );
}

// RemoteFact says origin has commits the project does not: a "new" tag whose title says how many
// and what to do. Nothing is updated by itself; the menu's "Update main branch" brings them in.
function RemoteFact({ p }: { p: ProjectInfo }) {
  const news = p.remote_changes ?? [];
  if (news.length === 0) {
    return null;
  }
  const total = news.reduce((sum, c) => sum + c.behind, 0);
  const latest = news.flatMap((c) => c.latest ?? []).join("; ");
  return (
    <span
      class="inline-flex items-center gap-1 flex-none px-1 py-px rounded-sm bg-accent/10"
      title={tf(
        "{count} new commit(s) on origin: {latest}. Choose “Update main branch” in the menu to bring them in, or review them first.",
        { count: String(total), latest },
      )}
      data-testid="project-remote"
    >
      <span class="text-accent uppercase tracking-wide text-[9px]">
        {tf("{count} new", { count: String(total) })}
      </span>
    </span>
  );
}

// GateFacts warns about the two ways a project's checks stop proving anything: its folder declares
// no gate (sessions finish unverified), and its tests were deleted since the last look (a gate over
// no tests passes).
function GateFacts({ p }: { p: ProjectInfo }) {
  const lost = p.tests_lost;
  return (
    <>
      {p.no_gate && (
        <span
          class="inline-flex items-center gap-1 flex-none px-1 py-px rounded-sm bg-[#f0a040]/10"
          title={t(
            "This project declares no gate (a Makefile with check or test, go.mod, package.json, Cargo.toml, pyproject.toml or .motita/anchor), so its sessions finish unverified. Add one, or write the commands to run in .motita/anchor.",
          )}
          data-testid="project-no-gate"
        >
          <span class="text-[#f0a040] uppercase tracking-wide text-[9px]">
            {t("no gate")}
          </span>
        </span>
      )}
      {lost && (
        <span
          class="inline-flex items-center gap-1 flex-none px-1 py-px rounded-sm bg-[#f0a040]/10"
          title={tf(
            "The project had {was} tests and now has {now}. A gate over fewer tests proves less; look at what was deleted, or choose “Accept the lower test count” in the menu.",
            { was: String(lost.was), now: String(lost.now) },
          )}
          data-testid="project-tests-lost"
        >
          <span class="text-[#f0a040] uppercase tracking-wide text-[9px]">
            {tf("−{count} tests", { count: String(lost.was - lost.now) })}
          </span>
        </span>
      )}
    </>
  );
}

// ProjectActions is the header's "+" and "⋯" buttons. They stop the click, so they do not toggle.
function ProjectActions({ p }: { p: ProjectInfo }) {
  const { menus, actions } = useApp();
  const { createSession } = actions;
  const open = useAppValue((app) => app.menus.rowMenu?.id === p.id);
  const creating = useAppValue((app) => app.actions.creatingSession === p.id);
  const newSession = useCallback(
    (e: MouseEvent) => {
      e.stopPropagation();
      createSession(p.id);
    },
    [createSession, p.id],
  );
  return (
    <>
      <NewSessionButton
        compact
        loading={creating}
        onClick={newSession}
        title={t("New session in project")}
      />
      <div
        class={`row-actions relative flex-none${choose(open, " row-actions-open", "")}`}
      >
        <button
          class="p-0.5 rounded-sm hover:bg-white/10"
          title={t("More actions")}
          data-row-menu-trigger
          onClick={(e) => {
            e.stopPropagation();
            menus.toggleRowMenu(e.currentTarget as HTMLElement, {
              type: "project",
              id: p.id,
              title: p.title,
            });
          }}
        >
          <IconDots size={14} />
        </button>
        {open && <ProjectMenu p={p} />}
      </div>
    </>
  );
}

// ProjectHeader is the header of a project's container: a click on it folds or unfolds the list.
function ProjectHeader({
  p,
  collapsed,
}: {
  p: ProjectInfo;
  collapsed: boolean;
}) {
  const { lists, menus } = useApp();
  const ref = useRef<HTMLDivElement>(null);
  useLongPress(ref, (x, y) =>
    menus.setContextMenu({ type: "project", id: p.id, title: p.title, x, y }),
  );
  return (
    <div ref={ref} class="project-header group select-none">
      {/* The project's pills sit ON the top border of its box, like the chat's, instead of taking
          a row of the box: the name (with the arrow and the folder) on the left, the actions on
          the right. The bar is out of the flow and lets clicks through between its pills. */}
      <div class="project-bar">
        <div class="project-pill group-toggle">
          {/* The arrow turns to follow the list: it points RIGHT when the sessions are hidden and
              DOWN when they are showing. One path that rotates, not two paths swapped, because a
              swap cannot be animated. The rotation lives in `.project-chevron` - this build
              disables Tailwind's `transform` plugin, so a `rotate-90` utility would emit a
              declaration the browser drops. */}
          <svg
            width="10"
            height="10"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="2.5"
            stroke-linecap="round"
            stroke-linejoin="round"
            class={`project-chevron flex-none text-[#8a8a9a]${choose(collapsed, " is-collapsed", "")}`}
          >
            <polyline points="6 9 12 15 18 9" />
          </svg>
          <IconFolder size={12} class="flex-none text-accent/60" />
          <span class="project-name truncate">{p.title}</span>
          <StaleFact p={p} />
          <RemoteFact p={p} />
          <GateFacts p={p} />
          {/* The pill folds its list: this button covers it. It comes after the title and
              before the actions, so it is painted above the one and under the other whatever
              their styles (see SessionRow). */}
          <button
            type="button"
            class="row-hit"
            aria-label={p.title}
            aria-expanded={!collapsed}
            title={projectTooltip(p)}
            onClick={() => lists.toggleProject(p.id)}
          />
        </div>
        <ProjectActions p={p} />
      </div>
    </div>
  );
}

// ProjectGroupBody is a project and its sessions.
//
// The container does NOT clip. It must not: the "⋯" menu is
// absolutely positioned and overflows the box, so any
// `overflow-hidden` here cuts it off (measured: 21 of its 46 px
// hidden, and worse on the last row). Clipping is not needed for
// the collapse either — the session list is not rendered while
// collapsed, and the list's own padding keeps the inner hover
// backgrounds off the rounded corners. It was purely cosmetic and
// it broke the menu.
function ProjectGroupBody({ p }: { p: ProjectInfo }) {
  const { lists } = useApp();
  const isCollapsed = lists.collapsedProjects.has(p.id);
  const projectSessions = groupThreads(
    lists.sessions.filter((s) => s.project_id === p.id),
  );
  return (
    <div class="mt-3.5 rounded-xl bg-white/2 border border-white/6">
      <ProjectHeader p={p} collapsed={isCollapsed} />
      {/* Session list: always rendered, so its height can
          animate. Unmounting it would make the collapse snap,
          which is exactly what was reported. The wrapper
          collapses to `0fr` and `visibility` takes the rows out
          of the tab order and the hit-testing once it has. */}
      <div
        class={`project-sessions${choose(isCollapsed, " is-collapsed", "")}`}
      >
        <div class="project-sessions-inner">
          <div class="px-1.5 pb-1.5">
            <NestedRepos p={p} />
            <ProjectPullRequests projectId={p.id} />
            {projectSessions.map((s) => (
              <SessionRow key={s.id} s={s} />
            ))}
            {projectSessions.length === 0 && (
              <div class="px-3 py-1.5 text-xs text-[#7a7a8c] italic">
                {t("No sessions yet")}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

// Memoized: the projects are read again on every change of one of them (keepRows), and the ones
// that did not change are left alone.
export const ProjectGroup = memo(ProjectGroupBody);
