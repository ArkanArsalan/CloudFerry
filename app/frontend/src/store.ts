// App state: what the daemon says (status, folders, conflicts, recent activity) kept fresh by events.
import { useCallback, useEffect, useRef, useState } from "react";
import { api, Config, Conflict, HomeFolderList, Pair, UpdateState } from "./api";
import { DaemonEvent, Progress, ROOT_KEY } from "./model";
import { Act, actFromEvent, actFromHistory } from "./view";
import { errText } from "./ui";
import { cloudLabel, shortCloud } from "./cloud";
import { moving } from "./Stages";
import { capToasts, toastTtl } from "./toast";
import { eventOrder, running, takeView, trackWaited, updatedToast, versionText, windowMove } from "./updateModel";

export const RECENT = 10;

/** A short message at the bottom of the window that goes away by itself. */
export interface Toast { id: number; tone: "ok" | "info" | "bad"; text: string }

/** The "Sign in again" dialog that is open: for which pair, and what to do after it. */
export interface SignInAsk { pair: string; after?: () => void; note?: string }

/** The app's own update (FR-48): its state, and whether its window is open. */
export interface Updates {
  /** null until the app answered. */
  state: UpdateState | null;
  /** This run of the update had to wait for a sync. */
  waited: boolean;
  open: boolean;
  /** Why StartUpdate was refused, "" otherwise. */
  error: string;
  /** StartUpdate is on its way. */
  starting: boolean;
  /** Opens the window on the current state. */
  show: () => void;
  close: () => void;
  /** Starts (or starts again) the update and opens its window. */
  start: () => Promise<void>;
}

export interface Store {
  updates: Updates;
  up: boolean | null;
  loaded: boolean;
  pairs: Pair[];
  home: Pair | undefined;
  legacy: Pair[];
  version: string;
  progress: Record<string, Progress>;
  recent: Act[];
  conflicts: Conflict[];
  list: HomeFolderList | null;
  listErr: string;
  config: Config | null;
  now: number;
  epoch: number;
  error: string;
  setError: (m: string) => void;
  notice: string;
  setNotice: (m: string) => void;
  busy: boolean;
  toasts: Toast[];
  toast: (text: string, tone?: Toast["tone"]) => void;
  dismissToast: (id: number) => void;
  /** Tell the toasts that the user stopped this folder himself (no "stopped" toast for it). */
  userStopped: (key: string) => void;
  nav: { view: string; path: string; n: number };
  signIn: SignInAsk | null;
  openSignIn: (pair: string, opts?: Omit<SignInAsk, "pair">) => void;
  closeSignIn: () => void;
  refresh: () => Promise<void>;
  reloadFolders: () => Promise<void>;
  reloadConflicts: () => Promise<void>;
  /** Runs an action: one at a time per call site, errors shown as the page error. */
  act: (f: () => Promise<unknown>) => Promise<boolean>;
}

export function useStore(): Store {
  const [up, setUp] = useState<boolean | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [pairs, setPairs] = useState<Pair[]>([]);
  const [version, setVersion] = useState("");
  const [progress, setProgress] = useState<Record<string, Progress>>({});
  const [recent, setRecent] = useState<Act[]>([]);
  const [conflicts, setConflicts] = useState<Conflict[]>([]);
  const [list, setList] = useState<HomeFolderList | null>(null);
  const [listErr, setListErr] = useState("");
  const [config, setConfig] = useState<Config | null>(null);
  const [now, setNow] = useState(Date.now());
  const [epoch, setEpoch] = useState(0);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const toastId = useRef(0);
  const prevStates = useRef<Record<string, string> | null>(null);
  const stopped = useRef(new Set<string>());
  const [nav, setNav] = useState({ view: "", path: "", n: 0 });
  const homeName = useRef("");
  const [signIn, setSignIn] = useState<SignInAsk | null>(null);
  const openSignIn = useCallback((pair: string, opts?: Omit<SignInAsk, "pair">) => setSignIn({ pair, ...opts }), []);
  const closeSignIn = useCallback(() => setSignIn(null), []);
  // The cloud of each pair, for the words of its activity.
  const clouds = useRef<Record<string, string>>({});
  const cloudOf = useCallback((pair: string) => shortCloud(clouds.current[pair] ?? cloudLabel(undefined)), []);
  const refreshRef = useRef<() => void>(() => {});

  const home = pairs.find((p) => p.home_mode && p.linked);
  const legacy = pairs.filter((p) => !p.home_mode);
  homeName.current = home?.name ?? "";
  clouds.current = Object.fromEntries(pairs.map((p) => [p.name, cloudLabel(p)]));

  const dismissToast = useCallback((id: number) => setToasts((cur) => cur.filter((t) => t.id !== id)), []);
  const toast = useCallback((text: string, tone: Toast["tone"] = "ok") => {
    const id = ++toastId.current;
    setToasts((cur) => capToasts([...cur, { id, tone, text }]));
    const ttl = toastTtl(tone);
    if (ttl !== null) window.setTimeout(() => dismissToast(id), ttl);
  }, [dismissToast]);
  const userStopped = useCallback((key: string) => { stopped.current.add(key); }, []);
  const { updates, onUpdate, loadUpdate, showView, resetUpdate } = useUpdates(toast);

  const reloadConflicts = useCallback(async () => {
    try { setConflicts(await api.listConflicts()); } catch (e) { setError(errText(e)); }
  }, []);

  const reloadFolders = useCallback(async () => {
    if (!homeName.current) return;
    try {
      setList(await api.listFolders(homeName.current));
      setListErr("");
    } catch (e) {
      setListErr(errText(e));
      refreshRef.current(); // a sign-in error flags the pair: show "Sign in again"
    }
  }, []);

  const refresh = useCallback(async () => {
    try {
      const st = await api.getStatus();
      setPairs(st.pairs ?? []);
      clouds.current = Object.fromEntries((st.pairs ?? []).map((p: Pair) => [p.name, cloudLabel(p)]));
      setVersion(st.daemon?.version ?? "");
      setUp(true);
      setLoaded(true);
      api.listConflicts().then(setConflicts, () => {});
      api.getConfig().then(setConfig, () => {});
      api.listHistory({ pair: "", kind: "", q: "", before: 0, limit: RECENT + 10 }).then((pg) => {
        const items = pg.entries.map((e) => actFromHistory(e, cloudOf(e.pair))).filter((a): a is Act => a !== null);
        setRecent((cur) => [...cur.filter((a) => a.key.startsWith("e")), ...items].slice(0, RECENT));
      }, () => {});
    } catch {
      setUp(false);
      setLoaded(true);
    }
  }, [cloudOf]);
  refreshRef.current = refresh;

  useEffect(() => {
    const off = api.subscribe({
      onDaemon(isUp) {
        setUp(isUp);
        if (isUp) refresh();
        else setProgress({});
      },
      onEvent(ev: DaemonEvent) {
        if (ev.kind === "state") {
          const p = ev.data as Pair;
          setPairs((cur) => (cur.some((x) => x.name === p.name) ? cur.map((x) => (x.name === p.name ? p : x)) : [...cur, p]));
          if (p.state !== "syncing") setProgress(({ [p.name]: _, ...rest }) => rest);
          if ((p.conflicts?.length ?? 0) > 0 && p.state !== "syncing") api.listConflicts().then(setConflicts, () => {});
        } else if (ev.kind === "progress") {
          if ((ev.data as { phase?: string })?.phase === "transfer") return; // a Cloud tab transfer, not a sync
          setProgress((cur) => ({ ...cur, [ev.pair]: ev.data as Progress }));
        } else {
          const a = actFromEvent(ev, cloudOf(ev.pair));
          if (a) setRecent((cur) => [a, ...cur].slice(0, RECENT));
        }
      },
      onUpdate,
      onNavigate(view, path) {
        showView(view);
        setError("");
        setNav((n) => ({ view, path, n: n.n + 1 }));
        refresh();
      },
      onReset() {
        setLoaded(false);
        setUp(null);
        setPairs([]);
        setList(null);
        setProgress({});
        setRecent([]);
        setConflicts([]);
        setError("");
        setNotice("");
        setToasts([]);
        setSignIn(null);
        prevStates.current = null;
        setEpoch((n) => n + 1);
        resetUpdate();
        showView(api.dev!.start().view ?? "");
        loadUpdate();
        refresh();
      },
    });
    // The view the app was started with (`/?view=…`); mock states name theirs.
    showView(api.dev?.start().view ?? new URLSearchParams(window.location.search).get("view") ?? "");
    // After subscribe: the event that follows the look-up of the version must not be missed.
    loadUpdate();
    refresh();
    const tick = setInterval(() => setNow(Date.now()), 15000);
    return () => { off(); clearInterval(tick); };
  }, [refresh, cloudOf, onUpdate, loadUpdate, showView, resetUpdate]);

  // The folder list follows the home pair: read it again when the pair changes state or finishes a sync.
  const key = home ? `${home.name}|${home.state}|${home.last_sync}` : "";
  useEffect(() => { if (key) reloadFolders(); else setList(null); }, [key, reloadFolders, epoch]);

  // Toasts for what the daemon did on its own: a check finished, a first sync finished, a stop with a problem.
  useEffect(() => {
    if (!list) { prevStates.current = null; return; }
    const cur: Record<string, string> = {};
    const notes: Record<string, string> = {};
    for (const f of list.folders ?? []) { cur[f.name] = f.state; notes[f.name] = f.note ?? ""; }
    if (list.root_files) { cur[ROOT_KEY] = list.root_files.state; notes[ROOT_KEY] = list.root_files.note ?? ""; }
    const prev = prevStates.current;
    prevStates.current = cur;
    if (!prev) return;
    for (const [k, st] of Object.entries(cur)) {
      const was = prev[k];
      if (!was || was === st) continue;
      const name = k === ROOT_KEY ? "Files in your home folder" : k;
      const checkWas = was === "check_queued" || was === "checking";
      const linkWas = was === "queued" || was === "linking";
      if (st === "checked" && checkWas) toast(`${name} is checked. Review it and press Start.`, "info");
      else if (st === "on" && linkWas) toast(`${name}: the first sync is finished.`, "ok");
      else if (st === "off" && (checkWas || linkWas || was === "checked") && !stopped.current.has(k)) {
        toast(`${name} stopped: ${notes[k] || "something went wrong. Nothing was deleted."}`, "bad");
      }
      stopped.current.delete(k);
    }
  }, [list, toast]);

  // While a check or a first link runs, or sizes are still counted, ask again every few seconds.
  const settingUp = !!list && [...(list.folders ?? []), ...(list.root_files ? [list.root_files] : [])].some((f) => moving(f.state));
  const counting = !!list && (list.folders ?? []).some((f) => f.size_bytes < 0);
  useEffect(() => {
    if (!settingUp && !counting) return;
    const t = setInterval(reloadFolders, settingUp ? 2000 : 5000);
    return () => clearInterval(t);
  }, [settingUp, counting, reloadFolders]);

  const act = useCallback(async (f: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    try {
      await f();
      return true;
    } catch (e) {
      setError(errText(e));
      refreshRef.current(); // a sign-in error flags the pair: show "Sign in again"
      return false;
    } finally {
      setBusy(false);
    }
  }, []);

  return {
    up, loaded, pairs, home, legacy, version, progress, recent, conflicts, list, listErr, config, now, epoch, error, setError,
    notice, setNotice, busy, toasts, toast, dismissToast, userStopped, nav, refresh, reloadFolders, reloadConflicts, act,
    signIn, openSignIn, closeSignIn, updates,
  };
}

/** Set once the "updated" toast was shown: a reload of the window keeps it, the next start does not. */
const TOASTED = "cloudferry-updated-toast";

function useUpdates(toast: Store["toast"]) {
  const [state, setState] = useState<UpdateState | null>(null);
  const [waited, setWaited] = useState(false);
  const [open, setOpen] = useState(false);
  const [error, setError] = useState("");
  const [starting, setStarting] = useState(false);
  const last = useRef<UpdateState | null>(null);
  const [order] = useState(eventOrder);
  const wantWindow = useRef(false);
  const wantToast = useRef(false);

  const say = useCallback((s: UpdateState | null) => {
    const text = updatedToast(wantToast.current, s, sessionStorage.getItem(TOASTED));
    if (!text) return;
    wantToast.current = false;
    sessionStorage.setItem(TOASTED, versionText(s!.current));
    toast(text);
  }, [toast]);

  const openWanted = useCallback((s: UpdateState | null) => {
    const view = takeView(wantWindow.current, s);
    wantWindow.current = view.wanted;
    if (view.open) setOpen(true);
  }, []);

  const apply = useCallback((next: UpdateState) => {
    const prev = last.current;
    last.current = next;
    setState(next);
    setWaited((w) => trackWaited(w, next.phase));
    if (next.phase !== prev?.phase) setError("");
    const move = windowMove(prev, next);
    if (move) setOpen(move === "open");
    openWanted(next);
    say(next);
  }, [say, openWanted]);

  const onUpdate = useCallback((s: UpdateState) => { order.event(); apply(s); }, [apply, order]);

  const load = useCallback(() => {
    const newest = order.ask();
    api.updateState().then((s) => { if (newest()) apply(s); }, () => {});
  }, [apply, order]);

  const showView = useCallback((view: string) => {
    if (view === "updated") {
      wantToast.current = true;
      say(last.current);
    } else if (view === "update") {
      wantWindow.current = true;
      openWanted(last.current);
    }
  }, [say, openWanted]);

  const reset = useCallback(() => {
    last.current = null;
    wantWindow.current = false;
    wantToast.current = false;
    sessionStorage.removeItem(TOASTED); // only the mock starts over
    setState(null);
    setWaited(false);
    setOpen(false);
    setError("");
    setStarting(false);
  }, []);

  // The window of the app is shown again (tray, second launch) while an update runs.
  useEffect(() => {
    const shown = () => {
      if (document.visibilityState === "visible" && last.current && running(last.current.phase)) setOpen(true);
    };
    document.addEventListener("visibilitychange", shown);
    return () => document.removeEventListener("visibilitychange", shown);
  }, []);

  const start = useCallback(async () => {
    setOpen(true);
    setError("");
    setStarting(true);
    try {
      await api.startUpdate();
    } catch (e) {
      setError(errText(e));
    } finally {
      setStarting(false);
    }
  }, []);

  const show = useCallback(() => setOpen(true), []);
  const close = useCallback(() => { setOpen(false); setError(""); }, []);

  return {
    updates: { state, waited, open, error, starting, show, close, start } as Updates,
    onUpdate, loadUpdate: load, showView, resetUpdate: reset,
  };
}
