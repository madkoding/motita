// Projects: the New project dialog (a name and a folder), the edit dialog, and deleting one.
import { useCallback, useState } from "preact/hooks";
import { t, tf } from "./i18n";
import { beginGitActivity, endGitActivity } from "./gitActivity";
import { choose } from "./choose";
import { folderNameOf } from "./appParse";
import { newProjectDraft } from "./newProjectDraft";
import { useFolderPicker } from "./useFolderPicker";
import { createdToast } from "./projectToast";
import { cloneMessage, connectionFor, type CloneRefusal } from "./cloneErrors";
import type { SessionList } from "./useSessionList";
import type { Api } from "./prApi";
import type {
  EditProjectDraft,
  GitConnectRequest,
  ProjectInfo,
  SetStatus,
  SetToast,
} from "./appTypes";
import {
  CREATE_SESSION_EVENT,
  HTTP_NO_CONTENT,
  JSON_HEADERS,
  NEW_PROJECT_SESSION_DELAY_MS,
  PROJECTS_PATH,
} from "./appConst";

// draftOf is what the edit dialog starts from: the project's own values.
function draftOf(p: ProjectInfo): EditProjectDraft {
  return {
    id: p.id,
    title: p.title,
    description: p.description ?? "",
    git: !!p.main_branch,
    main: p.main_branch ?? "main",
    branches: [p.main_branch || "main"],
    current: p.branch ?? "",
    mergeMethod: p.merge_method ?? "",
    prMaxFixes: p.pr_max_fixes ?? 0,
    autoMerge: p.auto_merge === true,
    autoUpdatePR: p.auto_update_pr === true,
    autoContinue: p.auto_continue === true,
    dir: p.dir,
    path: "",
  };
}

// gitFields are the settings that only a git project has: a plain folder sends none of them.
function gitFields(d: EditProjectDraft) {
  if (!d.git) {
    return {};
  }
  return {
    main_branch: d.main,
    merge_method: d.mergeMethod,
    pr_max_fixes: d.prMaxFixes,
    auto_merge: d.autoMerge,
    auto_update_pr: d.autoUpdatePR,
    auto_continue: d.autoContinue,
  };
}

// withBranches puts what the gateway says about a project's branches into the edit dialog.
function withBranches(
  prev: EditProjectDraft,
  d: { branches?: string[]; main_branch?: string; current?: string },
): EditProjectDraft {
  return {
    ...prev,
    branches: choose(d.branches?.length, d.branches as string[], prev.branches),
    main: d.main_branch || prev.main,
    current: d.current ?? prev.current,
  };
}

// openSessionIn asks the page to open a session in a project that was just created, so the user
// lands in the chat.
function openSessionIn(projectId: string) {
  setTimeout(() => {
    const evt = new CustomEvent(CREATE_SESSION_EVENT, {
      detail: { project_id: projectId },
    });
    window.dispatchEvent(evt);
  }, NEW_PROJECT_SESSION_DELAY_MS);
}

// useEditProject is the edit-project dialog: what is being edited, the branches its selector
// offers, and saving it.
function useEditProject(
  api: Api,
  fetchProjects: () => Promise<unknown>,
  setToast: SetToast,
) {
  const [editProject, setEditProject] = useState<EditProjectDraft | null>(null);
  const [savingProject, setSavingProject] = useState(false);

  // openEditProject opens the edit dialog with the project's own values, and asks the gateway
  // which branches the main-branch selector can offer.
  const openEditProject = useCallback(async (p: ProjectInfo) => {
    setEditProject(draftOf(p));
    try {
      const res = await api(
        PROJECTS_PATH + encodeURIComponent(p.id) + "/branches",
      );
      if (!res.ok) {
        return;
      }
      const d = await res.json();
      setEditProject((prev) => {
        if (prev?.id !== p.id) {
          return prev;
        }
        return withBranches(prev, d);
      });
    } catch {
      /* the selector keeps the branch it already knows */
    }
  }, []);

  // saveEditProject sends what the dialog holds. The gateway puts the project back on its main
  // branch when it has no sessions, so the list is read again afterwards.
  const saveEditProject = useCallback(async () => {
    if (!editProject?.title.trim()) {
      return;
    }
    setSavingProject(true);
    try {
      const res = await api(
        PROJECTS_PATH + encodeURIComponent(editProject.id),
        {
          method: "PATCH",
          headers: JSON_HEADERS,
          body: JSON.stringify({
            title: editProject.title,
            description: editProject.description,
            ...gitFields(editProject),
            path: editProject.path || undefined,
          }),
        },
      );
      if (!res.ok) {
        const err = await res.json().catch(() => ({}));
        setToast({
          message: t("Could not save the project"),
          type: "error",
          detail: err.error,
        });
        return;
      }
      setEditProject(null);
      await fetchProjects();
      setToast({ message: t("Project saved"), type: "success" });
    } catch {
      setToast({ message: t("Could not save the project"), type: "error" });
    } finally {
      setSavingProject(false);
    }
  }, [editProject, fetchProjects]);

  // patchEditProject changes one field of the edit dialog.
  const patchEditProject = useCallback((patch: Partial<EditProjectDraft>) => {
    setEditProject((p) => p && { ...p, ...patch });
  }, []);
  const closeEditProject = useCallback(() => setEditProject(null), []);
  return {
    editProject,
    patchEditProject,
    closeEditProject,
    savingProject,
    openEditProject,
    saveEditProject,
  };
}

interface Deps {
  api: Api;
  lists: SessionList;
  setState: SetStatus;
  setToast: SetToast;
}

export type NewProjectSource = "folder" | "clone";

// useNewProjectForm holds what the New project dialog has been given so far, and empties it.
function useNewProjectForm() {
  const [showNewProject, setShowNewProject] = useState(false);
  const [newProjectTitle, setNewProjectTitle] = useState("");
  const [newProjectDesc, setNewProjectDesc] = useState("");
  const [newProjectDir, setNewProjectDir] = useState("");
  // A folder outside the workspace picked in the folder browser; "" is a folder in the workspace.
  const [newProjectPath, setNewProjectPath] = useState("");
  // The person confirmed that the folder is among the system's own files.
  const [newProjectSure, setNewProjectSure] = useState(false);
  const [creatingProject, setCreatingProject] = useState(false);
  // A project either uses a folder or clones a repository, never both: the dialog shows one.
  const [source, setSource] = useState<NewProjectSource>("folder");
  const [newProjectGitUrl, setNewProjectGitUrl] = useState("");
  // Why the last attempt did not make the project, shown in the dialog.
  const [newProjectError, setNewProjectError] = useState("");

  // setNewProjectSource switches between the two. Cloning has no folder to pick, so the one chosen
  // before is let go and nothing of it is sent.
  const setNewProjectSource = (next: NewProjectSource) => {
    setSource(next);
    if (next === "clone") {
      setNewProjectPath("");
      setNewProjectSure(false);
    }
  };

  // chooseNewProjectPath sets the folder picked and, when no name was typed yet, names the project
  // after it; a name already typed stays.
  const chooseNewProjectPath = (path: string) => {
    setNewProjectPath(path);
    setNewProjectTitle((cur) => choose(cur.trim(), cur, folderNameOf(path)));
  };

  // resetNewProject empties the New project dialog once the project exists.
  const resetNewProject = () => {
    setShowNewProject(false);
    setNewProjectTitle("");
    setNewProjectDesc("");
    setNewProjectDir("");
    setNewProjectPath("");
    setNewProjectSure(false);
    setNewProjectSource("folder");
    setNewProjectGitUrl("");
    setNewProjectError("");
    setCreatingProject(false);
  };

  // openNewProject opens the New project dialog: a project is a plain folder, so it starts empty.
  const openNewProject = () => {
    setShowNewProject(true);
  };
  const closeNewProject = useCallback(() => {
    setShowNewProject(false);
    setNewProjectError("");
  }, []);

  return {
    showNewProject,
    openNewProject,
    closeNewProject,
    newProjectTitle,
    setNewProjectTitle,
    newProjectDesc,
    setNewProjectDesc,
    newProjectDir,
    setNewProjectDir,
    newProjectPath,
    setNewProjectPath,
    chooseNewProjectPath,
    newProjectSure,
    setNewProjectSure,
    creatingProject,
    setCreatingProject,
    newProjectSource: source,
    setNewProjectSource,
    newProjectGitUrl,
    setNewProjectGitUrl,
    newProjectError,
    setNewProjectError,
    resetNewProject,
  };
}

type NewProjectForm = ReturnType<typeof useNewProjectForm>;

// useGitHosts is the git host connect modal, opened from Settings or from a pull request that needs
// a host, and the counter that tells Settings a host was connected.
function useGitHosts(setToast: SetToast) {
  const [gitConnect, setGitConnect] = useState<GitConnectRequest | null>(null);
  const [gitRev, setGitRev] = useState(0);
  const onGitConnected = (_service: string, account: string) => {
    setGitRev((n) => n + 1);
    setToast({
      message: choose(
        account,
        tf("Connected as {user}", { user: account }),
        t("Connected"),
      ),
      type: "success",
    });
    gitConnect?.then?.();
  };
  const closeGitConnect = useCallback(() => setGitConnect(null), []);
  return { gitConnect, setGitConnect, closeGitConnect, onGitConnected, gitRev };
}

// useCreateProject sends the New project dialog to the gateway, and handles its answer.
function useCreateProject(
  api: Api,
  form: NewProjectForm,
  fetchProjects: () => Promise<unknown>,
  setGitConnect: (request: GitConnectRequest) => void,
  setToast: SetToast,
) {
  // createProject sends a new project to the gateway. What goes wrong is said in the dialog, which
  // is still open; a repository that needs a login offers to connect its server and then goes on.
  const createProject = useCallback(async () => {
    const { title, dir, gitUrl, ready } = newProjectDraft(form);
    if (!ready) {
      return;
    }
    form.setCreatingProject(true);
    form.setNewProjectError("");
    try {
      const res = await api("/v1/projects", {
        method: "POST",
        headers: JSON_HEADERS,
        body: JSON.stringify({
          title,
          description: form.newProjectDesc.trim(),
          dir,
          path: form.newProjectPath || undefined,
          git_url: gitUrl || undefined,
          confirm_sensitive: form.newProjectSure || undefined,
        }),
      });
      if (!res.ok) {
        const refusal: CloneRefusal = await res.json().catch(() => ({}));
        form.setCreatingProject(false);
        form.setNewProjectError(
          cloneMessage(refusal) || t("could not create the project"),
        );
        const connection = connectionFor(refusal);
        if (connection) {
          setGitConnect({ ...connection, then: () => void createProject() });
        }
        return;
      }
      const data = await res.json();
      await fetchProjects();
      // Auto-create a session in the new project so the user lands in the chat.
      if (data.id) {
        openSessionIn(data.id);
      }
      // Show a toast and close the modal.
      setToast(createdToast(title));
      form.resetNewProject();
    } catch (e) {
      form.setNewProjectError(
        tf("could not create the project: {err}", { err: String(e) }),
      );
      form.setCreatingProject(false);
    }
  }, [
    form.newProjectTitle,
    form.newProjectDesc,
    form.newProjectDir,
    form.newProjectPath,
    form.newProjectSure,
    form.newProjectSource,
    form.newProjectGitUrl,
    fetchProjects,
  ]);
  return createProject;
}

// What a main branch update says when it fails.
const MAIN_FAILED = "could not update the main branch";
// What a return to the main branch says when it fails.
const RETURN_FAILED = "could not return to the main branch";

// useProjectAdmin changes and deletes projects that already exist.
function useProjectAdmin(api: Api, lists: SessionList, setState: SetStatus) {
  const { fetchProjects, fetchSessions } = lists;

  // refreshProjectMain asks the gateway to bring the project's main branch up to date now, the
  // only way it moves since nothing updates it by itself. The notice that remains comes with the
  // list. With `repo` it is the main branch of that repository inside the project's folder, whose
  // notice is not kept: it comes back in the answer and is shown at once.
  // returnProjectMain checks the project's folder out on its main branch, by the user's word: the
  // folder a pull request left on another branch with uncommitted changes, which nothing moves by
  // itself. git carries the changes when it can and refuses otherwise, and the refusal is shown.
  const returnProjectMain = useCallback(
    async (id: string) => {
      beginGitActivity(
        t("Returning to the main branch"),
        t(
          "git checkout of the main branch, then a fast-forward from origin; nothing is forced.",
        ),
      );
      try {
        const res = await api(PROJECTS_PATH + id + "/main/return", {
          method: "POST",
        });
        const done = await res.json().catch(() => ({}));
        if (!res.ok) {
          setState(done.error || RETURN_FAILED, true);
          endGitActivity(false, done.error || t(RETURN_FAILED), "");
          return;
        }
        endGitActivity(
          !done.main_warning,
          done.main_warning || t("Back on the main branch"),
          "",
        );
        await fetchProjects();
      } catch {
        setState(RETURN_FAILED, true);
        endGitActivity(false, t(RETURN_FAILED), "");
      }
    },
    [fetchProjects],
  );

  const refreshProjectMain = useCallback(
    async (id: string, repo = "") => {
      beginGitActivity(
        choose(
          repo,
          tf("Updating {repo}", { repo }),
          t("Updating the main branch"),
        ),
        t(
          "git fetch of origin, then a fast-forward of the main branch; nothing is forced.",
        ),
      );
      try {
        const res = await api(
          PROJECTS_PATH +
            id +
            "/main/refresh" +
            choose(repo, "?repo=" + encodeURIComponent(repo), ""),
          { method: "POST" },
        );
        if (!res.ok) {
          const err = await res.json().catch(() => ({}));
          setState(err.error || MAIN_FAILED, true);
          endGitActivity(false, err.error || t(MAIN_FAILED), "");
          return;
        }
        const done = await res.json().catch(() => ({}));
        if (repo && done.main_warning) {
          setState(done.main_warning, true);
        }
        endGitActivity(
          !(repo && done.main_warning),
          choose(
            repo && done.main_warning,
            done.main_warning,
            t("The main branch is up to date"),
          ),
          "",
        );
        await fetchProjects();
      } catch {
        setState(MAIN_FAILED, true);
        endGitActivity(false, t(MAIN_FAILED), "");
      }
    },
    [fetchProjects],
  );

  // acceptTests takes the project's current number of tests as the one to measure from: the
  // person looked at the drop and the lower count is meant.
  const acceptTests = useCallback(
    async (id: string) => {
      try {
        const res = await api(PROJECTS_PATH + id + "/tests/accept", {
          method: "POST",
        });
        if (!res.ok) {
          const err = await res.json().catch(() => ({}));
          setState(err.error || "could not accept the tests", true);
          return;
        }
        await fetchProjects();
      } catch {
        setState("could not accept the tests", true);
      }
    },
    [api, setState, fetchProjects],
  );

  // deleteProject removes a project from the gateway.
  // `discard` carries the user's answer, exactly as it does for a session: a project
  // whose sessions hold uncommitted work is refused without it. `wipe` asks to remove the
  // project's folder with its contents too; without it the folder stays on disk.
  const deleteProject = useCallback(
    async (id: string, discard = false, wipe = false): Promise<boolean> => {
      try {
        const query = [
          choose(discard, "force=1", ""),
          choose(wipe, "folder=delete", ""),
        ].filter(Boolean);
        const res = await api(
          PROJECTS_PATH +
            id +
            choose(query.length > 0, "?" + query.join("&"), ""),
          { method: "DELETE" },
        );
        if (!res.ok && res.status !== HTTP_NO_CONTENT) {
          const err = await res.json().catch(() => ({}));
          setState(err.error || "could not delete the project", true);
          return false;
        }
        await fetchProjects();
        await fetchSessions();
        return true;
      } catch {
        return false;
      }
    },
    [fetchProjects, fetchSessions],
  );

  return { refreshProjectMain, returnProjectMain, acceptTests, deleteProject };
}

export function useProjects({ api, lists, setState, setToast }: Deps) {
  const { fetchProjects } = lists;
  const edit = useEditProject(api, fetchProjects, setToast);
  const form = useNewProjectForm();
  const git = useGitHosts(setToast);
  const createProject = useCreateProject(
    api,
    form,
    fetchProjects,
    git.setGitConnect,
    setToast,
  );
  const admin = useProjectAdmin(api, lists, setState);
  const folders = useFolderPicker(
    api,
    form.showNewProject || !!edit.editProject,
    form.chooseNewProjectPath,
    edit.patchEditProject,
  );

  return {
    showNewProject: form.showNewProject,
    openNewProject: form.openNewProject,
    closeNewProject: form.closeNewProject,
    newProjectTitle: form.newProjectTitle,
    setNewProjectTitle: form.setNewProjectTitle,
    newProjectDesc: form.newProjectDesc,
    setNewProjectDesc: form.setNewProjectDesc,
    newProjectDir: form.newProjectDir,
    setNewProjectDir: form.setNewProjectDir,
    newProjectPath: form.newProjectPath,
    setNewProjectPath: form.setNewProjectPath,
    newProjectSure: form.newProjectSure,
    setNewProjectSure: form.setNewProjectSure,
    newProjectSource: form.newProjectSource,
    setNewProjectSource: form.setNewProjectSource,
    newProjectGitUrl: form.newProjectGitUrl,
    setNewProjectGitUrl: form.setNewProjectGitUrl,
    newProjectError: form.newProjectError,
    ...folders,
    ...edit,
    ...git,
    refreshProjectMain: admin.refreshProjectMain,
    returnProjectMain: admin.returnProjectMain,
    acceptTests: admin.acceptTests,
    creatingProject: form.creatingProject,
    createProject,
    deleteProject: admin.deleteProject,
  };
}

export type Projects = ReturnType<typeof useProjects>;
