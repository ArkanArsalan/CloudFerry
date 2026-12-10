// The real data layer: the Wails bridge (bindings) and its events.
import { Events } from "@wailsio/runtime";
import * as S from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import type { Api, Handlers } from "./api";
import { ROOT_KEY } from "./model";
import type { DaemonEvent } from "./model";

const isRoot = (k: string) => k === ROOT_KEY;

export function realApi(): Api {
  return {
    mode: "real",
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
    listTrash: async () => (await S.GetTrash("")) ?? [],
    restoreTrash: (p, runId, path) => S.RestoreTrash(p, runId, path),
    getConfig: () => S.GetConfig(),
    addPair: (r) => S.AddPair(r),
    loginCancel: (p) => S.LoginCancel(p),
    openAuthURL: (url) => S.OpenAuthURL(url),
    switchProvider: (p, provider) => S.SwitchProvider(p, provider),
    getStartup: () => S.GetStartup(),
    setStartup: (on) => S.SetStartup(on),
    loginStart: (p, r) => S.LoginStart(p, r),
    loginContinue: (p, r) => S.LoginContinue(p, r),
    signOut: (p) => S.SignOut(p),
    openFolder: (p) => S.OpenFolder(p),
    openInCloud: (p) => S.OpenInCloud(p),
    openConfigFile: () => S.OpenConfigFile(),
    openProjectPage: () => S.OpenProjectPage(),
    subscribe(h: Handlers) {
      const offs = [
        Events.On("cloudferry:daemon", (ev: any) => h.onDaemon(!!ev.data?.up)),
        Events.On("cloudferry:event", (ev: any) => h.onEvent(ev.data as DaemonEvent)),
        Events.On("cloudferry:navigate", (ev: any) => h.onNavigate(ev.data?.view ?? "", ev.data?.path ?? "")),
      ];
      return () => offs.forEach((off) => off());
    },
  };
}
