import { ReactNode, useCallback, useEffect, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import type { HomeFolderList, LinkPreview } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import FolderRows, { ROOT_KEY, counting } from "./FolderRows";
import { OVERALL_TEXT, Overall, Pair, Progress, formatBytes, overall, pairDetail, percent, relativeTime } from "./model";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

const HERO_TEXT: Partial<Record<Overall, string>> = { ok: "Synced", syncing: "Syncing…", attention: "Needs attention" };
const HERO_ICON: Record<string, string> = { ok: "✓", syncing: "⟳", attention: "!", offline: "…", paused: "⏸", down: "×" };

/** The main screen of a home-mode pair: status hero and the folder switches (D-048). */
export default function Home(props: {
  pair: Pair; progress?: Progress; busy: boolean; now: number; conflicts: number;
  act: (pair: string, f: () => Promise<unknown>) => void;
  showConflicts: () => void; openSetup: (mode: "first" | "signin") => void;
  children?: ReactNode; // the delete-confirmation panel
}) {
  const { pair: p, progress, busy, now, act, conflicts, showConflicts, openSetup } = props;
  const state = overall(true, [p]);
  const pct = percent(progress);
  const detail = pairDetail(p);

  return (
    <>
      <section className={`hero ${state}`} aria-live="polite">
        <div className="hero-icon" aria-hidden="true">{HERO_ICON[state]}</div>
        <div className="hero-text">
          <h1>{HERO_TEXT[state] ?? OVERALL_TEXT[state]}</h1>
          {p.state === "syncing" ? (
            <div className="progress">
              <progress max={100} value={pct ?? undefined} aria-label="Sync progress" />
              <span className="muted">
                {progress
                  ? `${pct === null ? "" : pct + "% · "}${formatBytes(progress.bytes)}${progress.total_bytes > 0 ? " of " + formatBytes(progress.total_bytes) : ""}${progress.file ? " · " + progress.file : ""}`
                  : "Starting…"}
              </span>
            </div>
          ) : (
            <p className="muted">
              {detail || `Last synced ${relativeTime(p.last_sync, now)}${p.pending > 0 ? ` · ${p.pending} change${p.pending === 1 ? "" : "s"} waiting` : ""}`}
            </p>
          )}
        </div>
        <div className="hero-actions">
          {p.state === "auth-required" && <button className="primary" onClick={() => openSetup("signin")}>Sign in again</button>}
          {!p.linked && <button className="primary" onClick={() => openSetup("first")}>Finish setup</button>}
          {conflicts > 0 && <button onClick={showConflicts}>Conflicts ({conflicts})</button>}
          <button disabled={busy || p.paused || !p.linked || p.state === "syncing"} onClick={() => act(p.name, () => Service.SyncNow(p.name))}>Sync now</button>
          {p.paused
            ? <button disabled={busy} onClick={() => act(p.name, () => Service.Resume(p.name))}>Resume</button>
            : <button disabled={busy} onClick={() => act(p.name, () => Service.Pause(p.name))}>Pause</button>}
        </div>
      </section>
      {props.children}
      {p.linked && <HomeFolderSwitches pair={p} />}
    </>
  );
}

/** Switch on = preview + confirm; switch off = confirm that nothing is deleted. */
function HomeFolderSwitches(props: { pair: Pair }) {
  const { pair } = props;
  const [list, setList] = useState<HomeFolderList | null>(null);
  const [msg, setMsg] = useState("");
  const [note, setNote] = useState("");
  const [working, setWorking] = useState("");
  const [onFor, setOnFor] = useState<{ key: string; preview: LinkPreview } | null>(null);
  const [offFor, setOffFor] = useState<string | null>(null);
  const [cloud, setCloud] = useState("Fedora Link");

  const load = useCallback(async () => {
    try {
      setList(await Service.HomeFolders(pair.name));
    } catch (e) {
      setMsg(errText(e));
    }
  }, [pair.name]);

  // Reload when the pair changes state (a sync finished, a folder was added elsewhere).
  useEffect(() => { load(); }, [load, pair.state, pair.last_sync]);
  useEffect(() => {
    const r = pair.remote;
    if (r && r.indexOf(":") >= 0) setCloud(r.slice(r.indexOf(":") + 1));
  }, [pair.remote]);
  // Sizes still being counted: ask again every few seconds.
  const folders = list?.folders ?? [];
  const root = list?.root_files ?? null;
  const unknownSizes = counting(folders);
  useEffect(() => {
    if (!unknownSizes) return;
    const t = setInterval(load, 5000);
    return () => clearInterval(t);
  }, [unknownSizes, load]);

  const label = (k: string) => (k === ROOT_KEY ? "the files in your home folder" : k);
  const isOn = (k: string) => (k === ROOT_KEY ? root?.state === "on" : folders.find((f) => f.name === k)?.state === "on");

  const run = async (what: string, f: () => Promise<void>) => {
    setWorking(what);
    setMsg("");
    try {
      await f();
    } catch (e) {
      setMsg(errText(e));
    } finally {
      setWorking("");
    }
    await load();
  };

  const preview = (k: string) =>
    run(`Checking ${label(k)} against iCloud. Nothing is copied yet; you confirm next.`, async () => {
      setNote("");
      const pv = k === ROOT_KEY ? await Service.HomeFilesPreview(pair.name) : await Service.HomeFolderPreview(pair.name, k);
      setOnFor({ key: k, preview: pv });
    });

  const apply = () =>
    run(`Switching on ${label(onFor!.key)}. This can take a while…`, async () => {
      const { key, preview: pv } = onFor!;
      if (key === ROOT_KEY) await Service.HomeFilesApply(pair.name, pv.token);
      else await Service.HomeFolderApply(pair.name, key, pv.token);
      setOnFor(null);
      setNote(`Now syncing ${label(key)}.`);
    });

  const off = () =>
    run(`Switching off ${label(offFor!)}…`, async () => {
      const key = offFor!;
      if (key === ROOT_KEY) await Service.HomeFilesOff(pair.name);
      else await Service.HomeFolderOff(pair.name, key);
      setOffFor(null);
      setNote(`Stopped syncing ${label(key)}. Nothing was deleted, here or in iCloud.`);
    });

  const disabled = !!working;
  const lockedFolder = (k: string) => disabled || (!isOn(k) && !!folders.find((f) => f.name === k)?.reason);

  const extra = (k: string) => (
    <>
      {onFor?.key === k && (
        <div className="confirm" role="alertdialog" aria-label={`Switch on ${label(k)}`}>
          <p>Switching on <strong>{label(k)}</strong> would:</p>
          {onFor.preview.upload_count + onFor.preview.download_count + onFor.preview.rename_count === 0
            ? <p className="muted">Change nothing: both sides are already the same ({onFor.preview.identical} identical files).</p>
            : (
              <div className="totals small">
                <div><b>{onFor.preview.upload_count}</b><span>to upload</span></div>
                <div><b>{onFor.preview.download_count}</b><span>to download</span></div>
                <div><b>{onFor.preview.rename_count}</b><span>kept twice</span></div>
              </div>
            )}
          <p className="muted">Nothing is deleted.</p>
          <div className="buttons">
            <button className="primary" disabled={disabled} onClick={apply}>Switch on</button>
            <button disabled={disabled} onClick={() => setOnFor(null)}>Cancel</button>
          </div>
        </div>
      )}
      {offFor === k && (
        <div className="confirm" role="alertdialog" aria-label={`Switch off ${label(k)}`}>
          <p>Stop syncing <strong>{label(k)}</strong>? Nothing is deleted: the files stay on this computer and in iCloud, they just stop syncing.</p>
          <div className="buttons">
            <button className="primary" disabled={disabled} onClick={off}>Switch off</button>
            <button disabled={disabled} onClick={() => setOffFor(null)}>Cancel</button>
          </div>
        </div>
      )}
    </>
  );

  return (
    <section className="folders-card">
      <h2>Folders</h2>
      <p className="muted">Folders in your home folder synced with "{cloud}" in iCloud Drive. Switch one off at any time; nothing is deleted.</p>
      {msg && <p className="error" role="alert">{msg}</p>}
      {note && <p className="ok" role="status">{note}</p>}
      {working && <p className="working"><span className="spinner" aria-hidden="true" /> {working}</p>}
      <FolderRows folders={folders} root={root} isOn={(k) => !!isOn(k)} disabled={(k) => (k === ROOT_KEY ? disabled : lockedFolder(k))}
        extra={extra}
        onToggle={(k, next) => { setNote(""); setMsg(""); setOnFor(null); setOffFor(null); if (next) preview(k); else setOffFor(k); }} />
      {list && folders.length === 0 && !root && <p className="muted">There are no folders in your home folder to sync.</p>}
    </section>
  );
}
