import { useEffect, useRef, useState } from "react";
import type { CSSProperties } from "react";
import { api, Pair, ROOT_KEY, Tab } from "./api";
import { Bar, CopyHelp, Dialog, Empty, Notice, Skeleton, Spinner, Toggle } from "./ui";
import { Icon, folderIcon } from "./icons";
import { QuickDialog, ReviewDialog, StageDetail, inBetween } from "./Stages";
import DeleteGuard from "./DeleteGuard";
import { PairCard } from "./Legacy";
import { formatBytes, guardFolders, guardStopped, percent, relativeTime } from "./model";
import { Act, Banner as BannerData, bannerFor, duplicateInCloud, folderStopMessage, setupSummary, whenText } from "./view";
import { progressText, sizeText } from "./FolderRows";
import { Store } from "./store";
import { chipFor } from "./chip";
import type { BannerKind } from "./view";
import { bannerHasActions } from "./bannerActions";
import { useCloud } from "./cloudContext";
import { authFlow } from "./cloud";

const BANNER_ICON: Record<string, string> = {
  ok: "check-circle", syncing: "sync", pending: "list", paused: "pause", offline: "offline", retrying: "warning",
  keyring: "lock", signin: "user", "needs-you": "alert", error: "alert", setup: "sync", checked: "list",
};

/** Smooth scrolling, unless the user asked for less motion. */
function scrollBehavior(): ScrollBehavior {
  return window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth";
}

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

/** Where the ferry sits on the route and how the line looks, from the banner kind. */
export function routeFor(kind: BannerKind, pct: number | null): { cls: string; x: number } {
  switch (kind) {
    case "ok": return { cls: "done", x: 1 };
    case "syncing": case "setup": return pct === null ? { cls: "work bob", x: 0.5 } : { cls: "work", x: pct / 100 };
    case "pending": case "checked": case "retrying": return { cls: "wait", x: 0 };
    case "offline": return { cls: "idle", x: 0 };
    case "paused": return { cls: "idle", x: 0.5 };
    default: return { cls: "bad", x: 0.4 };
  }
}

function BannerView(props: {
  b: BannerData; store: Store; pairs: Pair[]; onReview: () => void; onJump: () => void; onStartAll: () => void; checkedCount: number; guardShowing: boolean;
}) {
  const { b, store, pairs } = props;
  const { label } = useCloud();
  const keyring = b.kind === "keyring";
  const prog = b.progress;
  const pct = percent(prog);
  const speed = useSpeed(prog?.bytes);
  const allPaused = pairs.length > 0 && pairs.every((p) => p.paused);
  const syncing = b.kind === "syncing";
  const working = syncing || b.kind === "setup";
  const route = routeFor(b.kind, pct);
  const routeProps = working
    ? { role: "progressbar", "aria-label": b.linking ? "Setup progress" : "Sync progress", "aria-valuemin": 0, "aria-valuemax": 100, "aria-valuenow": pct ?? undefined }
    : { "aria-hidden": true as const };
  return (
    <section className={`banner ${b.tone} ${b.kind}`}>
      <div className={`route ${route.cls}`} style={{ "--x": route.x } as CSSProperties} {...routeProps}>
        <span className="term">This computer</span>
        <span className="lane"><span className="ferry-mark"><Icon name="ferry" size={18} /></span></span>
        <span className="term end">{label}</span>
      </div>
      <div className="banner-body">
      <div className="banner-text">
        <div className={`banner-title ${working ? "spin" : ""}`}>
          <Icon name={BANNER_ICON[b.kind]} size={22} />
          <h1 aria-live="polite">{b.title}</h1>
        </div>
        {b.detail && <p className="muted">{b.detail}</p>}
        {b.help && <CopyHelp text={b.help} />}
        {working && (
          <div className="banner-progress">
            <p className="muted">
              {prog ? progressText(prog) : "Starting…"}
              {speed ? ` · ${speed}` : ""}
            </p>
          </div>
        )}
      </div>
      {bannerHasActions(b.kind, props.guardShowing) && <div className="banner-actions">
        {b.action === "signin" && <button className="primary" onClick={() => store.openSignIn(b.pair!)}>{b.signedOut ? "Sign in" : "Sign in again"}</button>}
        {b.action === "checked" && <button className="primary" onClick={props.onJump}>Review</button>}
        {b.action === "checked" && props.checkedCount > 1 && <button disabled={store.busy} onClick={props.onStartAll}>Start all checked</button>}
        {b.action === "review" && <button className="primary danger-fill" onClick={props.onReview}>Review</button>}
        {b.action === "web" && <button className="primary" onClick={() => store.act(() => api.openInCloud(b.pair!))}><Icon name="external" size={16} /> Open in {label}</button>}
        <button className={keyring ? "primary" : undefined} disabled={store.busy || allPaused || syncing || b.kind === "signin"} onClick={() => store.act(() => api.syncAll())}>
          <Icon name="sync" size={16} /> {keyring ? "Try again" : "Sync now"}
        </button>
        {allPaused
          ? <button disabled={store.busy} onClick={() => store.act(() => api.resumeAll())}><Icon name="play" size={16} /> Resume</button>
          : <button disabled={store.busy || b.kind === "signin"} onClick={() => store.act(() => api.pauseAll())}><Icon name="pause" size={16} /> Pause</button>}
      </div>}
      </div>
    </section>
  );
}

function FolderList(props: { store: Store; home: Pair; bannerKind: BannerKind }) {
  const { store, home, bannerKind } = props;
  const { label: cloudName, name: shortName } = useCloud();
  const { list, listErr } = store;
  const dlg = api.dev?.start().dialog;
  const [quickFor, setQuickFor] = useState<string | null>(dlg?.kind === "quick" ? dlg.key : null);
  const [reviewFor, setReviewFor] = useState<string | null>(dlg?.kind === "review" ? dlg.key : null);
  const [offFor, setOffFor] = useState<string | null>(null);
  const [working, setWorking] = useState("");
  const [msg, setMsg] = useState("");

  const label = (k: string) => (k === ROOT_LABEL || k === ROOT_KEY ? ROOT_LABEL : k);
  const guardNames = guardFolders(home.would_delete ?? []);
  const guarded = guardStopped(home);
  const file = store.progress[home.name]?.file ?? "";

  const rows = [
    ...(list?.root_files ? [{ key: ROOT_KEY, name: ROOT_LABEL, sub: `${list.root_files.count} file${list.root_files.count === 1 ? "" : "s"}, not inside any folder`,
      size: sizeText(list.root_files.size_bytes), f: { ...list.root_files, name: ROOT_KEY, where: "both", quick_offered: false } }] : []),
    ...(list?.folders ?? []).map((f) => ({
      key: f.name, name: f.name,
      sub: f.reason || f.note || (f.where === "cloud" && f.state === "off" ? `Only in ${shortName} so far. It will be downloaded to this computer.` : ""),
      size: sizeText(f.size_bytes), f,
    })),
  ];

  // How many checks come before a folder that waits for its check (the daemon runs one at a time).
  const checkOrder = rows.filter((r) => r.f.state === "checking" || r.f.state === "check_queued");
  const ahead = (key: string) => checkOrder.findIndex((r) => r.key === key);
  const rowOf = (key: string | null) => rows.find((r) => r.key === key);

  const startCheck = async (key: string, mode: "full" | "quick") => {
    setMsg("");
    setQuickFor(null);
    setWorking(`Queuing the check of ${label(key)}…`);
    const ok = await store.act(() => api.checkFolder(home.name, key, mode));
    setWorking("");
    if (ok) store.setNotice(`Checking ${label(key)} in the background. Nothing is synced until you press Start.`);
    await store.reloadFolders();
  };
  const switchOn = (key: string, quickOffered: boolean) => {
    if (quickOffered) setQuickFor(key);
    else startCheck(key, "full");
  };
  const doStart = async (key: string) => {
    const token = rowOf(key)?.f && (rowOf(key)!.f as any).check?.result?.token;
    if (!token) return;
    setReviewFor(null);
    setWorking(`Starting ${label(key)}…`);
    const ok = await store.act(() => api.applyFolder(home.name, key, token));
    setWorking("");
    if (ok) store.setNotice(`Setting up ${label(key)} in the background. You can close this window; it keeps going.`);
    await store.reloadFolders();
  };
  const doOff = async () => {
    const key = offFor!;
    setWorking(`Stopping ${label(key)}…`);
    const ok = await store.act(() => api.folderOff(home.name, key));
    setWorking("");
    setOffFor(null);
    if (ok) store.setNotice(`Stopped syncing ${label(key)}. Your files stay on this computer and in ${shortName}.`);
    await store.reloadFolders();
  };
  const doCancel = async (key: string) => {
    store.userStopped(key);
    setReviewFor(null);
    const ok = await store.act(() => api.cancelFolder(home.name, key));
    if (ok) store.toast(`Cancelled ${label(key)}. Nothing was changed or deleted.`, "info");
    await store.reloadFolders();
  };

  const cloud = home.remote.includes(":") ? home.remote.slice(home.remote.indexOf(":") + 1) : home.remote;

  return (
    <section className="card" aria-labelledby="folders-h">
      <div className="card-head">
        <h2 id="folders-h">Folders</h2>
        <p className="muted">Synced with "{cloud}" in {cloudName}. Folders that are off never leave this computer.</p>
      </div>
      {(msg || listErr) && <Notice tone="bad">{msg || listErr}</Notice>}
      {listErr && <div className="buttons"><button onClick={() => store.reloadFolders()}>Try again</button></div>}
      {working && <p className="working"><Spinner /> {working}</p>}
      {!list && !listErr && <Skeleton rows={4} label="Loading folders" />}
      {list && rows.length === 0 && (
        <Empty icon="folder" title="No folders to show">There are no visible folders in your home folder yet. New ones appear here, switched off.</Empty>
      )}
      {list && rows.length > 0 && (
        <>
        <div className="frows-head" aria-hidden="true"><span>Folder</span><span className="h-size">Size</span><span className="h-sync">Sync</span></div>
        <ul className="frows">
          {rows.map(({ key, name, sub, size, f }) => {
            const staged = inBetween(f.state);
            const chip = chipFor(f as any, home, guarded && (guardNames.includes(key) || (guardNames.length === 0 && f.state === "on")), file, bannerKind);
            const prog = (f as any).progress as { bytes: number; total_bytes: number; file: string } | undefined;
            const pct = f.state === "linking" ? percent(prog as any) : null;
            const sameName = f.state === "on" && (f as any).outcome === "DuplicateNames" ? folderStopMessage(home.reason, key) : "";
            return (
              <li key={key} className={`frow ${f.state !== "off" ? "on" : ""}`}>
                <div className="frow-main">
                  <span className="frow-icon"><Icon name={folderIcon(key)} size={20} /></span>
                  <div className="frow-text">
                    <strong>{name}</strong>
                    {sub && <span className="muted">{sub}</span>}
                  </div>
                  <span className="frow-ctl">
                    <span className={`size ${size === "counting…" ? "counting" : ""}`}>{size}</span>
                    <span className="frow-slot">
                      {chip && <span className={`chip ${chip.tone}`}>{chip.icon && <Icon name={chip.icon} size={12} />}{chip.label}</span>}
                      {!chip && <span className="sr-only">Synced</span>}
                    </span>
                    <Toggle checked={f.state !== "off"} disabled={!!working || staged || (f.state === "off" && !!(f as any).reason)}
                      label={`Sync ${name}`} onChange={(v) => (v ? switchOn(key, !!(f as any).quick_offered) : setOffFor(key))} />
                  </span>
                </div>
                <StageDetail name={name} state={f.state} check={(f as any).check} ahead={Math.max(0, ahead(key))} busy={store.busy}
                  onCancel={() => doCancel(key)} onReview={() => setReviewFor(key)} onStart={() => doStart(key)} />
                {sameName && (
                  <div className="frow-link stopped">
                    <div className="frow-bar"><span className="muted">{sameName}</span></div>
                    <span className="stage-buttons">
                      {!!home.web_url && duplicateInCloud(sameName) && (
                        <button onClick={() => store.act(() => api.openInCloud(home.name))} aria-label={`Open in ${cloudName} to fix ${name}`}>
                          <Icon name="external" size={16} /> Open in {cloudName}
                        </button>
                      )}
                      <button disabled={store.busy || home.paused || home.state === "syncing"} onClick={() => store.act(() => api.syncNow(home.name))}
                        aria-label={`Sync now and check ${name} again`}>
                        <Icon name="sync" size={16} /> Sync now
                      </button>
                    </span>
                  </div>
                )}
                {(f.state === "queued" || f.state === "linking") && (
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
        </>
      )}

      {quickFor && <QuickDialog name={label(quickFor)} busy={store.busy} onPick={(m) => startCheck(quickFor, m)} onClose={() => setQuickFor(null)} />}
      {reviewFor && (rowOf(reviewFor)?.f as any)?.check && (
        <ReviewDialog name={label(reviewFor)} check={(rowOf(reviewFor)!.f as any).check} busy={store.busy}
          onStart={() => doStart(reviewFor)} onClose={() => setReviewFor(null)} />
      )}
      {offFor && (
        <Dialog title={`Stop syncing ${label(offFor)}?`} onClose={() => setOffFor(null)}>
          <p>Your files stay on this computer and in {shortName}. They just stop syncing until you switch this folder on again.</p>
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
  const { name: cloud } = useCloud();
  const [dismissed, setDismissed] = useState(false);
  const guardRef = useRef<HTMLDivElement>(null);

  // A first link that runs in the background decides what the banner says.
  const all = [...(list?.root_files ? [{ key: ROOT_KEY, name: ROOT_LABEL.toLowerCase(), f: list.root_files }] : []), ...(list?.folders ?? []).map((f) => ({ key: f.name, name: f.name, f }))];
  const checkedItems = all.filter((i) => i.f.state === "checked");
  const setting = all.filter((i) => i.f.state === "queued" || i.f.state === "linking");
  const linking = setting.find((i) => i.f.state === "linking") ?? setting[0];
  const linkProg = linking ? (linking.f as any).progress : undefined;
  const progress = { ...store.progress };
  if (home && linking && linkProg) {
    const live = progress[home.name];
    progress[home.name] = live && live.phase === "link" ? live : { transfers: 0, file: "", ...linkProg };
  }
  const banner = bannerFor(pairs, progress, linking ? { name: linking.name, waiting: setting.length - 1 } : null, store.now,
    setupSummary(all.map((i) => ({ name: i.name, state: i.f.state }))));

  const jumpToChecked = () => {
    document.querySelector('[data-stage="checked"]')?.scrollIntoView({ behavior: scrollBehavior(), block: "center" });
  };
  // "Start all checked": the user's click starts each checked folder with the token of its own check.
  const startAll = async () => {
    if (!home) return;
    const ok = await store.act(async () => {
      for (const i of checkedItems) {
        const token = (i.f as any).check?.result?.token;
        if (token) await api.applyFolder(home.name, i.key, token);
      }
    });
    if (ok) store.setNotice(`Started ${checkedItems.length} folders. They are set up one after the other in the background.`);
    await store.reloadFolders();
  };

  const review = () => {
    setDismissed(false);
    setTimeout(() => guardRef.current?.scrollIntoView({ behavior: scrollBehavior(), block: "center" }), 0);
  };
  const guarded = home && guardStopped(home);

  const first = store.loaded ? home ?? pairs[0] : undefined;
  return (
    <>
      {store.notice && <Notice tone="ok" onClose={() => store.setNotice("")}>{store.notice}</Notice>}
      {store.error && <Notice tone="bad" onClose={() => store.setError("")}>{store.error}</Notice>}
      <BannerView b={banner} store={store} pairs={pairs} onReview={review}
        onJump={jumpToChecked} onStartAll={startAll} checkedCount={checkedItems.length} guardShowing={!!(home && guarded && !dismissed)} />
      {home && guarded && !dismissed && (
        <div ref={guardRef}><DeleteGuard pair={home} busy={store.busy} act={store.act} onDismiss={() => setDismissed(true)} /></div>
      )}
      {home && <FolderList store={store} home={home} bannerKind={banner.kind} />}
      {store.legacy.map((p) => (
        <PairCard key={p.name} pair={p} progress={store.progress[p.name]} busy={store.busy} now={store.now} act={store.act}
          conflicts={store.conflicts.filter((c) => c.pair === p.name).length} showConflicts={() => props.goto("conflicts")}
          openSignIn={() => store.openSignIn(p.name)} openFolders={() => props.openLegacyFolders(p.name)} />
      ))}
      <RecentActivity store={store} goto={props.goto} />
      {first && (
        <footer className="foot">
          <div className="buttons">
            <button onClick={() => store.act(() => api.openFolder(first.name))}><Icon name="folder" size={16} /> Open my home folder</button>
            <button disabled={!first.web_url} onClick={() => store.act(() => api.openInCloud(first.name))}><Icon name="external" size={16} /> Open {cloud} in browser</button>
          </div>
          {authFlow(first) === "apple_id" && (first.auth_age_days ?? 0) >= 25 && !first.signed_out && first.state !== "auth-required" && (
            <Notice tone="warn">
              Your {cloud} sign-in expires soon. Sign in again to keep syncing.{" "}
              {first.can_sign_in && <button className="link-btn" onClick={() => store.openSignIn(first.name)}>Sign in again</button>}
            </Notice>
          )}
          {first.auth_age_days !== null && first.auth_age_days !== undefined && (authFlow(first) !== "apple_id" || first.auth_age_days < 25 || first.signed_out || first.state === "auth-required") && (
            <p className="muted">Signed in {first.auth_age_days === 0 ? "today" : first.auth_age_days === 1 ? "yesterday" : `${first.auth_age_days} days ago`}</p>
          )}
        </footer>
      )}
    </>
  );
}
