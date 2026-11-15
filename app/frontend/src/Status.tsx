import { useEffect, useRef, useState } from "react";
import { api, LinkPreview, Pair, ROOT_KEY, Tab } from "./api";
import type { HomeFolderInfo } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import { Bar, Dialog, Empty, Notice, Skeleton, Spinner, Toggle, errText } from "./ui";
import { Icon, folderIcon } from "./icons";
import { PreviewBody } from "./Preview";
import DeleteGuard from "./DeleteGuard";
import { SignInDialog } from "./SignIn";
import { PairCard } from "./Legacy";
import { formatBytes, guardFolders, guardStopped, percent, relativeTime } from "./model";
import { Act, Banner as BannerData, bannerFor, whenText } from "./view";
import { progressText, sizeText } from "./FolderRows";
import { Store } from "./store";

const BANNER_ICON: Record<string, string> = {
  ok: "check-circle", syncing: "sync", pending: "list", paused: "pause", offline: "offline", retrying: "warning",
  keyring: "lock", signin: "user", "needs-you": "alert", error: "alert",
};

const ROOT_LABEL = "Files in your home folder";

/** Bytes per second between two progress readings, or null. */
function useSpeed(bytes: number | undefined): string | null {
  const last = useRef<{ b: number; t: number } | null>(null);
  const [speed, setSpeed] = useState<number | null>(null);
  useEffect(() => {
    if (bytes === undefined) { last.current = null; setSpeed(null); return; }
    const t = Date.now();
    if (!last.current) { last.current = { b: bytes, t }; return; }
    if (t - last.current.t < 1500) return; // too close together to say anything
    if (bytes > last.current.b) setSpeed(((bytes - last.current.b) / (t - last.current.t)) * 1000);
    last.current = { b: bytes, t };
  }, [bytes]);
  return speed && speed > 0 ? `${formatBytes(speed)}/s` : null;
}

function BannerView(props: {
  b: BannerData; store: Store; pairs: Pair[]; onReview: () => void; onSignIn: () => void;
}) {
  const { b, store, pairs } = props;
  const prog = b.progress;
  const pct = percent(prog);
  const speed = useSpeed(prog?.bytes);
  const allPaused = pairs.length > 0 && pairs.every((p) => p.paused);
  const syncing = b.kind === "syncing";
  return (
    <section className={`banner ${b.tone}`} aria-live="polite">
      <span className={`banner-icon ${syncing ? "spin" : ""}`}><Icon name={BANNER_ICON[b.kind]} size={26} /></span>
      <div className="banner-text">
        <h1>{b.title}</h1>
        {b.detail && <p className="muted">{b.detail}</p>}
        {syncing && (
          <div className="banner-progress">
            <Bar value={pct} label={b.linking ? "Setup progress" : "Sync progress"} />
            <p className="muted">
              {prog ? progressText(prog) : "Starting…"}
              {speed ? ` · ${speed}` : ""}
            </p>
          </div>
        )}
      </div>
      <div className="banner-actions">
        {b.action === "signin" && <button className="primary" onClick={props.onSignIn}>Sign in again</button>}
        {b.action === "review" && <button className="primary danger-fill" onClick={props.onReview}>Review</button>}
        <button disabled={store.busy || allPaused || syncing || b.kind === "signin"} onClick={() => store.act(() => api.syncAll())}>
          <Icon name="sync" size={16} /> Sync now
        </button>
        {allPaused
          ? <button disabled={store.busy} onClick={() => store.act(() => api.resumeAll())}><Icon name="play" size={16} /> Resume</button>
          : <button disabled={store.busy || b.kind === "signin"} onClick={() => store.act(() => api.pauseAll())}><Icon name="pause" size={16} /> Pause</button>}
      </div>
    </section>
  );
}

interface Chip { tone: "ok" | "info" | "warn" | "bad" | "off"; label: string; icon?: string }

function chipFor(f: HomeFolderInfo | { state: string; outcome: string; where?: string; name: string }, home: Pair, needsYou: boolean, file: string): Chip {
  if (needsYou) return { tone: "bad", label: "Needs you", icon: "alert" };
  if (f.state === "queued") return { tone: "warn", label: "Waiting", icon: "pause" };
  if (f.state === "linking") return { tone: "info", label: "Syncing", icon: "sync" };
  if (f.state === "off") return { tone: "off", label: "Off" };
  if (f.where === "none") return { tone: "warn", label: "Missing", icon: "warning" };
  if (home.paused) return { tone: "warn", label: "Paused", icon: "pause" };
  if (home.state === "syncing" && file && file.startsWith(f.name + "/")) return { tone: "info", label: "Syncing", icon: "sync" };
  if (home.state === "pending") return { tone: "warn", label: "Waiting", icon: "pause" };
  return { tone: "ok", label: "Synced", icon: "check" };
}

function FolderList(props: { store: Store; home: Pair }) {
  const { store, home } = props;
  const { list, listErr } = store;
  const [onFor, setOnFor] = useState<{ key: string; preview: LinkPreview | null; error?: string } | null>(null);
  const [offFor, setOffFor] = useState<string | null>(null);
  const [working, setWorking] = useState("");
  const [msg, setMsg] = useState("");

  const label = (k: string) => (k === ROOT_LABEL || k === ROOT_KEY ? ROOT_LABEL : k);
  const guardNames = guardFolders(home.would_delete ?? []);
  const guarded = guardStopped(home);
  const file = store.progress[home.name]?.file ?? "";

  const rows = [
    ...(list?.root_files ? [{ key: ROOT_KEY, name: ROOT_LABEL, sub: `${list.root_files.count} file${list.root_files.count === 1 ? "" : "s"}, not inside any folder`,
      size: sizeText(list.root_files.size_bytes), f: { ...list.root_files, name: ROOT_KEY, where: "both" } }] : []),
    ...(list?.folders ?? []).map((f) => ({
      key: f.name, name: f.name,
      sub: f.reason || f.note || (f.where === "cloud" && f.state === "off" ? "Only in iCloud so far. It will be downloaded to this computer." : ""),
      size: sizeText(f.size_bytes), f,
    })),
  ];

  const startOn = async (key: string) => {
    setMsg("");
    setOnFor({ key, preview: null });
    try {
      setOnFor({ key, preview: await api.previewFolder(home.name, key) });
    } catch (e) {
      setOnFor({ key, preview: null, error: errText(e) });
    }
  };
  const doOn = async () => {
    const { key, preview } = onFor!;
    setWorking(`Starting ${label(key)}…`);
    const ok = await store.act(() => api.applyFolder(home.name, key, preview!.token));
    setWorking("");
    setOnFor(null);
    if (ok) store.setNotice(`Setting up ${label(key)} in the background. You can close this window; it keeps going.`);
    await store.reloadFolders();
  };
  const doOff = async () => {
    const key = offFor!;
    setWorking(`Stopping ${label(key)}…`);
    const ok = await store.act(() => api.folderOff(home.name, key));
    setWorking("");
    setOffFor(null);
    if (ok) store.setNotice(`Stopped syncing ${label(key)}. Your files stay on this computer and in iCloud.`);
    await store.reloadFolders();
  };
  const doCancel = async (key: string) => {
    const ok = await store.act(() => api.cancelFolder(home.name, key));
    if (ok) store.setNotice(`Stopped setting up ${label(key)}. Nothing was deleted; switching it on again continues safely.`);
    await store.reloadFolders();
  };

  const cloud = home.remote.includes(":") ? home.remote.slice(home.remote.indexOf(":") + 1) : home.remote;

  return (
    <section className="card" aria-labelledby="folders-h">
      <div className="card-head">
        <h2 id="folders-h">Folders</h2>
        <p className="muted">Synced with "{cloud}" in iCloud Drive. Folders that are off never leave this computer.</p>
      </div>
      {(msg || listErr) && <Notice tone="bad">{msg || listErr}</Notice>}
      {working && <p className="working"><Spinner /> {working}</p>}
      {!list && !listErr && <Skeleton rows={4} label="Loading folders" />}
      {list && rows.length === 0 && (
        <Empty icon="folder" title="No folders to show">There are no visible folders in your home folder yet. New ones appear here, switched off.</Empty>
      )}
      {list && rows.length > 0 && (
        <ul className="frows">
          {rows.map(({ key, name, sub, size, f }) => {
            const isSetting = f.state === "queued" || f.state === "linking";
            const chip = chipFor(f as any, home, guarded && (guardNames.includes(key) || (guardNames.length === 0 && f.state === "on")), file);
            const prog = (f as any).progress as { bytes: number; total_bytes: number; file: string } | undefined;
            const pct = f.state === "linking" ? percent(prog as any) : null;
            return (
              <li key={key} className={`frow ${f.state !== "off" ? "on" : ""}`}>
                <div className="frow-main">
                  <span className="frow-icon"><Icon name={folderIcon(key)} size={22} /></span>
                  <div className="frow-text">
                    <strong>{name}</strong>
                    {sub && <span className="muted">{sub}</span>}
                  </div>
                  <span className="frow-ctl">
                    <span className={`size ${size === "counting…" ? "counting" : ""}`}>{size}</span>
                    <span className={`chip ${chip.tone}`}>{chip.icon && <Icon name={chip.icon} size={12} />}{chip.label}</span>
                    <Toggle checked={f.state !== "off"} disabled={!!working || isSetting || (f.state === "off" && !!(f as any).reason)}
                      label={`Sync ${name}`} onChange={(v) => (v ? startOn(key) : setOffFor(key))} />
                  </span>
                </div>
                {isSetting && (
                  <div className="frow-link">
                    <div className="frow-bar">
                      {f.state === "queued" ? <span className="muted">Waiting for its turn…</span> : (
                        <>
                          <Bar value={pct} label={`Setting up ${name}`} />
                          <span className="muted">{progressText(prog as any)}</span>
                        </>
                      )}
                    </div>
                    <button disabled={store.busy} onClick={() => doCancel(key)} aria-label={`Cancel setting up ${name}`}>Cancel</button>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      {onFor && (
        <Dialog title={`Switch on ${label(onFor.key)}?`} onClose={() => setOnFor(null)} wide>
          {onFor.error ? <Notice tone="bad">{onFor.error}</Notice> : !onFor.preview ? (
            <>
              <p className="working"><Spinner /> Checking {label(onFor.key)} against iCloud. This can take a moment.</p>
              <Skeleton rows={2} label="Checking" />
            </>
          ) : (
            <>
              <p className="muted">Here is what would happen. Nothing happens until you confirm, and no file is deleted.</p>
              <PreviewBody preview={onFor.preview} />
            </>
          )}
          <div className="buttons">
            <button className="primary" disabled={!onFor.preview || store.busy} onClick={doOn}>Switch on</button>
            <button onClick={() => setOnFor(null)}>Cancel</button>
          </div>
        </Dialog>
      )}
      {offFor && (
        <Dialog title={`Stop syncing ${label(offFor)}?`} onClose={() => setOffFor(null)}>
          <p>Your files stay on this computer and in iCloud. They just stop syncing until you switch this folder on again.</p>
          <div className="buttons">
            <button className="primary" disabled={store.busy} onClick={doOff}>Stop syncing</button>
            <button onClick={() => setOffFor(null)}>Keep syncing</button>
          </div>
        </Dialog>
      )}
    </section>
  );
}

function RecentActivity(props: { store: Store; goto: (t: Tab) => void }) {
  const { store } = props;
  return (
    <section className="card" aria-labelledby="recent-h">
      <div className="card-head row">
        <h2 id="recent-h">Recent activity</h2>
        <button className="link-btn" onClick={() => props.goto("activity")}>Show all</button>
      </div>
      {store.recent.length === 0 ? (
        <Empty icon="list" title="Nothing yet">Uploads, downloads and changes show up here.</Empty>
      ) : (
        <ul className="acts">
          {store.recent.slice(0, 10).map((a) => <ActRow key={a.key} a={a} now={store.now} />)}
        </ul>
      )}
    </section>
  );
}

const ACT_ICON: Record<string, string> = {
  upload: "upload", download: "download", trash: "trash", "cloud-trash": "cloud-trash", conflict: "conflict", error: "error",
};
const ACT_TONE: Record<string, string> = { upload: "info", download: "info", trash: "muted", "cloud-trash": "muted", conflict: "warn", error: "bad" };

export function ActRow(props: { a: Act; now: number; absolute?: boolean }) {
  const { a } = props;
  return (
    <li className={`act ${ACT_TONE[a.kind]}`}>
      <span className="act-icon"><Icon name={ACT_ICON[a.kind]} size={18} /></span>
      <div className="act-text">
        <span className="act-path">{a.path || a.text}</span>
        {a.path && <span className="muted">{a.text}</span>}
      </div>
      <time className="muted" dateTime={a.time}>{props.absolute ? whenText(a.time, props.now) : relativeTime(a.time, props.now)}</time>
    </li>
  );
}

export default function Status(props: { store: Store; goto: (t: Tab) => void; openLegacyFolders: (pair: string) => void }) {
  const { store } = props;
  const { home, pairs, list } = store;
  const [signIn, setSignIn] = useState(!!api.dev?.start().signInDialog);
  const [dismissed, setDismissed] = useState(false);
  const guardRef = useRef<HTMLDivElement>(null);

  // A first link that runs in the background decides what the banner says.
  const all = [...(list?.root_files ? [{ name: ROOT_LABEL.toLowerCase(), f: list.root_files }] : []), ...(list?.folders ?? []).map((f) => ({ name: f.name, f }))];
  const setting = all.filter((i) => i.f.state === "queued" || i.f.state === "linking");
  const linking = setting.find((i) => i.f.state === "linking") ?? setting[0];
  const linkProg = linking ? (linking.f as any).progress : undefined;
  const progress = { ...store.progress };
  if (home && linking && linkProg) {
    const live = progress[home.name];
    progress[home.name] = live && live.phase === "link" ? live : { transfers: 0, file: "", ...linkProg };
  }
  const banner = bannerFor(pairs, progress, linking ? { name: linking.name, waiting: setting.length - 1 } : null, store.now);

  const review = () => {
    setDismissed(false);
    setTimeout(() => guardRef.current?.scrollIntoView({ behavior: "smooth", block: "center" }), 0);
  };
  const guarded = home && guardStopped(home);

  const first = store.loaded ? home ?? pairs[0] : undefined;
  return (
    <>
      {store.notice && <Notice tone="ok" onClose={() => store.setNotice("")}>{store.notice}</Notice>}
      {store.error && <Notice tone="bad" onClose={() => store.setError("")}>{store.error}</Notice>}
      <BannerView b={banner} store={store} pairs={pairs} onReview={review} onSignIn={() => setSignIn(true)} />
      {home && guarded && !dismissed && (
        <div ref={guardRef}><DeleteGuard pair={home} busy={store.busy} act={store.act} onDismiss={() => setDismissed(true)} /></div>
      )}
      {home && <FolderList store={store} home={home} />}
      {store.legacy.map((p) => (
        <PairCard key={p.name} pair={p} progress={store.progress[p.name]} busy={store.busy} now={store.now} act={store.act}
          conflicts={store.conflicts.filter((c) => c.pair === p.name).length} showConflicts={() => props.goto("conflicts")}
          openSignIn={() => setSignIn(true)} openFolders={() => props.openLegacyFolders(p.name)} />
      ))}
      <RecentActivity store={store} goto={props.goto} />
      {first && (
        <footer className="foot">
          <div className="buttons">
            <button onClick={() => store.act(() => api.openFolder(first.name))}><Icon name="folder" size={16} /> Open folder</button>
            <button disabled={!first.web_url} onClick={() => store.act(() => api.openInCloud(first.name))}><Icon name="external" size={16} /> Open iCloud in browser</button>
          </div>
          {first.auth_age_days !== null && first.auth_age_days !== undefined && (
            <p className="muted">Signed in {first.auth_age_days === 0 ? "today" : first.auth_age_days === 1 ? "yesterday" : `${first.auth_age_days} days ago`}</p>
          )}
        </footer>
      )}
      {signIn && (
        <SignInDialog pair={(pairs.find((p) => p.state === "auth-required") ?? pairs[0])?.name ?? ""} onClose={() => setSignIn(false)}
          onSignedIn={() => { setSignIn(false); store.refresh(); }} />
      )}
    </>
  );
}
