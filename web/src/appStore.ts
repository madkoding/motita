// The page's state and what can be done with it, gathered in one place and handed to every part
// of the page through a context, so each component reads what it draws.
import { createContext } from "preact";
import { useCallback, useMemo, useState } from "preact/hooks";
import { useHubStore, useHubValue } from "./appHub";
import { useRunState } from "./useRunState";
import { useToastStatus } from "./useToastStatus";
import { useSessionList } from "./useSessionList";
import { useChatScroll } from "./useChatScroll";
import { useModelSwitcher } from "./useModelSwitcher";
import { useSkills } from "./useSkills";
import { useReviewMemory } from "./useReviewMemory";
import { useMemory } from "./useMemory";
import { useProjects } from "./useProjects";
import { useArtifacts } from "./useArtifacts";
import { useSchedules } from "./useSchedules";
import { useConversation } from "./useConversation";
import { useSessionActions } from "./useSessionActions";
import { useDeletion } from "./useDeletion";
import { useDrawers } from "./useDrawers";
import { useStream } from "./useStream";
import { useSuggestions } from "./useSuggestions";
import { useShellApproval } from "./useShellApproval";
import { useComposer } from "./useComposer";
import { useNextSuggestion } from "./useNextSuggestion";
import { useProjectHint } from "./useProjectHint";
import { useCheckpoints } from "./useCheckpoints";
import { useAuth, useLanguage } from "./useAuth";
import { usePrefsSync } from "./usePrefsSync";
import { useRemoteChanges } from "./useRemoteChanges";
import { useChangeFeed } from "./useProjectFeed";
import { useUpdates } from "./useUpdates";
import { useRowMenus } from "./useRowMenus";
import { useRepoGit } from "./useRepoGit";
import { useFinishedElsewhere, useOnScreenSync } from "./sessionWatch";
import type { Api } from "./prApi";
import type { Tab } from "./Settings";
import { useVoice } from "./useVoice";
import { useSpeech } from "./useSpeech";
import { useVoiceConversation } from "./useVoiceConversation";

// useSessionSync keeps the page in step with what other pages do: the projects and the session
// list follow the gateway's change stream, and when another page moved the conversation on screen
// it is read again, softly, and a turn still in flight there is followed from here too.
function useSessionSync(
  api: Api,
  rs: ReturnType<typeof useRunState>,
  lists: ReturnType<typeof useSessionList>,
  conv: ReturnType<typeof useConversation>,
  authed: boolean,
) {
  useChangeFeed(api, lists.fetchProjects, lists.fetchSessions, authed);
  useOnScreenSync(
    lists.sessions,
    rs.sessionId,
    () => rs.runningRef.current,
    (id) => void conv.switchSessionRef.current?.(id, "none", true),
  );
}

// machine is the computer the page is pointed at ("" for this one), for what cannot go through api:
// the terminal's WebSocket.
// useSettingsDialog is whether the settings dialog is open and on which tab: the first one, or the
// providers when a failed sign-in sends the person there.
function useSettingsDialog() {
  const [showSettings, setShowSettings] = useState(false);
  const [settingsTab, setSettingsTab] = useState<Tab | undefined>(undefined);
  const openSettings = useCallback(() => {
    setSettingsTab(undefined);
    setShowSettings(true);
  }, []);
  const openProviders = useCallback(() => {
    setSettingsTab("providers");
    setShowSettings(true);
  }, []);
  const closeSettings = useCallback(() => setShowSettings(false), []);
  return {
    showSettings,
    settingsTab,
    openSettings,
    openProviders,
    closeSettings,
  };
}

export function useAppStore(api: Api, machine = "") {
  const rs = useRunState();
  const status = useToastStatus();
  const { setState, setToast } = status;
  const lists = useSessionList(api, rs);
  const scroll = useChatScroll({
    messages: rs.messages,
    activity: rs.activity,
    liveThought: rs.liveThought,
    stepsByTurn: rs.stepsByTurn,
  });
  const model = useModelSwitcher(
    api,
    rs.sessionId,
    setState,
    setToast,
    lists.fetchSessions,
  );
  useFinishedElsewhere(lists.sessions, rs.sessionId, setToast);
  const skills = useSkills(api, rs.sessionId, setState);
  const projects = useProjects({ api, lists, setState, setToast });
  const projectHint = useProjectHint({
    api,
    rs,
    lists,
    setToast,
    setGitConnect: projects.setGitConnect,
  });
  const artifacts = useArtifacts(api, rs.sessionId, setState);
  const memory = useMemory(api, setState);
  const schedules = useSchedules(api, setToast);
  const conv = useConversation({
    api,
    rs,
    lists,
    setState,
    setConfig: model.setConfig,
    requestModal: scroll.requestModal,
  });
  const actions = useSessionActions({
    api,
    rs,
    lists,
    conv,
    setState,
    setToast,
  });
  const deletion = useDeletion({
    api,
    deleteSession: actions.deleteSession,
    deleteSkill: skills.deleteSkill,
    deleteProject: projects.deleteProject,
    sessionsOf: (projectId) =>
      lists.sessions.filter((s) => s.project_id === projectId).map((s) => s.id),
    leaveGone: actions.leaveGone,
  });
  const drawers = useDrawers(rs);
  const shell = useShellApproval({
    api,
    rs,
    lists,
    drawers,
    setState,
    setToast,
  });
  const stream = useStream({ api, rs, lists, conv, setState, setToast });
  const { answerSuggestions, answerQuestions } = useSuggestions(
    api,
    rs,
    stream,
    { reload: conv.transcript, setToast },
  );
  const nextSuggestion = useNextSuggestion({
    api,
    sessionId: rs.sessionId,
    running: rs.running,
    messages: rs.messages,
  });
  const composer = useComposer({
    api,
    rs,
    drawers,
    stream,
    runShellLine: shell.runShellLine,
    startSession: actions.createSession,
    ultracode: !!model.config?.ultracode,
    switchUltracode: model.switchUltracode,
    nextSuggestion,
  });
  const checkpoints = useCheckpoints({
    api,
    rs,
    conv,
    setInput: composer.setInput,
    setToast,
  });
  const auth = useAuth({
    api,
    rs,
    lists,
    conv,
    setState,
    setSlashCommands: composer.setSlashCommands,
  });
  const updates = useUpdates(api, setToast, auth.authState === "ok");
  useRemoteChanges(lists, setToast, auth.authState === "ok");
  useSessionSync(api, rs, lists, conv, auth.authState === "ok");
  const voice = useVoice({
    api,
    authed: auth.authState === "ok",
    setInput: composer.setInput,
    setToast,
    send: composer.sendQueued,
  });
  const speech = useSpeech({
    messages: rs.messages,
    running: rs.running,
    sessionId: rs.sessionId,
    takeHeard: voice.takeHeard,
    setToast,
    api,
    stepsByTurn: rs.stepsByTurn,
    tts: voice.info?.tts,
    local: voice.info?.local,
    approval: rs.approval,
  });
  // Conversation mode sends what it heard as a new turn, the way the composer would; words the
  // gateway did not take are left in the composer.
  const { giveBack } = composer;
  const sendHeard = useCallback(
    (text: string) => {
      if (rs.runningRef.current) {
        return;
      }
      void stream.submit(text).then((taken) => {
        if (!taken) {
          giveBack(text);
        }
      });
    },
    [rs, stream, giveBack],
  );
  useVoiceConversation({
    on: speech.prefs.conversation,
    ready: voice.state === "ready",
    listenOnce: voice.listenOnce,
    cancelListen: voice.cancelListen,
    send: sendHeard,
    setToast,
  });
  const language = useLanguage(api, auth.authState, setToast);
  usePrefsSync(api, auth.authState);
  const menus = useRowMenus();
  const settings = useSettingsDialog();
  const { closeSettings } = settings;
  const repoGit = useRepoGit({
    api,
    setState,
    setToast,
    fetchProjects: lists.fetchProjects,
    createSession: actions.createSession,
    submit: stream.submit,
  });
  const reviewMemory = useReviewMemory(
    actions.createSession,
    memory.closeMemory,
    stream.submit,
    closeSettings,
  );
  const selectedSession = useMemo(
    () => lists.sessions.find((s) => s.id === rs.sessionId),
    [lists.sessions, rs.sessionId],
  );
  return {
    api,
    machine,
    rs,
    status,
    lists,
    scroll,
    model,
    skills,
    projects,
    projectHint,
    artifacts,
    memory,
    reviewMemory,
    schedules,
    conv,
    actions,
    deletion,
    drawers,
    shell,
    stream,
    answerSuggestions,
    answerQuestions,
    composer,
    checkpoints,
    auth,
    updates,
    voice,
    speech,
    language,
    menus,
    repoGit,
    ...settings,
    selectedSession,
    isMerged: selectedSession?.merged === true,
  };
}

export type Store = ReturnType<typeof useAppStore>;

// AppCtx carries the app's hub (see appHub.ts), or a plain store where a caller wants every
// change, as the tests do.
export const AppCtx = createContext<unknown>(null);

// useApp is the store, for a component under App: it draws again only when what it read changed.
export function useApp(): Store {
  return useHubStore<Store>(AppCtx);
}

// useAppValue is one value worked out from the store: its component draws again only when that
// value changes ("is this row the open one?"), whatever else moves in what it looked at.
export function useAppValue<T>(pick: (store: Store) => T): T {
  return useHubValue<Store, T>(AppCtx, pick);
}
