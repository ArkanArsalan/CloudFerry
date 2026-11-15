import { ReactNode, useCallback, useEffect, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import type { HomeFolderList, LinkPreview } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import FolderRows, { ROOT_KEY, counting, progressText, settingUp } from "./FolderRows";
import { OVERALL_TEXT, Overall, Pair, Progress, overall, pairDetail, percent, relativeTime } from "./model";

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
  const detail = pairDetail(p);

  // The folder list lives here: the hero and the folder rows both show first links that run in the daemon.
  const [list, setList] = useState<HomeFolderList | null>(null);
  const [listErr, setListErr] = useState("");
  const load = useCallback(async () => {
    try {
      setList(await Service.HomeFolders(p.name));
      setListErr("");
    } catch (e) {
      setListErr(errText(e));
    }
  }, [p.name]);
  // Reload when the pair changes state (a sync or a link finished, a folder was added elsewhere).
  useEffect(() => { load(); }, [load, p.state, p.last_sync]);
  const folders = list?.folders ?? [];
  const root = list?.root_files ?? null;
  const unknownSizes = counting(folders);
  const queue = [...(root ? [{ key: ROOT_KEY, name: "the files in your home folder", state: root.state, progress: root.progress }] : []),
    ...folders.map((f) => ({ key: f.name, name: f.name, state: f.state, progress: f.progress }))].filter((i) => settingUp(i.state));
  const linking = queue.find((i) => i.state === "linking") ?? queue[0];
  const linkProgress: Progress | undefined = linking
    ? (progress?.phase === "link" && (progress.folder || ROOT_KEY) === linking.key ? progress : linking.progress ?? undefined)
    : undefined;
  // Sizes still being counted, or a link running: ask again every few seconds.
  useEffect(() => {
    if (!unknownSizes && queue.length === 0) return;
    const t = setInterval(load, queue.length > 0 ? 2000 : 5000);
    return () => clearInterval(t);
  }, [unknownSizes, queue.length, load]);
  const pct = percent(linking ? linkProgress : progress);
  const heroText = linking ? `Setting up ${linking.name}…` : HERO_TEXT[state] ?? OVERALL_TEXT[state];

  return (
    <>
      <section className={`hero ${state}`} aria-live="polite">
        <div className="hero-icon" aria-hidden="true">{HERO_ICON[state]}</div>
        <div className="hero-text">
          <h1>{heroText}</h1>
          {p.state === "syncing" ? (
            <div className="progress">
              <progress max={100} value={pct ?? undefined} aria-label={linking ? "Setup progress" : "Sync progress"} />
              <span className="muted">
                {progressText(linking ? linkProgress : progress)}
                {linking && queue.length > 1 ? ` · ${queue.length - 1} more waiting` : ""}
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
      {p.linked && <HomeFolderSwitches pair={p} list={list} load={load} loadErr={listErr} />}
    </>
  );
}

/** Switch on = preview + confirm; switch off = confirm that nothing is deleted. */
function HomeFolderSwitches(props: { pair: Pair; list: HomeFolderList | null; load: () => Promise<void>; loadErr: string }) {
  const { pair, list, load } = props;
  const [msg, setMsg] = useState("");
  const [note, setNote] = useState("");
  const [working, setWorking] = useState("");
  const [onFor, setOnFor] = useState<{ key: string; preview: LinkPreview } | null>(null);
  const [offFor, setOffFor] = useState<string | null>(null);
  const [cloud, setCloud] = useState("Fedora Link");

  useEffect(() => {
    const r = pair.remote;
    if (r && r.indexOf(":") >= 0) setCloud(r.slice(r.indexOf(":") + 1));
  }, [pair.remote]);
  const folders = list?.folders ?? [];
  const root = list?.root_files ?? null;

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
    run(`Starting ${label(onFor!.key)}…`, async () => {
      const { key, preview: pv } = onFor!;
      if (key === ROOT_KEY) await Service.HomeFilesApply(pair.name, pv.token);
      else await Service.HomeFolderApply(pair.name, key, pv.token);
      setOnFor(null);
      setNote(`Setting up ${label(key)} in the background. You can close this window; it keeps going.`);
    });

  const cancel = (k: string) =>
    run(`Stopping ${label(k)}…`, async () => {
      if (k === ROOT_KEY) await Service.HomeFilesCancel(pair.name);
      else await Service.HomeFolderCancel(pair.name, k);
      setNote(`Stopped setting up ${label(k)}. Nothing was deleted; switching it on again continues safely.`);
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
      {(msg || props.loadErr) && <p className="error" role="alert">{msg || props.loadErr}</p>}
      {note && <p className="ok" role="status">{note}</p>}
      {working && <p className="working"><span className="spinner" aria-hidden="true" /> {working}</p>}
      <FolderRows folders={folders} root={root} isOn={(k) => !!isOn(k)} disabled={(k) => (k === ROOT_KEY ? disabled : lockedFolder(k))}
        extra={extra} onCancel={cancel}
        onToggle={(k, next) => { setNote(""); setMsg(""); setOnFor(null); setOffFor(null); if (next) preview(k); else setOffFor(k); }} />
      {list && folders.length === 0 && !root && <p className="muted">There are no folders in your home folder to sync.</p>}
    </section>
  );
}
