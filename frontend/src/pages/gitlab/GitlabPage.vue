<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import {
  AlertTriangle,
  ArrowDownToLine,
  CheckCircle2,
  CircleDot,
  Clock3,
  ExternalLink,
  FolderTree,
  GitBranch,
  History,
  KeyRound,
  Layers,
  LoaderCircle,
  Pencil,
  Play,
  Plug,
  Plus,
  RotateCcw,
  Save,
  Settings2,
  Square,
  Trash2,
  X,
  XCircle,
} from "lucide-vue-next";
import AppBranchSelect from "../../shared/ui/AppBranchSelect.vue";
import AppComboBox from "../../shared/ui/AppComboBox.vue";
import AppSelect, { type AppSelectValue } from "../../shared/ui/AppSelect.vue";
import AppTablePanel from "../../shared/ui/AppTablePanel.vue";
import AppTooltip from "../../shared/ui/AppTooltip.vue";
import { useModalDialog } from "../../shared/ui/useModalDialog";
import { useContextRefresh } from "../../shared/ui/useContextRefresh";
import { useAppStore } from "../../app/state/store";
import {
  checkGitlabProject,
  createGitlabGroup,
  createGitlabProject,
  deleteGitlabGroup,
  deleteGitlabProject,
  deleteGitlabToken,
  getGitlabRun,
  getGitlabSettings,
  getGitlabToken,
  gitlabRunStreamURL,
  listGitlabGroups,
  listGitlabJobs,
  listGitlabProjects,
  listGitlabRuns,
  retryGitlabRun,
  runGitlabGroup,
  runGitlabProject,
  saveGitlabSettings,
  saveGitlabToken,
  stopGitlabRun,
  testGitlabToken,
  updateGitlabGroup,
  updateGitlabProject,
  type GitlabGroup,
  type GitlabProject,
  type GitlabRun,
  type GitlabRunEvent,
  type GitlabSettings,
  type GitlabToken,
} from "../../shared/api/gitlab";

const { guarded, requestConfirm, showToast, shortDate, isAdmin } = useAppStore();

type TabName = "projects" | "groups" | "runs";

const tab = ref<TabName>("projects");
const settings = ref<GitlabSettings | null>(null);
const token = ref<GitlabToken | null>(null);
const projects = ref<GitlabProject[]>([]);
const groups = ref<GitlabGroup[]>([]);
const runs = ref<GitlabRun[]>([]);
const busyProject = ref<number | null>(null);
const busyGroup = ref<number | null>(null);
const busyRun = ref<string | null>(null);

const configured = computed(() => Boolean(token.value?.configured && token.value?.has_token));
const notReadyHint = computed(() =>
  token.value?.configured ? "Сначала сохраните свой токен GitLab" : "GitLab ещё не настроен администратором"
);
const defaultBranch = computed(() => settings.value?.source_branch || "master");

const TERMINAL = new Set(["succeeded", "failed", "cancelled", "skipped"]);

function isTerminal(status: string | undefined) {
  return Boolean(status && TERMINAL.has(status));
}

function statusBadgeClass(status: string | undefined) {
  if (status === "succeeded") return "success";
  if (status === "failed") return "error";
  if (status === "warning") return "warn";
  if (status === "running" || status === "queued") return "running";
  return "muted";
}

function statusLabel(status: string | undefined) {
  switch (status) {
    case "queued":
      return "в очереди";
    case "running":
      return "идёт";
    case "succeeded":
      return "успех";
    case "failed":
      return "ошибка";
    case "cancelled":
      return "остановлен";
    case "skipped":
      return "пропущен";
    case "warning":
      return "внимание";
    default:
      return status || "—";
  }
}

function phaseLabel(phase: string | undefined) {
  switch (phase) {
    case "source_check":
      return "Проверка ветки";
    case "branch_create":
      return "Создание ветки";
    case "pipeline_wait":
      return "Ожидание пайплайна";
    case "job":
      return "Выполнение задачи";
    case "pipeline_finish":
      return "Проверка итога";
    case "queued":
      return "В очереди";
    default:
      return "";
  }
}

async function refreshAll() {
  const [settingsResult, tokenResult, projectList, groupList, runList] = await Promise.all([
    isAdmin.value ? getGitlabSettings() : Promise.resolve(null),
    getGitlabToken(),
    listGitlabProjects(),
    listGitlabGroups(),
    listGitlabRuns(50),
  ]);
  settings.value = settingsResult;
  token.value = tokenResult;
  projects.value = projectList.items;
  groups.value = groupList.items;
  runs.value = runList.items;
}

useContextRefresh(() => guarded(refreshAll));

async function refreshRuns() {
  const runList = await listGitlabRuns(50);
  runs.value = runList.items;
}

const settingsModalOpen = ref(false);
const settingsForm = reactive({ base_url: "", source_branch: "master" });

function openSettingsModal() {
  settingsForm.base_url = settings.value?.base_url || "";
  settingsForm.source_branch = settings.value?.source_branch || "master";
  settingsModalOpen.value = true;
}

function closeSettingsModal() {
  settingsModalOpen.value = false;
}

async function submitSettings() {
  settings.value = await saveGitlabSettings({
    base_url: settingsForm.base_url.trim(),
    source_branch: settingsForm.source_branch.trim() || "master",
  });
  await refreshAll();
  closeSettingsModal();
  showToast("Подключение к GitLab сохранено", "success");
}

const tokenModalOpen = ref(false);
const tokenForm = reactive({ token: "" });

function openTokenModal() {
  tokenForm.token = "";
  tokenModalOpen.value = true;
}

function closeTokenModal() {
  tokenModalOpen.value = false;
  tokenForm.token = "";
}

async function submitToken() {
  token.value = await saveGitlabToken(tokenForm.token.trim());
  closeTokenModal();
  showToast("Токен GitLab сохранён", "success");
}

function removeToken() {
  requestConfirm({
    title: "Удалить токен GitLab?",
    message: "Без токена вы не сможете запускать проекты и группы.",
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await deleteGitlabToken();
      token.value = await getGitlabToken();
      closeTokenModal();
      showToast("Токен GitLab удалён", "success");
    },
  });
}

const testing = ref(false);

async function testConnection() {
  testing.value = true;
  try {
    const result = await testGitlabToken();
    showToast(
      `GitLab ${result.version || ""} доступен, токен принадлежит ${result.username || "?"}`.replace("  ", " "),
      "success"
    );
  } finally {
    testing.value = false;
  }
}

const projectModalOpen = ref(false);
const editingProject = ref<GitlabProject | null>(null);
const projectForm = reactive<{
  name: string;
  project_id: string;
  source_branch: string;
  steps: string[];
  artifact: boolean;
}>({
  name: "",
  project_id: "",
  source_branch: "",
  steps: [],
  artifact: false,
});

const jobOptions = reactive<Record<string, string[]>>({});
const jobOptionsState = reactive<Record<string, "loading" | "ready" | "failed">>({});

function jobsKey(projectId: string, branch: string) {
  return `${projectId.trim()}@${branch.trim()}`;
}

async function loadJobOptions(projectId: string, branch: string) {
  const id = projectId.trim();
  if (!id) return;
  const key = jobsKey(id, branch);
  if (jobOptionsState[key] === "loading" || jobOptionsState[key] === "ready") return;
  jobOptionsState[key] = "loading";
  try {
    const response = await listGitlabJobs(id, branch.trim());
    jobOptions[key] = response.items;
    jobOptionsState[key] = "ready";
  } catch {
    jobOptions[key] = [];
    jobOptionsState[key] = "failed";
  }
}

let jobsTimer: ReturnType<typeof setTimeout> | null = null;

function scheduleJobOptions(load: () => void) {
  if (jobsTimer) clearTimeout(jobsTimer);
  jobsTimer = setTimeout(load, 400);
}

function jobsFor(projectId: string, branch: string) {
  return jobOptions[jobsKey(projectId, branch)] || [];
}

function jobsHint(projectId: string, branch: string) {
  const key = jobsKey(projectId, branch);
  if (!projectId.trim()) return "Укажите проект, чтобы подтянуть список задач.";
  if (jobOptionsState[key] === "loading") return "Читаем задачи из GitLab…";
  if (jobOptionsState[key] === "failed") return "GitLab не ответил — имя можно ввести вручную.";
  if (jobOptionsState[key] === "ready" && jobOptions[key].length === 0) {
    return "По этой ветке ещё не было пайплайна — имя можно ввести вручную.";
  }
  return "";
}

function openProjectModal(project?: GitlabProject) {
  editingProject.value = project || null;
  projectForm.name = project?.name || "";
  projectForm.project_id = project?.project_id || "";
  projectForm.source_branch = project?.source_branch || "";
  projectForm.steps = [...(project?.steps || [])];
  projectForm.artifact = project?.artifact || false;
  projectModalOpen.value = true;
  void loadJobOptions(projectForm.project_id, projectForm.source_branch);
}

function addProjectStep() {
  projectForm.steps.push("");
  void loadJobOptions(projectForm.project_id, projectForm.source_branch);
}

function removeProjectStep(index: number) {
  projectForm.steps.splice(index, 1);
}

function moveProjectStep(index: number, delta: number) {
  const target = index + delta;
  if (target < 0 || target >= projectForm.steps.length) return;
  const [step] = projectForm.steps.splice(index, 1);
  projectForm.steps.splice(target, 0, step);
}

watch(
  () => [projectModalOpen.value, projectForm.project_id, projectForm.source_branch] as const,
  ([open, projectId, branch]) => {
    if (!open) return;
    scheduleJobOptions(() => void loadJobOptions(projectId, branch));
  }
);

function closeProjectModal() {
  projectModalOpen.value = false;
  editingProject.value = null;
}

async function submitProject() {
  const payload = {
    name: projectForm.name.trim(),
    project_id: projectForm.project_id.trim(),
    source_branch: projectForm.source_branch.trim(),
    steps: cleanSteps(projectForm.steps),
    artifact: projectForm.artifact,
  };
  if (editingProject.value) {
    await updateGitlabProject(editingProject.value.id, payload);
    showToast(`Проект "${payload.name}" сохранён`, "success");
  } else {
    await createGitlabProject(payload);
    showToast(`Проект "${payload.name}" добавлен`, "success");
  }
  await refreshAll();
  closeProjectModal();
}

function requestDeleteProject(project: GitlabProject) {
  requestConfirm({
    title: "Удалить проект",
    message: `Удалить "${project.name}" (GitLab ID ${project.project_id})? Он также исчезнет из всех групп.`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await deleteGitlabProject(project.id);
      await refreshAll();
      showToast(`Проект "${project.name}" удалён`, "success");
    },
  });
}

async function checkProject(project: GitlabProject) {
  busyProject.value = project.id;
  try {
    const result = await checkGitlabProject(project.id);
    if (result.ok) {
      showToast(`"${project.name}": ${result.path_with_namespace}, ветка ${result.source_branch} на месте`, "success");
      return;
    }
    showToast(
      `"${project.name}": проект найден (${result.path_with_namespace}), но ветки ${result.source_branch} нет. Ветка по умолчанию — ${result.default_branch}`,
      "error"
    );
  } finally {
    busyProject.value = null;
  }
}

async function startProjectRun(project: GitlabProject) {
  busyProject.value = project.id;
  try {
    const response = await runGitlabProject(project.id);
    await refreshRuns();
    openRunView(response.run);
    showToast(`Запуск "${project.name}" стартовал`, "success");
  } finally {
    busyProject.value = null;
  }
}

type GroupItemForm = {
  project_id: number;
  branch: string;
  override_steps: boolean;
  steps: string[];
  artifact_mode: "inherit" | "show" | "hide";
  depends_on: number[];
  dependency_choice: AppSelectValue;
  expanded: boolean;
};

function cleanSteps(steps: string[]) {
  return steps.map((step) => step.trim()).filter((step) => step.length > 0);
}

const groupModalOpen = ref(false);
const editingGroup = ref<GitlabGroup | null>(null);
const groupForm = reactive<{
  name: string;
  description: string;
  sequential: boolean;
  items: GroupItemForm[];
}>({
  name: "",
  description: "",
  sequential: false,
  items: [],
});

const availableProjects = computed(() =>
  projects.value.filter((project) => !groupForm.items.some((item) => item.project_id === project.id))
);

const projectToAdd = ref<AppSelectValue>("");

const availableProjectOptions = computed(() =>
  availableProjects.value.map((project) => ({ value: project.id, label: project.name }))
);

function addSelectedProject(value: AppSelectValue) {
  addGroupItem(Number(value));
  projectToAdd.value = "";
}

function projectName(id: number) {
  return projects.value.find((project) => project.id === id)?.name || `#${id}`;
}

function projectSteps(id: number) {
  return projects.value.find((project) => project.id === id)?.steps || [];
}

function projectGitlabId(id: number) {
  return projects.value.find((project) => project.id === id)?.project_id || "";
}

function projectDefaultBranch(id: number) {
  return projects.value.find((project) => project.id === id)?.effective_source_branch || defaultBranch.value;
}

function openGroupModal(group?: GitlabGroup) {
  editingGroup.value = group || null;
  groupForm.name = group?.name || "";
  groupForm.description = group?.description || "";
  groupForm.sequential = group?.sequential === true;
  groupForm.items = (group?.items || []).map((item) => ({
    project_id: item.project_id,
    branch: item.branch_override || "",
    override_steps: Array.isArray(item.steps_override),
    steps: [...(item.steps_override || [])],
    artifact_mode: item.artifact_override === true ? "show" : item.artifact_override === false ? "hide" : "inherit",
    depends_on: [...(item.depends_on || [])],
    dependency_choice: "",
    expanded: false,
  }));
  groupModalOpen.value = true;
  for (const item of groupForm.items) {
    if (item.override_steps) void loadJobOptions(projectGitlabId(item.project_id), item.branch);
  }
}

function closeGroupModal() {
  groupModalOpen.value = false;
  editingGroup.value = null;
  groupForm.sequential = false;
  groupForm.items = [];
  projectToAdd.value = "";
}

function addGroupItem(projectId: number) {
  if (!projectId) return;
  groupForm.items.push({
    project_id: projectId,
    branch: "",
    override_steps: false,
    steps: [],
    artifact_mode: "inherit",
    depends_on: [],
    dependency_choice: "",
    expanded: false,
  });
  void loadJobOptions(projectGitlabId(projectId), "");
}

function addGroupItemStep(item: GroupItemForm) {
  item.steps.push("");
  void loadJobOptions(projectGitlabId(item.project_id), item.branch);
}

function removeGroupItemStep(item: GroupItemForm, index: number) {
  item.steps.splice(index, 1);
}

function moveGroupItemStep(item: GroupItemForm, index: number, delta: number) {
  const target = index + delta;
  if (target < 0 || target >= item.steps.length) return;
  const [step] = item.steps.splice(index, 1);
  item.steps.splice(target, 0, step);
}

function dependencyCreatesCycle(item: GroupItemForm, dependencyId: number) {
  const visit = (projectId: number, seen: Set<number>): boolean => {
    if (projectId === item.project_id) return true;
    if (seen.has(projectId)) return false;
    seen.add(projectId);
    const parent = groupForm.items.find((candidate) => candidate.project_id === projectId);
    return (parent?.depends_on || []).some((dependency) => visit(dependency, seen));
  };
  return visit(dependencyId, new Set());
}

function dependencyOptions(item: GroupItemForm) {
  return groupForm.items
    .filter(
      (candidate) =>
        candidate.project_id !== item.project_id &&
        !item.depends_on.includes(candidate.project_id) &&
        !dependencyCreatesCycle(item, candidate.project_id)
    )
    .map((candidate) => ({ value: candidate.project_id, label: projectName(candidate.project_id) }));
}

function addDependency(item: GroupItemForm) {
  const dependency = Number(item.dependency_choice);
  if (dependency && !item.depends_on.includes(dependency)) item.depends_on.push(dependency);
  item.dependency_choice = "";
}

function removeDependency(item: GroupItemForm, dependency: number) {
  item.depends_on = item.depends_on.filter((candidate) => candidate !== dependency);
}

function dependencyNames(dependencies: number[] | undefined) {
  return (dependencies || []).map(projectName).join(", ");
}

function dependencySummary(item: GroupItemForm) {
  if (groupForm.sequential) return "по порядку группы";
  if (item.depends_on.length === 0) return "можно запускать сразу";
  return `после ${dependencyNames(item.depends_on)}`;
}

function overrideSummary(item: GroupItemForm) {
  const overrides: string[] = [];
  if (item.branch.trim()) overrides.push(item.branch.trim());
  if (item.override_steps) overrides.push(`${item.steps.length} своих задач`);
  if (item.artifact_mode !== "inherit")
    overrides.push(item.artifact_mode === "show" ? "артефакт: да" : "артефакт: нет");
  if (overrides.length > 0) return overrides.join(" · ");
  const count = projectSteps(item.project_id).length;
  return count > 0 ? `${count} задач из проекта` : "без manual-задач";
}

watch(
  () => groupForm.items.map((item) => `${item.override_steps ? 1 : 0}:${item.project_id}:${item.branch}`).join("|"),
  () => {
    if (!groupModalOpen.value) return;
    const targets = groupForm.items.filter((item) => item.override_steps);
    if (targets.length === 0) return;
    scheduleJobOptions(() => {
      for (const item of targets) void loadJobOptions(projectGitlabId(item.project_id), item.branch);
    });
  }
);

function removeGroupItem(index: number) {
  const [removed] = groupForm.items.splice(index, 1);
  if (!removed) return;
  for (const item of groupForm.items) removeDependency(item, removed.project_id);
}

function moveGroupItem(index: number, delta: number) {
  const target = index + delta;
  if (target < 0 || target >= groupForm.items.length) return;
  const [item] = groupForm.items.splice(index, 1);
  groupForm.items.splice(target, 0, item);
}

async function submitGroup() {
  const payload = {
    name: groupForm.name.trim(),
    description: groupForm.description.trim(),
    sequential: groupForm.sequential,
    items: groupForm.items.map((item) => ({
      project_id: item.project_id,
      branch_override: item.branch.trim(),
      steps_override: item.override_steps ? cleanSteps(item.steps) : null,
      artifact_override: item.artifact_mode === "inherit" ? null : item.artifact_mode === "show",
      depends_on: groupForm.sequential ? [] : [...item.depends_on],
    })),
  };
  if (editingGroup.value) {
    await updateGitlabGroup(editingGroup.value.id, payload);
    showToast(`Группа "${payload.name}" сохранена`, "success");
  } else {
    await createGitlabGroup(payload);
    showToast(`Группа "${payload.name}" создана`, "success");
  }
  await refreshAll();
  closeGroupModal();
}

function requestDeleteGroup(group: GitlabGroup) {
  requestConfirm({
    title: "Удалить группу",
    message: `Удалить группу "${group.name}"? Проекты останутся на месте.`,
    confirmLabel: "Удалить",
    danger: true,
    action: async () => {
      await deleteGitlabGroup(group.id);
      await refreshAll();
      showToast(`Группа "${group.name}" удалена`, "success");
    },
  });
}

async function startGroupRun(group: GitlabGroup) {
  busyGroup.value = group.id;
  try {
    const response = await runGitlabGroup(group.id);
    await refreshRuns();
    openRunView(response.run);
    showToast(`Запуск группы "${group.name}" стартовал`, "success");
  } finally {
    busyGroup.value = null;
  }
}

const runView = ref<GitlabRun | null>(null);
const selectedRunProject = ref("");
const selectedRunTarget = computed(() =>
  (runView.value?.targets || []).find((target) => target.name === selectedRunProject.value)
);
const selectedRunEvents = computed(() =>
  (runView.value?.events || []).filter((event) => event.project === selectedRunProject.value)
);

function runDependencyNames(dependencies: number[] | undefined) {
  return (dependencies || [])
    .map((id) => (runView.value?.targets || []).find((target) => target.project_row_id === id)?.name || `#${id}`)
    .join(", ");
}

const settingsDialog = ref<HTMLElement | null>(null);
const tokenDialog = ref<HTMLElement | null>(null);
const projectDialog = ref<HTMLElement | null>(null);
const groupDialog = ref<HTMLElement | null>(null);
const runDialog = ref<HTMLElement | null>(null);
useModalDialog(settingsDialog, closeSettingsModal);
useModalDialog(tokenDialog, closeTokenModal);
useModalDialog(projectDialog, closeProjectModal);
useModalDialog(groupDialog, closeGroupModal);
useModalDialog(runDialog, closeRunView);
const runLog = ref("");
const streamState = ref<"connecting" | "live" | "ended" | "error">("connecting");
let logSource: EventSource | null = null;
let pollTimer: ReturnType<typeof setInterval> | null = null;

function streamBadgeClass(state: typeof streamState.value) {
  if (state === "live") return "running";
  if (state === "ended") return "success";
  if (state === "error") return "error";
  return "muted";
}

function streamBadgeLabel(state: typeof streamState.value) {
  if (state === "live") return "live";
  if (state === "ended") return "завершён";
  if (state === "error") return "нет связи";
  return "подключение…";
}

function openRunView(run: GitlabRun) {
  runView.value = run;
  selectedRunProject.value =
    (run.targets || []).find((target) => !isTerminal(target.status))?.name || run.targets?.[0]?.name || "";
  runLog.value = run.log_tail || "";
  streamState.value = "connecting";
  attachStream(run.id);
  startPolling(run.id);
}

function closeRunView() {
  detachStream();
  stopPolling();
  runView.value = null;
  selectedRunProject.value = "";
  runLog.value = "";
}

function attachStream(runId: string) {
  detachStream();
  const source = new EventSource(gitlabRunStreamURL(runId), { withCredentials: true });
  logSource = source;
  let buffer = "";

  source.addEventListener("tail", (event) => {
    const data = (event as MessageEvent).data ?? "";
    buffer = data + (data.endsWith("\n") || data === "" ? "" : "\n");
    runLog.value = buffer;
  });
  source.onmessage = (event) => {
    buffer += event.data + "\n";
    if (buffer.length > 512 * 1024) buffer = buffer.slice(-256 * 1024);
    runLog.value = buffer;
  };
  source.addEventListener("status", () => {
    streamState.value = "live";
  });
  source.addEventListener("end", () => {
    streamState.value = "ended";
    source.close();
    if (logSource === source) logSource = null;
    void syncRun(runId);
    void refreshRuns();
    stopPolling();
  });
  source.onerror = () => {
    if (streamState.value !== "ended") streamState.value = "error";
    source.close();
    if (logSource === source) logSource = null;
  };
}

function detachStream() {
  if (logSource) {
    logSource.close();
    logSource = null;
  }
}

function startPolling(runId: string) {
  stopPolling();
  pollTimer = setInterval(() => {
    void syncRun(runId);
  }, 4000);
}

function stopPolling() {
  if (pollTimer) {
    clearInterval(pollTimer);
    pollTimer = null;
  }
}

async function syncRun(runId: string) {
  try {
    const response = await getGitlabRun(runId);
    if (runView.value?.id === runId) {
      runView.value = response.run;
      if (!(response.run.targets || []).some((target) => target.name === selectedRunProject.value)) {
        selectedRunProject.value = response.run.targets?.[0]?.name || "";
      }
    }
    if (isTerminal(response.run.status)) stopPolling();
  } catch {
    stopPolling();
  }
}

async function requestStopRun(run: GitlabRun) {
  const response = await stopGitlabRun(run.id);
  if (runView.value?.id === run.id) runView.value = response.run;
  await refreshRuns();
  showToast(`Запуск ${run.target_name} остановлен`, "success");
}

function canRetry(run: GitlabRun) {
  if (!configured.value || !isTerminal(run.status) || !run.target_id || busyRun.value !== null) return false;
  return !runs.value.some(
    (active) => active.kind === run.kind && active.target_id === run.target_id && !isTerminal(active.status)
  );
}

async function retryRun(run: GitlabRun) {
  busyRun.value = run.id;
  try {
    const response = await retryGitlabRun(run.id);
    await refreshRuns();
    openRunView(response.run);
    showToast(`Новый запуск "${run.target_name}" стартовал`, "success");
  } finally {
    busyRun.value = null;
  }
}

const search = ref("");

watch(tab, () => {
  search.value = "";
});

function matches(haystack: Array<string | number | undefined>) {
  const needle = search.value.trim().toLowerCase();
  if (!needle) return true;
  return haystack.some((value) =>
    String(value ?? "")
      .toLowerCase()
      .includes(needle)
  );
}

const filteredProjects = computed(() =>
  projects.value.filter((item) =>
    matches([item.name, item.id, item.project_id, item.effective_source_branch, ...item.steps])
  )
);

const filteredGroups = computed(() =>
  groups.value.filter((item) =>
    matches([
      item.name,
      item.id,
      item.description,
      ...item.items.map((entry) => entry.project_name || projectName(entry.project_id)),
    ])
  )
);

const filteredRuns = computed(() =>
  runs.value.filter((item) =>
    matches([item.target_name, item.id, item.kind, item.status, statusLabel(item.status), item.started_by_username])
  )
);

function durationBetween(startValue: string | undefined, endValue?: string) {
  if (!startValue) return "—";
  const start = new Date(startValue).getTime();
  const end = endValue ? new Date(endValue).getTime() : Date.now();
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) return "—";
  const sec = Math.floor((end - start) / 1000);
  if (sec < 60) return `${sec} с`;
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} мин ${sec % 60} с`;
  return `${Math.floor(min / 60)} ч ${min % 60} мин`;
}

function runDuration(run: GitlabRun) {
  return durationBetween(run.started_at, run.finished_at);
}

function eventDuration(event: GitlabRunEvent) {
  return durationBetween(event.started_at, event.finished_at);
}

function eventTime(event: GitlabRunEvent) {
  const value = new Date(event.updated_at);
  if (!Number.isFinite(value.getTime())) return "";
  return value.toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

onMounted(() => {
  void guarded(refreshAll);
});

onBeforeUnmount(() => {
  detachStream();
  stopPolling();
});
</script>

<template>
  <section class="view-grid users-grid page-fill fill-stack">
    <div class="table-panel wide gitlab-connection-panel">
      <div class="panel-title">
        <div class="template-catalog-title">
          <strong>Подключение к GitLab</strong>
          <span v-if="configured" class="inline-status succeeded">готово</span>
          <span v-else class="inline-status offline">{{ token?.configured ? "нет токена" : "не настроено" }}</span>
        </div>
        <div class="panel-actions">
          <button
            class="text-button compact-action"
            type="button"
            :disabled="!configured || testing"
            @click="guarded(testConnection)"
          >
            <Plug :size="16" />
            Проверить
          </button>
          <button
            class="text-button compact-action"
            type="button"
            :disabled="!token?.configured"
            @click="openTokenModal"
          >
            <KeyRound :size="16" />
            Мой токен
          </button>
          <button v-if="isAdmin" class="primary-button compact-action" type="button" @click="openSettingsModal">
            <Settings2 :size="16" />
            Настроить
          </button>
        </div>
      </div>
      <div class="gitlab-settings-summary">
        <span><span class="inline-label">Адрес</span> {{ token?.base_url || "—" }}</span>
        <span v-if="isAdmin"><span class="inline-label">Ветка по умолчанию</span> {{ defaultBranch }}</span>
        <span>
          <span class="inline-label">Мой токен</span>
          <span class="inline-status" :class="token?.has_token ? 'succeeded' : 'offline'">
            {{ token?.has_token ? "сохранён" : "не задан" }}
          </span>
        </span>
        <span v-if="isAdmin && settings?.updated_by_username">
          <span class="inline-label">Изменил</span> {{ settings.updated_by_username }}
          {{ shortDate(settings.updated_at) }}
        </span>
      </div>
    </div>

    <div class="gitlab-tabs">
      <button class="gitlab-tab" :class="{ active: tab === 'projects' }" type="button" @click="tab = 'projects'">
        <Layers :size="14" />
        Проекты
        <span class="gitlab-tab-count">{{ projects.length }}</span>
      </button>
      <button class="gitlab-tab" :class="{ active: tab === 'groups' }" type="button" @click="tab = 'groups'">
        <FolderTree :size="14" />
        Группы
        <span class="gitlab-tab-count">{{ groups.length }}</span>
      </button>
      <button class="gitlab-tab" :class="{ active: tab === 'runs' }" type="button" @click="tab = 'runs'">
        <History :size="14" />
        Запуски
        <span class="gitlab-tab-count">{{ runs.length }}</span>
      </button>
    </div>

    <AppTablePanel
      v-if="tab === 'projects'"
      class="wide users-table-panel fill-panel"
      :items="filteredProjects"
      :total="projects.length"
      :colspan="6"
      :reset-key="search"
      unit="проектов"
    >
      <template #title>
        <strong>Проекты</strong>
        <span class="list-count">{{ filteredProjects.length }} / {{ projects.length }}</span>
      </template>
      <template #filters>
        <input
          v-model="search"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск проектов"
          aria-label="Поиск проектов"
        />
      </template>
      <template #actions>
        <button class="primary-button compact-action" type="button" @click="openProjectModal()">
          <Plus :size="16" />
          Добавить проект
        </button>
      </template>
      <template #head>
        <th>Название</th>
        <th>GitLab ID</th>
        <th>Ветка-источник</th>
        <th>Задачи по порядку</th>
        <th>Артефакт</th>
        <th class="load-actions-heading">Действия</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id">
          <td data-label="Название">
            <strong>{{ item.name }}</strong>
            <small>ID {{ item.id }}</small>
          </td>
          <td data-label="GitLab ID">
            <code class="gitlab-mono">{{ item.project_id }}</code>
          </td>
          <td data-label="Ветка-источник">
            <code class="gitlab-mono">{{ item.effective_source_branch }}</code>
            <small v-if="!item.source_branch">по умолчанию</small>
          </td>
          <td data-label="Задачи по порядку">
            <span v-if="item.steps.length === 0" class="inline-hint">только пайплайн ветки</span>
            <ol v-else class="gitlab-steps">
              <li v-for="step in item.steps" :key="step">{{ step }}</li>
            </ol>
          </td>
          <td data-label="Артефакт">
            <span class="inline-status" :class="item.artifact ? 'succeeded' : 'unknown'">
              {{ item.artifact ? "ссылка" : "нет" }}
            </span>
          </td>
          <td class="row-actions load-row-actions" data-label="">
            <div class="load-action-buttons">
              <AppTooltip :text="configured ? 'Запустить' : notReadyHint">
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Запустить"
                  :disabled="!configured || busyProject === item.id"
                  @click="guarded(() => startProjectRun(item))"
                >
                  <Play :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Проверить проект и ветку">
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Проверить проект"
                  :disabled="!configured || busyProject === item.id"
                  @click="guarded(() => checkProject(item))"
                >
                  <Plug :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Изменить">
                <button class="icon-button" type="button" aria-label="Изменить" @click="openProjectModal(item)">
                  <Pencil :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Удалить">
                <button class="icon-button" type="button" aria-label="Удалить" @click="requestDeleteProject(item)">
                  <Trash2 :size="16" />
                </button>
              </AppTooltip>
            </div>
          </td>
        </tr>
      </template>
      <template #empty>Проектов пока нет</template>
    </AppTablePanel>

    <AppTablePanel
      v-else-if="tab === 'groups'"
      class="wide users-table-panel fill-panel"
      :items="filteredGroups"
      :total="groups.length"
      :colspan="4"
      :reset-key="search"
      unit="групп"
    >
      <template #title>
        <strong>Группы</strong>
        <span class="list-count">{{ filteredGroups.length }} / {{ groups.length }}</span>
      </template>
      <template #filters>
        <input
          v-model="search"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск групп"
          aria-label="Поиск групп"
        />
      </template>
      <template #actions>
        <button
          class="primary-button compact-action"
          type="button"
          :disabled="projects.length === 0"
          @click="openGroupModal()"
        >
          <Plus :size="16" />
          Создать группу
        </button>
      </template>
      <template #head>
        <th>Название</th>
        <th>Описание</th>
        <th>Проекты</th>
        <th class="load-actions-heading">Действия</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id">
          <td data-label="Название">
            <strong>{{ item.name }}</strong>
            <small>ID {{ item.id }}</small>
            <small v-if="item.sequential">последовательно</small>
          </td>
          <td data-label="Описание">{{ item.description || "—" }}</td>
          <td data-label="Проекты">
            <div class="gitlab-chips">
              <span v-for="(entry, index) in item.items" :key="entry.project_id" class="gitlab-chip">
                {{ item.sequential ? index + 1 + ". " : "" }}{{ entry.project_name || projectName(entry.project_id) }}
                <em v-if="entry.branch_override">{{ entry.branch_override }}</em>
                <em v-if="entry.steps_override">свои шаги</em>
                <em v-if="entry.depends_on?.length">после {{ dependencyNames(entry.depends_on) }}</em>
              </span>
              <span v-if="item.items.length === 0" class="inline-hint">пусто</span>
            </div>
          </td>
          <td class="row-actions load-row-actions" data-label="">
            <div class="load-action-buttons">
              <AppTooltip :text="configured ? 'Запустить группу' : notReadyHint">
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Запустить группу"
                  :disabled="!configured || item.items.length === 0 || busyGroup === item.id"
                  @click="guarded(() => startGroupRun(item))"
                >
                  <Play :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Изменить">
                <button class="icon-button" type="button" aria-label="Изменить" @click="openGroupModal(item)">
                  <Pencil :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip text="Удалить">
                <button class="icon-button" type="button" aria-label="Удалить" @click="requestDeleteGroup(item)">
                  <Trash2 :size="16" />
                </button>
              </AppTooltip>
            </div>
          </td>
        </tr>
      </template>
      <template #empty>Групп пока нет</template>
    </AppTablePanel>

    <AppTablePanel
      v-else
      class="wide users-table-panel fill-panel"
      :items="filteredRuns"
      :total="runs.length"
      :colspan="7"
      :reset-key="search"
      unit="запусков"
    >
      <template #title>
        <strong>Запуски</strong>
        <span class="list-count">{{ filteredRuns.length }} / {{ runs.length }}</span>
      </template>
      <template #filters>
        <input
          v-model="search"
          class="filter-input filter-search"
          type="search"
          placeholder="Поиск запусков"
          aria-label="Поиск запусков"
        />
      </template>
      <template #head>
        <th>Цель</th>
        <th>Тип</th>
        <th>Статус</th>
        <th>Проекты</th>
        <th>Длительность</th>
        <th>Запустил</th>
        <th class="load-actions-heading">Действия</th>
      </template>
      <template #default="{ rows }">
        <tr v-for="item in rows" :key="item.id">
          <td data-label="Цель">
            <strong>{{ item.target_name }}</strong>
            <small>{{ item.id }}</small>
          </td>
          <td data-label="Тип">{{ item.kind === "group" ? "группа" : "проект" }}</td>
          <td data-label="Статус">
            <span class="run-badge" :class="statusBadgeClass(item.status)">{{ statusLabel(item.status) }}</span>
          </td>
          <td data-label="Проекты">
            {{ (item.targets || []).filter((t) => t.status === "succeeded").length }} /
            {{ (item.targets || []).length }}
          </td>
          <td data-label="Длительность">{{ runDuration(item) }}</td>
          <td data-label="Запустил">{{ item.started_by_username || "—" }}</td>
          <td class="row-actions load-row-actions" data-label="">
            <div class="load-action-buttons">
              <AppTooltip v-if="isTerminal(item.status)" text="Повторить с текущими настройками">
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Повторить запуск"
                  :disabled="!canRetry(item)"
                  @click="guarded(() => retryRun(item))"
                >
                  <RotateCcw :size="16" :class="{ spinner: busyRun === item.id }" />
                </button>
              </AppTooltip>
              <AppTooltip text="Открыть запуск">
                <button class="icon-button" type="button" aria-label="Открыть лог" @click="openRunView(item)">
                  <History :size="16" />
                </button>
              </AppTooltip>
              <AppTooltip v-if="!isTerminal(item.status)" text="Остановить">
                <button
                  class="icon-button"
                  type="button"
                  aria-label="Остановить"
                  @click="guarded(() => requestStopRun(item))"
                >
                  <Square :size="16" />
                </button>
              </AppTooltip>
            </div>
          </td>
        </tr>
      </template>
      <template #empty>Запусков пока нет</template>
    </AppTablePanel>

    <Transition name="app-modal">
      <div v-if="settingsModalOpen" class="modal-backdrop">
        <form
          ref="settingsDialog"
          class="orchestration-config-dialog auth-user-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="gitlab-settings-title"
          @submit.prevent="guarded(submitSettings)"
        >
          <div class="preview-dialog-head">
            <h2 id="gitlab-settings-title">Подключение к GitLab</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="closeSettingsModal"
            >
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Адрес GitLab</span>
              <input v-model="settingsForm.base_url" autocomplete="off" placeholder="https://gitlab.example.com" />
            </label>
            <label>
              <span>Ветка-источник по умолчанию</span>
              <input v-model="settingsForm.source_branch" autocomplete="off" placeholder="master" />
            </label>
            <p class="auth-roles-hint">
              <KeyRound :size="14" />
              Токен каждый пользователь задаёт сам кнопкой «Мой токен».
            </p>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="closeSettingsModal">Отмена</button>
            <button class="primary-button" type="submit" :disabled="!settingsForm.base_url">
              <Save :size="16" />
              Сохранить
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="tokenModalOpen" class="modal-backdrop">
        <form
          ref="tokenDialog"
          class="orchestration-config-dialog auth-user-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="gitlab-token-title"
          @submit.prevent="guarded(submitToken)"
        >
          <div class="preview-dialog-head">
            <h2 id="gitlab-token-title">Мой токен GitLab</h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeTokenModal">
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Personal access token</span>
              <input
                v-model="tokenForm.token"
                autocomplete="new-password"
                type="password"
                :placeholder="token?.has_token ? 'Введите новый, чтобы заменить' : 'glpat-…'"
              />
            </label>
            <p class="auth-roles-hint">
              <KeyRound :size="14" />
              Нужны права api. Запуски пойдут в GitLab от вашего имени.
            </p>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button v-if="token?.has_token" class="danger-button" type="button" @click="removeToken">
              <Trash2 :size="16" />
              Удалить
            </button>
            <button class="text-button" type="button" @click="closeTokenModal">Отмена</button>
            <button class="primary-button" type="submit" :disabled="!tokenForm.token.trim()">
              <Save :size="16" />
              Сохранить
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="projectModalOpen" class="modal-backdrop">
        <form
          ref="projectDialog"
          class="orchestration-config-dialog gitlab-project-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="gitlab-project-title"
          @submit.prevent="guarded(submitProject)"
        >
          <div class="preview-dialog-head">
            <h2 id="gitlab-project-title">{{ editingProject ? "Изменить проект" : "Новый проект" }}</h2>
            <button
              class="icon-button modal-close-button"
              type="button"
              aria-label="Закрыть"
              @click="closeProjectModal"
            >
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <label>
              <span>Название</span>
              <input v-model="projectForm.name" autocomplete="off" placeholder="script-executor" />
            </label>
            <label>
              <span>ID или путь проекта в GitLab</span>
              <input v-model="projectForm.project_id" autocomplete="off" placeholder="1038" />
            </label>
            <label>
              <span>Ветка-источник</span>
              <AppBranchSelect
                v-model="projectForm.source_branch"
                :project-id="projectForm.project_id"
                :default-branch="defaultBranch"
                aria-label="Ветка-источник"
              />
            </label>
            <div class="gitlab-steps-editor">
              <span class="gitlab-steps-title">Manual-задачи — порядок запуска</span>
              <div v-for="(step, index) in projectForm.steps" :key="`step-${index}`" class="gitlab-step-row">
                <span class="gitlab-step-index">{{ index + 1 }}</span>
                <AppComboBox
                  :model-value="step"
                  :options="jobsFor(projectForm.project_id, projectForm.source_branch)"
                  placeholder="имя задачи"
                  aria-label="Manual-задача"
                  @update:model-value="(value: string) => (projectForm.steps[index] = value)"
                />
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Выше"
                  :disabled="index === 0"
                  @click="moveProjectStep(index, -1)"
                >
                  ↑
                </button>
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Ниже"
                  :disabled="index === projectForm.steps.length - 1"
                  @click="moveProjectStep(index, 1)"
                >
                  ↓
                </button>
                <button
                  class="icon-button tiny-action"
                  type="button"
                  aria-label="Убрать задачу"
                  @click="removeProjectStep(index)"
                >
                  <X :size="14" />
                </button>
              </div>
              <button class="text-button compact-action gitlab-step-add" type="button" @click="addProjectStep">
                <Plus :size="14" />
                Добавить задачу
              </button>
              <span v-if="jobsHint(projectForm.project_id, projectForm.source_branch)" class="inline-hint">
                {{ jobsHint(projectForm.project_id, projectForm.source_branch) }}
              </span>
            </div>
            <label class="gitlab-checkbox">
              <input v-model="projectForm.artifact" type="checkbox" />
              <span>Показать ссылку на артефакт последнего шага</span>
            </label>
            <p class="auth-roles-hint">
              <GitBranch :size="14" />
              Задачи проигрываются по порядку во временной ветке autodeploy-*, в конце она удаляется. Пусто — просто
              дождаться пайплайна.
            </p>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="closeProjectModal">Отмена</button>
            <button class="primary-button" type="submit" :disabled="!projectForm.name || !projectForm.project_id">
              <Save :size="16" />
              Сохранить
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="groupModalOpen" class="modal-backdrop">
        <form
          ref="groupDialog"
          class="orchestration-config-dialog gitlab-group-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="gitlab-group-title"
          @submit.prevent="guarded(submitGroup)"
        >
          <div class="preview-dialog-head">
            <h2 id="gitlab-group-title">{{ editingGroup ? "Изменить группу" : "Новая группа" }}</h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeGroupModal">
              <X :size="16" />
            </button>
          </div>
          <div class="orchestration-config-form">
            <div class="gitlab-group-base">
              <label>
                <span>Название</span>
                <input v-model="groupForm.name" autocomplete="off" placeholder="update_services" />
              </label>
              <label>
                <span>Описание</span>
                <input v-model="groupForm.description" autocomplete="off" placeholder="Все бэкенд-компоненты" />
              </label>
            </div>
            <div class="gitlab-group-mode">
              <label class="gitlab-checkbox">
                <input v-model="groupForm.sequential" type="checkbox" />
                <span>Строго по порядку</span>
              </label>
              <p class="inline-hint">
                {{
                  groupForm.sequential
                    ? "Следующий проект стартует после успешного предыдущего."
                    : "Независимые проекты — параллельно. Отдельные связи задаются ниже."
                }}
              </p>
            </div>

            <div class="gitlab-group-items">
              <div
                v-for="(item, index) in groupForm.items"
                :key="item.project_id"
                class="gitlab-group-item"
                :class="{ expanded: item.expanded }"
              >
                <div class="gitlab-group-item-head">
                  <div class="gitlab-group-item-title">
                    <strong
                      >{{ groupForm.sequential ? index + 1 + ". " : "" }}{{ projectName(item.project_id) }}</strong
                    >
                    <small>{{ dependencySummary(item) }} · {{ overrideSummary(item) }}</small>
                  </div>
                  <div class="gitlab-group-item-actions">
                    <button
                      class="icon-button tiny-action"
                      :class="{ active: item.expanded }"
                      type="button"
                      aria-label="Настройки проекта в группе"
                      :aria-expanded="item.expanded"
                      @click="item.expanded = !item.expanded"
                    >
                      <Settings2 :size="14" />
                    </button>
                    <template v-if="groupForm.sequential">
                      <button
                        class="icon-button tiny-action"
                        type="button"
                        aria-label="Выше"
                        :disabled="index === 0"
                        @click="moveGroupItem(index, -1)"
                      >
                        ↑
                      </button>
                      <button
                        class="icon-button tiny-action"
                        type="button"
                        aria-label="Ниже"
                        :disabled="index === groupForm.items.length - 1"
                        @click="moveGroupItem(index, 1)"
                      >
                        ↓
                      </button>
                    </template>
                    <button
                      class="icon-button tiny-action"
                      type="button"
                      aria-label="Убрать из группы"
                      @click="removeGroupItem(index)"
                    >
                      <X :size="14" />
                    </button>
                  </div>
                </div>

                <div v-if="!groupForm.sequential" class="gitlab-dependency-editor">
                  <span class="gitlab-dependency-label">Запускать после</span>
                  <div v-if="item.depends_on.length > 0" class="gitlab-dependency-chips">
                    <span v-for="dependency in item.depends_on" :key="dependency" class="gitlab-dependency-chip">
                      {{ projectName(dependency) }}
                      <button
                        type="button"
                        :aria-label="`Убрать зависимость ${projectName(dependency)}`"
                        @click="removeDependency(item, dependency)"
                      >
                        <X :size="12" />
                      </button>
                    </span>
                  </div>
                  <AppSelect
                    v-model="item.dependency_choice"
                    :options="dependencyOptions(item)"
                    :disabled="dependencyOptions(item).length === 0"
                    :placeholder="item.depends_on.length === 0 ? 'Без зависимостей' : 'Добавить зависимость…'"
                    aria-label="Добавить зависимость"
                    @change="addDependency(item)"
                  />
                </div>

                <div v-if="item.expanded" class="gitlab-group-item-settings">
                  <label>
                    <span>Ветка-источник для этой группы</span>
                    <AppBranchSelect
                      v-model="item.branch"
                      :project-id="projectGitlabId(item.project_id)"
                      :default-branch="projectDefaultBranch(item.project_id)"
                      aria-label="Ветка-источник в группе"
                    />
                  </label>
                  <label class="gitlab-checkbox">
                    <input v-model="item.override_steps" type="checkbox" />
                    <span>Свои задачи для этой группы</span>
                  </label>
                  <div v-if="item.override_steps" class="gitlab-steps-editor">
                    <div
                      v-for="(step, stepIndex) in item.steps"
                      :key="`item-step-${stepIndex}`"
                      class="gitlab-step-row"
                    >
                      <span class="gitlab-step-index">{{ stepIndex + 1 }}</span>
                      <AppComboBox
                        :model-value="step"
                        :options="jobsFor(projectGitlabId(item.project_id), item.branch)"
                        placeholder="имя задачи"
                        aria-label="Задача проекта в группе"
                        @update:model-value="(value: string) => (item.steps[stepIndex] = value)"
                      />
                      <button
                        class="icon-button tiny-action"
                        type="button"
                        aria-label="Выше"
                        :disabled="stepIndex === 0"
                        @click="moveGroupItemStep(item, stepIndex, -1)"
                      >
                        ↑
                      </button>
                      <button
                        class="icon-button tiny-action"
                        type="button"
                        aria-label="Ниже"
                        :disabled="stepIndex === item.steps.length - 1"
                        @click="moveGroupItemStep(item, stepIndex, 1)"
                      >
                        ↓
                      </button>
                      <button
                        class="icon-button tiny-action"
                        type="button"
                        aria-label="Убрать задачу"
                        @click="removeGroupItemStep(item, stepIndex)"
                      >
                        <X :size="14" />
                      </button>
                    </div>
                    <button
                      class="text-button compact-action gitlab-step-add"
                      type="button"
                      @click="addGroupItemStep(item)"
                    >
                      <Plus :size="14" />
                      Добавить задачу
                    </button>
                    <span v-if="jobsHint(projectGitlabId(item.project_id), item.branch)" class="inline-hint">
                      {{ jobsHint(projectGitlabId(item.project_id), item.branch) }}
                    </span>
                  </div>
                  <label>
                    <span>Ссылка на артефакты последней manual-задачи</span>
                    <AppSelect
                      v-model="item.artifact_mode"
                      :options="[
                        { value: 'inherit', label: 'Как в проекте' },
                        { value: 'show', label: 'Показывать' },
                        { value: 'hide', label: 'Не показывать' },
                      ]"
                      aria-label="Ссылка на артефакты в этой группе"
                    />
                  </label>
                </div>
              </div>
              <div v-if="groupForm.items.length === 0" class="empty-state">
                <Layers :size="18" />
                В группе пока нет проектов.
              </div>
            </div>

            <label>
              <span>Добавить проект</span>
              <AppSelect
                v-model="projectToAdd"
                :options="availableProjectOptions"
                :disabled="availableProjects.length === 0"
                placeholder="Выберите проект…"
                aria-label="Добавить проект"
                @change="addSelectedProject"
              />
            </label>
          </div>
          <div class="executor-deploy-dialog-actions">
            <button class="text-button" type="button" @click="closeGroupModal">Отмена</button>
            <button class="primary-button" type="submit" :disabled="!groupForm.name || groupForm.items.length === 0">
              <Save :size="16" />
              Сохранить
            </button>
          </div>
        </form>
      </div>
    </Transition>

    <Transition name="app-modal">
      <div v-if="runView" class="modal-backdrop">
        <div
          ref="runDialog"
          class="orchestration-config-dialog gitlab-run-dialog"
          role="dialog"
          aria-modal="true"
          aria-labelledby="gitlab-run-title"
        >
          <div class="preview-dialog-head">
            <h2 id="gitlab-run-title">
              {{ runView.target_name }}
              <span class="run-badge" :class="statusBadgeClass(runView.status)">{{ statusLabel(runView.status) }}</span>
              <span class="run-badge" :class="streamBadgeClass(streamState)">{{ streamBadgeLabel(streamState) }}</span>
            </h2>
            <button class="icon-button modal-close-button" type="button" aria-label="Закрыть" @click="closeRunView">
              <X :size="16" />
            </button>
          </div>

          <div class="gitlab-run-body">
            <div class="gitlab-run-meta">
              <span><Clock3 :size="14" /> {{ runDuration(runView) }}</span>
              <span>Запустил: {{ runView.started_by_username || "—" }}</span>
              <code v-if="selectedRunTarget?.branch" class="gitlab-mono">{{ selectedRunTarget.branch }}</code>
            </div>

            <div class="gitlab-run-workspace" :class="{ single: (runView.targets || []).length <= 1 }">
              <div
                v-if="(runView.targets || []).length > 1"
                class="gitlab-run-projects"
                role="group"
                aria-label="Проекты запуска"
              >
                <button
                  v-for="target in runView.targets || []"
                  :key="target.name"
                  class="gitlab-run-project"
                  :class="{ active: selectedRunProject === target.name }"
                  type="button"
                  :aria-pressed="selectedRunProject === target.name"
                  @click="selectedRunProject = target.name"
                >
                  <span class="gitlab-run-project-copy">
                    <strong>{{ target.name }}</strong>
                    <small>
                      {{
                        phaseLabel(target.phase) ||
                        (target.depends_on?.length
                          ? `после ${runDependencyNames(target.depends_on)}`
                          : `${target.done_steps} / ${(target.steps || []).length} шагов`)
                      }}
                    </small>
                  </span>
                  <span class="run-badge" :class="statusBadgeClass(target.status)">{{
                    statusLabel(target.status)
                  }}</span>
                </button>
              </div>

              <section class="gitlab-timeline-panel" aria-label="Стадии выбранного проекта">
                <div class="gitlab-timeline-head">
                  <div>
                    <strong>{{ selectedRunTarget?.name || runView.target_name }}</strong>
                    <small v-if="selectedRunTarget?.current_step">{{ selectedRunTarget.current_step }}</small>
                    <small v-else-if="selectedRunTarget?.phase">{{ phaseLabel(selectedRunTarget.phase) }}</small>
                  </div>
                  <span v-if="selectedRunTarget" class="run-badge" :class="statusBadgeClass(selectedRunTarget.status)">
                    {{ statusLabel(selectedRunTarget.status) }}
                  </span>
                </div>

                <ol v-if="selectedRunEvents.length > 0" class="gitlab-timeline">
                  <li
                    v-for="event in selectedRunEvents"
                    :key="event.id"
                    class="gitlab-timeline-event"
                    :class="statusBadgeClass(event.status)"
                  >
                    <span class="gitlab-timeline-marker" aria-hidden="true">
                      <CheckCircle2 v-if="event.status === 'succeeded'" :size="18" />
                      <XCircle v-else-if="event.status === 'failed'" :size="18" />
                      <AlertTriangle v-else-if="event.status === 'warning'" :size="18" />
                      <CircleDot v-else-if="event.status === 'cancelled' || event.status === 'skipped'" :size="18" />
                      <LoaderCircle v-else :size="18" class="spinner" />
                    </span>
                    <div class="gitlab-timeline-content">
                      <div class="gitlab-timeline-title">
                        <strong>{{ event.title }}</strong>
                        <time>{{ eventTime(event) }}</time>
                      </div>
                      <div v-if="event.detail" class="gitlab-timeline-detail">{{ event.detail }}</div>
                      <div class="gitlab-timeline-footer">
                        <span>{{ statusLabel(event.status) }}</span>
                        <span class="gitlab-timeline-duration"><Clock3 :size="13" /> {{ eventDuration(event) }}</span>
                        <a
                          v-if="event.url"
                          :href="event.url"
                          target="_blank"
                          rel="noreferrer"
                          :aria-label="`Открыть: ${event.title}`"
                        >
                          <ArrowDownToLine v-if="event.kind === 'artifact'" :size="14" />
                          <ExternalLink v-else :size="14" />
                          {{ event.kind === "artifact" ? "Скачать" : "Открыть" }}
                        </a>
                      </div>
                    </div>
                  </li>
                </ol>
                <div v-else class="empty-state gitlab-timeline-empty">
                  <History :size="20" />
                  <span>Для этого запуска есть только технический лог.</span>
                </div>
              </section>
            </div>

            <details class="gitlab-technical-log" :open="(runView.events || []).length === 0">
              <summary>
                <span>Технический лог</span>
                <span class="run-badge" :class="streamBadgeClass(streamState)">{{
                  streamBadgeLabel(streamState)
                }}</span>
              </summary>
              <pre class="run-log gitlab-run-log">{{ runLog || "лог пока пуст" }}</pre>
            </details>
          </div>

          <div class="executor-deploy-dialog-actions">
            <button
              v-if="isTerminal(runView.status)"
              class="text-button compact-action"
              type="button"
              :disabled="!canRetry(runView)"
              @click="guarded(() => retryRun(runView!))"
            >
              <RotateCcw :size="16" :class="{ spinner: busyRun === runView.id }" />
              Повторить
            </button>
            <button
              v-if="!isTerminal(runView.status)"
              class="text-button compact-action"
              type="button"
              @click="guarded(() => requestStopRun(runView!))"
            >
              <Square :size="16" />
              Остановить
            </button>
            <button class="primary-button" type="button" @click="closeRunView">Закрыть</button>
          </div>
        </div>
      </div>
    </Transition>
  </section>
</template>
