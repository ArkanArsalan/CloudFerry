import { useCallback, useEffect, useRef, useState } from "react";
import { Events } from "@wailsio/runtime";
import Conflicts from "./Conflicts";
import Settings from "./Settings";
import * as Service from "../bindings/github.com/bezon/cloudferry/app/internal/bridge/service.js";
import {
  ACTIVITY_LIMIT, Activity, Conflict, DaemonEvent, OVERALL_TEXT, Pair, Progress,
  activityFromEvent, activityFromHistory, formatBytes, overall, pairDetail,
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
  const [view, setView] = useState<"status" | "conflicts" | "settings">("status");
  const [conflicts, setConflicts] = useState<Conflict[]>([]);
  const [now, setNow] = useState(Date.now());
  const loaded = useRef(false);

  const refresh = useCallback(async () => {
    try {
      const st = await Service.GetStatus();
      setPairs(st.pairs ?? []);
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

  const reloadConflicts = useCallback(async () => {
    try {
      setConflicts((await Service.GetConflicts("")) ?? []);
    } catch (e) {
      setError(errText(e));
    }
  }, []);

  const state = overall(up, pairs);
  return (
    <main>
      <header className={`banner ${state}`}>
        <h1>{OVERALL_TEXT[state]}</h1>
        {up === true && pairs.length > 0 && (
          <button onClick={() => act("", () => Service.SyncAll())}>Sync all now</button>
        )}
      </header>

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
        <Conflicts conflicts={conflicts} now={now} reload={reloadConflicts} setError={setError} />
      )}
      {up === true && view === "settings" && <Settings setError={setError} />}

      {view === "status" && up === true && pairs.length === 0 && <p className="muted">No folders are set up yet.</p>}

      {view === "status" && up === true && pairs.map((p) => (
        <PairCard key={p.name} pair={p} progress={progress[p.name]} busy={!!busy[p.name]} now={now} act={act}
          conflicts={conflicts.filter((c) => c.pair === p.name).length} showConflicts={() => setView("conflicts")} />
      ))}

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
  conflicts: number; showConflicts: () => void;
  act: (pair: string, f: () => Promise<unknown>) => void;
}) {
  const { pair: p, progress, busy, now, act, conflicts, showConflicts } = props;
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
        {p.web_url && <button onClick={() => act(p.name, () => Service.OpenInCloud(p.name))}>Open in iCloud</button>}
        {conflicts > 0 && <button className="link warn" onClick={showConflicts}>Conflicts ({conflicts})</button>}
      </div>
    </article>
  );
}
