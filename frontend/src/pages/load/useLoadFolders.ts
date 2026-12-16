import { computed, ref, watch, type Ref } from "vue";
import {
  createLoadJobFolder,
  deleteLoadJobFolder,
  getLoadJobFolders,
  moveLoadJobs,
  renameLoadJobFolder,
} from "../../shared/api/load-jobs";
import type { GeneratorJobSummary, LoadJobFolder } from "../../shared/api/types";

export const NO_FOLDER = 0;

export type FolderStats = {
  total: number;
  running: number;
  failed: number;
  planned: number;
  errors: number;
};

export type LoadRow =
  | { kind: "folder"; key: string; folder: LoadJobFolder; stats: FolderStats; open: boolean }
  | { kind: "job"; key: string; job: GeneratorJobSummary; folderID: number };

const COLLAPSED_KEY = "epsgen.load.collapsed-folders";

function readCollapsed() {
  try {
    const raw = window.localStorage.getItem(COLLAPSED_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : [];
    return new Set(Array.isArray(parsed) ? parsed.filter((id): id is number => Number.isInteger(id)) : []);
  } catch {
    return new Set<number>();
  }
}

function writeCollapsed(ids: Set<number>) {
  try {
    window.localStorage.setItem(COLLAPSED_KEY, JSON.stringify([...ids]));
  } catch {
    return;
  }
}

function byName(left: { name: string }, right: { name: string }) {
  return left.name.localeCompare(right.name, "ru", { numeric: true, sensitivity: "base" });
}

export function folderStats(jobs: GeneratorJobSummary[]): FolderStats {
  return jobs.reduce<FolderStats>(
    (acc, job) => {
      acc.total += 1;
      if (job.running) acc.running += 1;
      if (job.verdict && !job.verdict.passed) acc.failed += 1;
      acc.planned += job.planned_rate || 0;
      acc.errors += job.errors || 0;
      return acc;
    },
    { total: 0, running: 0, failed: 0, planned: 0, errors: 0 }
  );
}

export function useLoadFolders(options: {
  jobs: Ref<GeneratorJobSummary[]>;
  visibleJobs: Ref<GeneratorJobSummary[]>;
  filtering: Ref<boolean>;
}) {
  const folders = ref<LoadJobFolder[]>([]);
  const collapsed = ref<Set<number>>(readCollapsed());
  const draggedJob = ref<number | null>(null);
  const dropFolder = ref<number | null>(null);
  let lastReload = 0;

  const sortedFolders = computed(() => folders.value.slice().sort(byName));
  const folderByID = computed(() => new Map(folders.value.map((folder) => [folder.id, folder])));

  function jobFolder(job: GeneratorJobSummary) {
    const id = job.folder_id || NO_FOLDER;
    return folderByID.value.has(id) ? id : NO_FOLDER;
  }

  const jobsByFolder = computed(() => {
    const grouped = new Map<number, GeneratorJobSummary[]>();
    options.jobs.value.forEach((job) => {
      const id = jobFolder(job);
      grouped.set(id, [...(grouped.get(id) || []), job]);
    });
    return grouped;
  });

  const rows = computed<LoadRow[]>(() => {
    const visible = options.visibleJobs.value;
    const jobRow = (job: GeneratorJobSummary, folderID: number): LoadRow => ({
      kind: "job",
      key: `job-${job.id}`,
      job,
      folderID,
    });
    if (folders.value.length === 0) return visible.map((job) => jobRow(job, NO_FOLDER));
    const matched = new Map<number, GeneratorJobSummary[]>();
    visible.forEach((job) => {
      const id = jobFolder(job);
      matched.set(id, [...(matched.get(id) || []), job]);
    });
    const result: LoadRow[] = [];
    sortedFolders.value.forEach((folder) => {
      const inside = matched.get(folder.id) || [];
      if (options.filtering.value && inside.length === 0) return;
      const open = options.filtering.value || !collapsed.value.has(folder.id);
      result.push({
        kind: "folder",
        key: `folder-${folder.id}`,
        folder,
        stats: folderStats(jobsByFolder.value.get(folder.id) || []),
        open,
      });
      if (open) inside.forEach((job) => result.push(jobRow(job, folder.id)));
    });
    (matched.get(NO_FOLDER) || []).forEach((job) => result.push(jobRow(job, NO_FOLDER)));
    return result;
  });

  async function reload() {
    lastReload = Date.now();
    folders.value = (await getLoadJobFolders()).items;
  }

  watch(options.jobs, (jobs) => {
    const stale = jobs.some((job) => job.folder_id && !folderByID.value.has(job.folder_id));
    if (stale && Date.now() - lastReload > 10_000) void reload().catch(() => undefined);
  });

  function toggle(id: number) {
    const next = new Set(collapsed.value);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    collapsed.value = next;
    writeCollapsed(next);
  }

  async function create(name: string) {
    const folder = (await createLoadJobFolder(name)).item;
    folders.value = [...folders.value, folder];
    return folder;
  }

  async function rename(id: number, name: string) {
    const folder = (await renameLoadJobFolder(id, name)).item;
    folders.value = folders.value.map((item) => (item.id === id ? folder : item));
    return folder;
  }

  async function remove(id: number) {
    await deleteLoadJobFolder(id);
    folders.value = folders.value.filter((item) => item.id !== id);
    options.jobs.value = options.jobs.value.map((job) =>
      job.folder_id === id ? { ...job, folder_id: undefined } : job
    );
    if (collapsed.value.has(id)) toggle(id);
  }

  async function move(folderID: number, jobIDs: number[]) {
    const moved = (await moveLoadJobs(folderID, jobIDs)).moved;
    const ids = new Set(jobIDs);
    options.jobs.value = options.jobs.value.map((job) =>
      ids.has(job.id) ? { ...job, folder_id: folderID || undefined } : job
    );
    return moved;
  }

  function startDrag(job: GeneratorJobSummary, event: DragEvent) {
    draggedJob.value = job.id;
    if (event.dataTransfer) {
      event.dataTransfer.effectAllowed = "move";
      event.dataTransfer.setData("text/plain", String(job.id));
    }
  }

  function hoverDrop(folderID: number, event: DragEvent) {
    if (draggedJob.value === null) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = "move";
    if (dropFolder.value !== folderID) dropFolder.value = folderID;
  }

  function endDrag() {
    draggedJob.value = null;
    dropFolder.value = null;
  }

  function takeDrop(folderID: number) {
    const id = draggedJob.value;
    endDrag();
    if (id === null) return null;
    const job = options.jobs.value.find((item) => item.id === id);
    if (!job || jobFolder(job) === folderID) return null;
    return job;
  }

  return {
    folders: sortedFolders,
    folderByID,
    jobsByFolder,
    rows,
    collapsed,
    draggedJob,
    dropFolder,
    jobFolder,
    reload,
    toggle,
    create,
    rename,
    remove,
    move,
    startDrag,
    hoverDrop,
    endDrag,
    takeDrop,
  };
}
