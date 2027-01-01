// The real data layer: the Wails bridge (bindings) and its events.
import { Events } from "@wailsio/runtime";
import * as S from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import type { Api, CloudEdit, CloudJob, Handlers } from "./api";
import { ROOT_KEY } from "./model";
import type { DaemonEvent } from "./model";
import type { UpdateState } from "./updateModel";

const isRoot = (k: string) => k === ROOT_KEY;

export function realApi(): Api {
  return {
    mode: "real",
    platform: () => S.Platform(),
    getStatus: () => S.GetStatus(),
    syncNow: (p) => S.SyncNow(p),
    syncAll: () => S.SyncAll(),
    pause: async (p) => { await S.Pause(p); },
    resume: async (p) => { await S.Resume(p); },
    pauseAll: () => S.PauseAll(),
    resumeAll: () => S.ResumeAll(),
    confirmDeletes: (p) => S.ConfirmDeletes(p),
    listFolders: (p) => S.HomeFolders(p),
    checkFolder: async (p, k, mode) => { await (isRoot(k) ? S.HomeFilesCheck(p, mode) : S.HomeFolderCheck(p, k, mode)); },
    applyFolder: async (p, k, token) => { await (isRoot(k) ? S.HomeFilesApply(p, token) : S.HomeFolderApply(p, k, token)); },
    cancelFolder: async (p, k) => { await (isRoot(k) ? S.HomeFilesCancel(p) : S.HomeFolderCancel(p, k)); },
    folderOff: async (p, k) => { await (isRoot(k) ? S.HomeFilesOff(p) : S.HomeFolderOff(p, k)); },
    renameCloudFolder: async (p, name) => { await S.CloudFolderRename(p, name); },
    switchCloudFolder: async (p, name) => { await S.CloudFolderSwitch(p, name); },
    listConflicts: async () => (await S.GetConflicts("")) ?? [],
    resolveConflict: (r) => S.ResolveConflict(r),
    listHistory: async (f) => {
      const page = await S.History(f);
      return { entries: page.entries ?? [], next_before: page.next_before };
    },
    listCloud: async (p, path) => { const l = await S.CloudList(p, path); return { ...l, entries: l.entries ?? [] }; },
    cloudStartJob: async (p, req) => (await S.CloudStartJob(p, req)) as CloudJob,
    cloudJobs: async (p) => ((await S.CloudJobs(p)) ?? []) as CloudJob[],
    cloudCancelJob: async (p, id) => { await S.CloudCancelJob(p, id); },
    cloudOpen: async (p, path) => { await S.CloudOpen(p, path); },
    showLocal: async (p, path) => { await S.ShowLocal(p, path); },
    pickFolder: (title) => S.PickFolder(title),
    pickFiles: async (title) => (await S.PickFiles(title)) ?? [],
    cloudMkdir: async (p, path) => { await S.CloudMkdir(p, path); },
    cloudRename: async (p, path, name) => { await S.CloudRename(p, path, name); },
    cloudMove: async (p, paths, dest, conflict) => { await S.CloudMove(p, paths, dest, conflict); },
    cloudDeletePreview: (p, paths) => S.CloudDeletePreview(p, paths),
    cloudDelete: async (p, token) => { await S.CloudDelete(p, token); },
    cloudEdits: async (p) => ((await S.CloudEdits(p)) ?? []) as CloudEdit[],
    cloudUploadEdit: async (p, id) => (await S.CloudUploadEdit(p, id)) as CloudJob,
    cloudDiscardEdit: async (p, id) => { await S.CloudDiscardEdit(p, id); },
    onFilesDropped: (cb) => Events.On("files-dropped", (ev: any) => cb(ev.data)),
    listTrash: async () => (await S.GetTrash("")) ?? [],
    restoreTrash: (p, runId, path) => S.RestoreTrash(p, runId, path),
    getConfig: () => S.GetConfig(),
    addPair: (r) => S.AddPair(r),
    loginCancel: (p) => S.LoginCancel(p),
    openAuthURL: (url) => S.OpenAuthURL(url),
    switchProvider: (p, provider) => S.SwitchProvider(p, provider),
    setProviderKey: (p, id, secret) => S.SetProviderKey(p, id, secret),
    openGoogleKeyGuide: () => S.OpenGoogleKeyGuide(),
    getStartup: () => S.GetStartup(),
    setStartup: (on) => S.SetStartup(on),
    loginStart: (p, r) => S.LoginStart(p, r),
    loginContinue: (p, r) => S.LoginContinue(p, r),
    signOut: (p) => S.SignOut(p),
    openFolder: (p) => S.OpenFolder(p),
    openInCloud: (p) => S.OpenInCloud(p),
    openConfigFile: () => S.OpenConfigFile(),
    openProjectPage: () => S.OpenProjectPage(),
    updateState: async () => (await S.UpdateState()) as UpdateState,
    checkUpdate: async () => (await S.CheckUpdate()) as UpdateState,
    startUpdate: async () => { await S.StartUpdate(); },
    updateNow: async () => { await S.UpdateNow(); },
    cancelUpdate: async () => { await S.CancelUpdate(); },
    openUpdatePage: async () => { await S.OpenUpdatePage(); },
    subscribe(h: Handlers) {
      const offs = [
        Events.On("cloudferry:daemon", (ev: any) => h.onDaemon(!!ev.data?.up)),
        Events.On("cloudferry:event", (ev: any) => h.onEvent(ev.data as DaemonEvent)),
        Events.On("cloudferry:update", (ev: any) => h.onUpdate(ev.data as UpdateState)),
        Events.On("cloudferry:navigate", (ev: any) => h.onNavigate(ev.data?.view ?? "", ev.data?.path ?? "")),
      ];
      return () => offs.forEach((off) => off());
    },
  };
}
