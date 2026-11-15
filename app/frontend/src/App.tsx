import { useCallback, useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import Folders from "./Folders";
import Conflicts from "./Conflicts";
import Settings from "./Settings";
import Setup from "./Setup";
import Home from "./Home";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import {
  ACTIVITY_LIMIT, Activity, Conflict, DaemonEvent, OVERALL_TEXT, Pair, Progress,
  DELETE_LIST_LIMIT, activityFromEvent, activityFromHistory, deleteCountText, formatBytes, guardFolders,
  guardStopped, overall, pairDetail,
  percent, relativeTime, stateText,
} from "./model";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

export default function App() {
  const [up, setUp] = useState<boolean | null>(null); // null: still connecting
  const [pairs, setPairs] = useState<Pair[]>([]);
  const [progress, setProgress] = useState<Record<string, Progress>>({});
  const [activity, setActivity] = useState<Activity[]>([]);
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const [error, setError] = useState("");
  // The command line (`--view conflicts --path /abs/file`) arrives in the URL query at first start
  // and as a "cloudferry:navigate" event when the app is already running.
  const startQuery = useRef(new URLSearchParams(window.location.search));
  const [view, setView] = useState<"status" | "conflicts" | "settings">(
    startQuery.current.get("view") === "conflicts" ? "conflicts" : "status");
  const [focusPath, setFocusPath] = useState(startQuery.current.get("path") ?? "");
  const [foldersOf, setFoldersOf] = useState<string | null>(null);
  const [conflicts, setConflicts] = useState<Conflict[]>([]);
  const [now, setNow] = useState(Date.now());
  const loaded = useRef(false);
  // The first-run flow (or "sign in again"): pair "" means a folder is added first.
  const [setup, setSetup] = useState<{ pair: string; mode: "first" | "signin" } | null>(null);
  const [setupDismissed, setSetupDismissed] = useState(false);
  const [statusLoaded, setStatusLoaded] = useState(false);
  // Which linked pairs are home-mode pairs (D-048): they get the new main screen. Unknown until asked.
  const [homeMode, setHomeMode] = useState<Record<string, boolean>>({});
  const linkedKey = pairs.filter((p) => p.linked).map((p) => p.name).join("\n");

  const refresh = useCallback(async () => {
    try {
      const st = await Service.GetStatus();
      setPairs(st.pairs ?? []);
      setStatusLoaded(true);
      setUp(true);
      setConflicts((await Service.GetConflicts("")) ?? []);
      const page = await Service.History({ pair: "", kind: "", q: "", before: 0, limit: ACTIVITY_LIMIT });
      const items = (page.entries ?? []).map(activityFromHistory).filter((a): a is Activity => a !== null);
      setActivity((cur) => {
        // Live items we already have win over the stored copy of the same thing.
        const live = cur.filter((a) => !a.key.startsWith("h"));
        return [...live, ...items].slice(0, ACTIVITY_LIMIT);
      });
    } catch (e) {
      setUp(false);
    }
  }, []);

  useEffect(() => {
    const offDaemon = Events.On("cloudferry:daemon", (ev: any) => {
      const isUp = !!ev.data?.up;
      setUp(isUp);
      if (isUp) refresh();
      else setProgress({});
    });
    const offNav = Events.On("cloudferry:navigate", (ev: any) => {
      if (ev.data?.view !== "conflicts") return;
      setError("");
      setView("conflicts");
      setFocusPath(ev.data.path ?? "");
      refresh();
    });
    const offEvent = Events.On("cloudferry:event", (ev: any) => {
      const e = ev.data as DaemonEvent;
      if (e.kind === "state") {
        const p = e.data as Pair;
        if ((p.conflicts?.length ?? 0) > 0 && p.state !== "syncing") {
          Service.GetConflicts("").then((c) => setConflicts(c ?? []), () => {});
        }
        setPairs((cur) => {
          const i = cur.findIndex((x) => x.name === p.name);
          return i < 0 ? [...cur, p] : cur.map((x, j) => (j === i ? p : x));
        });
        if (p.state !== "syncing") setProgress(({ [p.name]: _, ...rest }) => rest);
      } else if (e.kind === "progress") {
        setProgress((cur) => ({ ...cur, [e.pair]: e.data as Progress }));
      } else {
        const a = activityFromEvent(e);
        if (a) setActivity((cur) => [a, ...cur].slice(0, ACTIVITY_LIMIT));
      }
    });
    if (!loaded.current) {
      loaded.current = true;
      refresh();
    }
    const tick = setInterval(() => setNow(Date.now()), 15000);
    return () => {
      offDaemon();
      offNav();
      offEvent();
      clearInterval(tick);
    };
  }, [refresh]);

  const act = async (pair: string, f: () => Promise<unknown>) => {
    setBusy((b) => ({ ...b, [pair]: true }));
    setError("");
    try {
      await f();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy((b) => ({ ...b, [pair]: false }));
    }
  };

  useEffect(() => {
    if (up !== true) return;
    for (const name of linkedKey.split("\n").filter((n) => n && !(n in homeMode))) {
      Service.HomeFolders(name).then(
        (l) => setHomeMode((m) => ({ ...m, [name]: l.home_mode })),
        () => setHomeMode((m) => ({ ...m, [name]: false })));
    }
  }, [up, linkedKey, homeMode]);

  // First run: nothing is set up, or a folder is not linked yet.
  useEffect(() => {
    if (up !== true || !statusLoaded || setup || setupDismissed) return;
    if (pairs.length === 0) setSetup({ pair: "", mode: "first" });
    else {
      const unlinked = pairs.find((p) => !p.linked);
      if (unlinked) setSetup({ pair: unlinked.name, mode: "first" });
    }
  }, [up, statusLoaded, pairs, setup, setupDismissed]);

  const closeSetup = () => { setSetup(null); refresh(); };
  const cancelSetup = () => { setSetup(null); setSetupDismissed(true); };

  const reloadConflicts = useCallback(async () => {
    try {
      setConflicts((await Service.GetConflicts("")) ?? []);
    } catch (e) {
      setError(errText(e));
    }
  }, []);

  // The conflict whose original or copy is the file the file manager pointed at, if any.
  const match = focusPath === "" ? undefined : conflicts.find((c) => {
    const local = pairs.find((p) => p.name === c.pair)?.local.replace(/\/+$/, "");
    return local !== undefined && [c.path, c.copy].some((r) => `${local}/${r}` === focusPath);
  });
  const highlight = match ? `${match.pair}/${match.copy}` : "";
  const state = overall(up, pairs);
  const homePairs = pairs.filter((p) => p.linked && homeMode[p.name] === true);
  const otherPairs = pairs.filter((p) => !(p.linked && homeMode[p.name] === true));
  const deciding = pairs.some((p) => p.linked && !(p.name in homeMode)); // still asking which kind
  const showCard = (p: Pair) => (
    <PairCard key={p.name} pair={p} progress={progress[p.name]} busy={!!busy[p.name]} now={now} act={act}
      conflicts={conflicts.filter((c) => c.pair === p.name).length} showConflicts={() => setView("conflicts")}
      openSetup={(mode) => setSetup({ pair: p.name, mode })} openFolders={() => setFoldersOf(p.name)} />
  );

  // First run and "sign in again" use the whole window.
  if (up === true && setup) {
    return (
      <main className="wide">
        <Setup key={setup.pair + setup.mode} pair={setup.pair} mode={setup.mode} existing={pairs.map((p) => p.name)}
          onClose={closeSetup} onCancel={cancelSetup} />
      </main>
    );
  }

  return (
    <main>
      {(homePairs.length === 0 || up !== true) && (
        <header className={`banner ${state}`}>
          <h1>{OVERALL_TEXT[state]}</h1>
          {up === true && pairs.length > 0 && (
            <button onClick={() => act("", () => Service.SyncAll())}>Sync all now</button>
          )}
        </header>
      )}

      {up === false && (
        <section className="hint">
          <p>The CloudFerry background service is not running. Start it in a terminal with</p>
          <p><code>cloudferry run</code></p>
          <p>or keep it running in the background with <code>cloudferry service install</code>.</p>
          <p className="muted">This window will update by itself as soon as it starts.</p>
        </section>
      )}

      {up === true && (
        <nav className="tabs" aria-label="Sections">
          {([["status", "Status"], ["conflicts", `Conflicts${conflicts.length > 0 ? ` (${conflicts.length})` : ""}`], ["settings", "Settings"]] as const).map(([v, label]) => (
            <button key={v} className={view === v ? "tab on" : "tab"} aria-current={view === v ? "page" : undefined} onClick={() => { setError(""); setView(v); }}>{label}</button>
          ))}
        </nav>
      )}

      {error && <p className="error" role="alert">{error}</p>}

      {up === true && view === "conflicts" && (
        <Conflicts conflicts={conflicts} highlight={highlight} now={now} reload={reloadConflicts} setError={setError} />
      )}
      {up === true && view === "settings" && <Settings setError={setError} />}

      {view === "status" && up === true && pairs.length === 0 && (
        <section className="empty">
          <p>Nothing is set up yet.</p>
          <button className="primary" onClick={() => { setSetupDismissed(false); setSetup({ pair: "", mode: "first" }); }}>Connect to iCloud</button>
        </section>
      )}

      {view === "status" && up === true && deciding && <p className="muted working"><span className="spinner" aria-hidden="true" /> Loading…</p>}

      {view === "status" && up === true && !deciding && homePairs.map((p) => (
        <Home key={p.name} pair={p} progress={progress[p.name]} busy={!!busy[p.name]} now={now} act={act}
          conflicts={conflicts.filter((c) => c.pair === p.name).length} showConflicts={() => setView("conflicts")}
          openSetup={(mode) => setSetup({ pair: p.name, mode })}>
          {guardStopped(p) && <DeletePanel pair={p} busy={!!busy[p.name]} act={act} />}
        </Home>
      ))}

      {view === "status" && up === true && !deciding && foldersOf && otherPairs.some((p) => p.name === foldersOf) && (
        <Folders key={foldersOf} pair={foldersOf} onClose={() => setFoldersOf(null)} />
      )}

      {view === "status" && up === true && !deciding && !foldersOf && otherPairs.map(showCard)}

      {view === "status" && <section>
        <h2>Recent activity</h2>
        {activity.length === 0 ? (
          <p className="muted">Nothing yet.</p>
        ) : (
          <ul className="activity">
            {activity.map((a) => (
              <li key={a.key} className={a.kind}>
                <span className="when">{relativeTime(a.time, now)}</span>
                <span className="what">{a.text}</span>
                <span className="pair">{a.pair}</span>
              </li>
            ))}
          </ul>
        )}
      </section>}
    </main>
  );
}

function PairCard(props: {
  pair: Pair; progress?: Progress; busy: boolean; now: number;
  conflicts: number; showConflicts: () => void; openSetup: (mode: "first" | "signin") => void;
  openFolders: () => void;
  act: (pair: string, f: () => Promise<unknown>) => void;
}) {
  const { pair: p, progress, busy, now, act, conflicts, showConflicts, openSetup, openFolders } = props;
  const pct = percent(progress);
  const detail = pairDetail(p);
  return (
    <article className={`card ${p.state}`}>
      <div className="title">
        <h2>{p.name}</h2>
        <span className={`pill ${p.state}`}>{stateText(p.state)}</span>
      </div>
      <p className="paths">{p.local} <span aria-label="syncs with">↔</span> {p.remote}</p>
      {detail && <p className="detail">{detail}</p>}
      {p.state === "syncing" && (
        <div className="progress">
          <progress max={100} value={pct ?? undefined} />
          <span className="muted">
            {progress
              ? `${pct === null ? "" : pct + "% · "}${formatBytes(progress.bytes)}${progress.total_bytes > 0 ? " of " + formatBytes(progress.total_bytes) : ""}${progress.file ? " · " + progress.file : ""}`
              : "Starting…"}
          </span>
        </div>
      )}
      {guardStopped(p) && <DeletePanel pair={p} busy={busy} act={act} />}
      <p className="meta">
        Last sync: {relativeTime(p.last_sync, now)} · {p.pending} change{p.pending === 1 ? "" : "s"} waiting
      </p>
      <div className="buttons">
        <button disabled={busy || p.paused || !p.linked || p.state === "syncing"} onClick={() => act(p.name, () => Service.SyncNow(p.name))}>Sync now</button>
        {p.paused ? (
          <button disabled={busy} onClick={() => act(p.name, () => Service.Resume(p.name))}>Resume</button>
        ) : (
          <button disabled={busy} onClick={() => act(p.name, () => Service.Pause(p.name))}>Pause</button>
        )}
        <button onClick={() => act(p.name, () => Service.OpenFolder(p.name))}>Open folder</button>
        {p.linked && <button onClick={openFolders}>Folders…</button>}
        {p.web_url && <button onClick={() => act(p.name, () => Service.OpenInCloud(p.name))}>Open in iCloud</button>}
        {p.state === "auth-required" && <button className="link warn" onClick={() => openSetup("signin")}>Sign in again</button>}
        {!p.linked && <button className="link warn" onClick={() => openSetup("first")}>Finish setup</button>}
        {conflicts > 0 && <button className="link warn" onClick={showConflicts}>Conflicts ({conflicts})</button>}
      </div>
    </article>
  );
}

/** Shown when the delete guard stopped a pair. Nothing is ever confirmed automatically or remembered. */
function DeletePanel(props: {
  pair: Pair; busy: boolean; act: (pair: string, f: () => Promise<unknown>) => void;
}) {
  const { pair: p, busy, act } = props;
  const [asking, setAsking] = useState(false);
  const names = p.would_delete ?? [];
  const count = deleteCountText(names.length);
  const folders = guardFolders(names);
  const where = folders.length > 0
    ? `in ${folders.length === 1 ? "the folder" : "the folders"} ${folders.join(", ")} of "${p.name}"`
    : `in "${p.name}"`;
  const shown = names.slice(0, DELETE_LIST_LIMIT);
  return (
    <div className="guard" role="region" aria-label="Deletes waiting for your decision">
      <p><strong>{count} would be deleted {where}.</strong> Nothing has been deleted.</p>
      {names.length > 0 && (
        <ul className="guard-list">
          {shown.map((n) => <li key={n}>{n}</li>)}
          {names.length > shown.length && <li className="muted">…and {names.length - shown.length} more</li>}
        </ul>
      )}
      <p className="muted">Deleted files on this computer go to CloudFerry's trash; files deleted in iCloud go to iCloud's Recently Deleted.</p>
      {!asking ? (
        <div className="buttons">
          <button disabled={busy} onClick={() => act(p.name, () => Service.OpenFolder(p.name))}>Review in folder</button>
          <button className="link warn" disabled={busy} onClick={() => setAsking(true)}>Allow these deletes…</button>
        </div>
      ) : (
        <div className="confirm" role="alertdialog">
          <p>Allow deleting {count} {where}? CloudFerry will run one sync now. Later stops will ask again.</p>
          <div className="buttons">
            <button className="link warn" disabled={busy}
              onClick={() => { setAsking(false); act(p.name, () => Service.ConfirmDeletes(p.name)); }}>Yes, allow {count} to be deleted</button>
            <button disabled={busy} onClick={() => setAsking(false)}>Cancel</button>
          </div>
        </div>
      )}
    </div>
  );
}
