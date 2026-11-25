// The one data layer of the app. Screens only import `api` from here.
// Two implementations: the real one (Wails bridge, real.ts) and a mock (mock.ts) that
// is chosen ONLY when the URL has ?mock=<state> (never by guessing, so the real app
// can never show demo data by mistake).
import type {
  AddPairRequest, CheckInfo, CloudEntry, CloudListing, Config, Conflict, HistoryEntry, HistoryFilter, HomeFolderInfo, HomeFolderList, HomeRootFiles, LinkPreview,
  LoginContinueRequest, LoginStartRequest, LoginStep, Pair, ResolveRequest, Status, TrashItem,
} from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import type { DaemonEvent } from "./model";
import { realApi } from "./real";
import { mockApi } from "./mock";

export type {
  AddPairRequest, CheckInfo, CloudEntry, CloudListing, Config, Conflict, HistoryEntry, HistoryFilter, HomeFolderInfo, HomeFolderList, HomeRootFiles, LinkPreview,
  LoginStep, Pair, ResolveRequest, Status, TrashItem,
};

/** Key of the "files directly in your home folder" row in the folder functions. */
export { ROOT_KEY } from "./model";

export interface HistoryPage {
  entries: HistoryEntry[];
  next_before: number; // 0 on the last page
}

export interface Handlers {
  /** The daemon came (true) or went (false). */
  onDaemon(up: boolean): void;
  /** One event of the daemon's stream. */
  onEvent(ev: DaemonEvent): void;
  /** The command line or the file manager asked for a view (for example conflicts). */
  onNavigate(view: string, path: string): void;
  /** Mock only: the developer switched the state, load everything again. */
  onReset(): void;
}

export type Tab = "status" | "cloud" | "activity" | "conflicts" | "trash" | "settings";
export type SetupStep = "welcome" | "cloud" | "signin" | "twofa" | "choose";

/** What a mock state asks the shell to show first (never set by the real api). */
export interface MockStart {
  tab?: Tab;
  step?: SetupStep;
  loading?: boolean;
  signinError?: string;
  twofaError?: string;
  signInDialog?: boolean;
  /** Opens a dialog on a folder row at first paint (screenshots). */
  dialog?: { kind: "quick" | "review"; key: string };
}

export interface Api {
  mode: "real" | "mock";
  getStatus(): Promise<Status>;
  syncNow(pair: string): Promise<void>;
  syncAll(): Promise<void>;
  pause(pair: string): Promise<void>;
  resume(pair: string): Promise<void>;
  pauseAll(): Promise<void>;
  resumeAll(): Promise<void>;
  confirmDeletes(pair: string): Promise<void>;
  /** The folders of the home folder; ROOT_KEY is the files directly in it (list.root_files). */
  listFolders(pair: string): Promise<HomeFolderList>;
  /** Queues the background check (D-049); mode "full" or "quick" (only when quick_offered). */
  checkFolder(pair: string, key: string, mode: "full" | "quick"): Promise<void>;
  /** Start of a checked folder: queues the first sync with the token of its check result. */
  applyFolder(pair: string, key: string, token: string): Promise<void>;
  /** Cancels a folder in any in-between state (check queued, checking, checked, queued, linking). */
  cancelFolder(pair: string, key: string): Promise<void>;
  folderOff(pair: string, key: string): Promise<void>;
  /** Renames the iCloud folder (D-054). Rejects with an Error whose message says why; code "rename_unsupported" suggests switching. */
  renameCloudFolder(pair: string, name: string): Promise<void>;
  /** Uses another iCloud folder (D-054): created if missing, merged after a check if it exists. */
  switchCloudFolder(pair: string, name: string): Promise<void>;
  listConflicts(): Promise<Conflict[]>;
  resolveConflict(r: ResolveRequest): Promise<void>;
  listHistory(f: HistoryFilter): Promise<HistoryPage>;
  /** One folder of the whole iCloud Drive, read-only (cloud/list, D-056); path is relative to the drive root, "" = root. */
  listCloud(pair: string, path: string): Promise<CloudListing>;
  listTrash(): Promise<TrashItem[]>;
  restoreTrash(pair: string, runId: string, path: string): Promise<string>;
  getConfig(): Promise<Config>;
  addPair(r: AddPairRequest): Promise<Pair>;
  loginStart(pair: string, r: LoginStartRequest): Promise<LoginStep>;
  loginContinue(pair: string, r: LoginContinueRequest): Promise<LoginStep>;
  /** Removes the saved iCloud sign-in and pauses the pair; nothing is deleted (D-053). */
  signOut(pair: string): Promise<Pair>;
  openFolder(pair: string): Promise<void>;
  openInCloud(pair: string): Promise<void>;
  openConfigFile(): Promise<void>;
  openProjectPage(): Promise<void>;
  subscribe(h: Handlers): () => void;
  /** Mock only. */
  dev?: {
    states: { id: string; label: string }[];
    current(): string;
    set(id: string): void;
    start(): MockStart;
  };
}

const params = new URLSearchParams(window.location.search);

/** The real bridge by default; the mock only with ?mock=<state>. */
export const api: Api = params.has("mock") ? mockApi(params.get("mock") || "ok") : realApi();
