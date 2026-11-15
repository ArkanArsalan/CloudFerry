import { useCallback, useEffect, useRef, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import { api, HomeFolderList, LinkPreview, MockStart, ROOT_KEY, SetupStep } from "./api";
import { Bar, Notice, Skeleton, Spinner, Toggle, errText } from "./ui";
import { Icon, folderIcon } from "./icons";
import { PreviewBody } from "./Preview";
import { SignIn, SignInPhase } from "./SignIn";
import { counting, progressText, sizeText } from "./FolderRows";
import { formatBytes, percent } from "./model";

type Step = SetupStep | "legacy";

const STEPS: [SetupStep, string][] = [
  ["welcome", "Welcome"], ["cloud", "Cloud folder"], ["signin", "Sign in"], ["twofa", "Code"],
  ["choose", "Folders"], ["preview", "Preview"], ["start", "Start"],
];

const DEFAULT_CLOUD = "Fedora Link";
const ROOT_LABEL = "Files directly in your home folder";

/** A free pair name: "icloud", then "icloud-2", ... (never shown to the user). */
function freeName(existing: string[]): string {
  let n = "icloud";
  for (let i = 2; existing.includes(n); i++) n = `icloud-${i}`;
  return n;
}

/** One thing to switch on: a home folder or the files directly in the home folder. */
interface Item {
  key: string;
  label: string;
  preview?: LinkPreview;
  // "done" = queued in the daemon; its live state then comes from the folder list
  status: "checking" | "ready" | "failed" | "applying" | "done";
  error?: string;
}

/**
 * First run: Welcome, Cloud folder, Sign in, Code, Folders, Preview, Start.
 * The daemon needs the cloud folder name before sign-in (the sign-in belongs to it), so the name
 * comes first. Nothing syncs until "Start syncing".
 */
export default function Onboarding(props: {
  pair: string; legacy: boolean; existing: string[]; onClose: () => void; onCancel: () => void; mock?: MockStart;
}) {
  const { existing, onClose, onCancel, mock } = props;
  const initial: Step = mock?.step ?? (props.pair ? "signin" : "welcome");
  const [pair, setPair] = useState(props.pair || (mock ? "icloud" : ""));
  const [step, setStep] = useState<Step>(initial);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [cloudName, setCloudName] = useState(DEFAULT_CLOUD);
  const [list, setList] = useState<HomeFolderList | null>(null);
  const [picked, setPicked] = useState<Record<string, boolean>>({});
  const seen = useRef(new Set<string>());
  const [items, setItems] = useState<Item[]>([]);
  const [started, setStarted] = useState(false);
  const [fresh, setFresh] = useState(false); // the list was read again after the last apply
  const [legacy, setLegacy] = useState<LinkPreview | null>(null);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  const run = async (f: () => Promise<void>) => {
    setBusy(true);
    setMsg("");
    try { await f(); } catch (e) { setMsg(errText(e)); } finally { setBusy(false); }
  };

  // ---- folders ----------------------------------------------------------------------------
  const alreadyOn = (l: HomeFolderList, k: string) => (k === ROOT_KEY ? l.root_files?.state === "on" : l.folders?.find((f) => f.name === k)?.state === "on");
  const keysOf = (l: HomeFolderList) => [...(l.root_files ? [ROOT_KEY] : []), ...(l.folders ?? []).map((f) => f.name)];

  /** Reads the list; folders seen for the first time get the daemon's suggestion. */
  const fetchList = useCallback(async (name: string) => {
    const l = await api.listFolders(name);
    if (!alive.current) return { l, pk: {} as Record<string, boolean> };
    const next: Record<string, boolean> = {};
    for (const f of l.folders ?? []) {
      if (!seen.current.has(f.name)) { seen.current.add(f.name); next[f.name] = f.state === "on" || (f.suggested && !f.reason); }
    }
    if (l.root_files && !seen.current.has(ROOT_KEY)) { seen.current.add(ROOT_KEY); next[ROOT_KEY] = true; }
    setList(l);
    setPicked((cur) => ({ ...cur, ...next }));
    return { l, pk: next };
  }, []);

  const chosenOf = (l: HomeFolderList, pk: Record<string, boolean>) => keysOf(l).filter((k) => pk[k] && !alreadyOn(l, k));

  const loadChoices = async () => {
    const { l } = await fetchList(pair);
    if (l.home_mode) setStep("choose");
    else {
      setStep("legacy");
      await loadLegacy();
    }
  };

  const setItem = (key: string, patch: Partial<Item>) => alive.current && setItems((cur) => cur.map((i) => (i.key === key ? { ...i, ...patch } : i)));

  const runPreviews = async (name: string, keys: string[]) => {
    const todo = keys.map<Item>((k) => ({ key: k, label: k === ROOT_KEY ? ROOT_LABEL : k, status: "checking" }));
    setItems(todo);
    setMsg("");
    for (const it of todo) {
      if (!alive.current) return;
      try { setItem(it.key, { status: "ready", preview: await api.previewFolder(name, it.key) }); }
      catch (e) { setItem(it.key, { status: "failed", error: errText(e) }); }
    }
  };

  // Mock states can open any step straight away: load what that step needs.
  useEffect(() => {
    if (!mock?.step || !["choose", "preview", "start"].includes(mock.step)) return;
    (async () => {
      const { l, pk } = await fetchList(pair);
      if (mock.startRunning) {
        const live = (l.folders ?? []).filter((f) => f.state !== "off");
        setItems(live.map((f) => ({ key: f.name, label: f.name, status: "done" })));
        setStarted(true);
        setFresh(true);
      } else if (mock.step !== "choose") {
        await runPreviews(pair, chosenOf(l, pk));
      }
    })().catch((e) => setMsg(errText(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Sizes are counted in the background: ask again every few seconds until all are known.
  useEffect(() => {
    if (step !== "choose" || !list || !counting(list.folders ?? [])) return;
    const t = setInterval(() => { fetchList(pair).catch(() => {}); }, 3000);
    return () => clearInterval(t);
  }, [step, list, fetchList, pair]);

  const folders = list?.folders ?? [];
  const root = list?.root_files ?? null;
  const chosen = list ? chosenOf(list, picked) : [];
  const sizeOf = (k: string) => (k === ROOT_KEY ? root?.size_bytes ?? 0 : folders.find((f) => f.name === k)?.size_bytes ?? 0);
  const totalKnown = chosen.every((k) => sizeOf(k) >= 0);
  const totalBytes = chosen.reduce((n, k) => n + Math.max(0, sizeOf(k)), 0);
  const linkOf = (k: string) => (k === ROOT_KEY ? root : folders.find((f) => f.name === k));

  const goPreview = async () => {
    setStep("preview");
    await runPreviews(pair, chosen);
  };

  // Start: post every previewed item (the daemon queues them, one at a time, each with the token of
  // its own preview), then follow them in the folder list.
  const startSyncing = async () => {
    setStarted(true);
    setFresh(false);
    for (const it of items.filter((i) => i.status === "ready")) {
      if (!alive.current) return;
      setItem(it.key, { status: "applying" });
      try { await api.applyFolder(pair, it.key, it.preview!.token); setItem(it.key, { status: "done" }); }
      catch (e) { setItem(it.key, { status: "failed", error: errText(e) }); }
    }
    try { await fetchList(pair); } catch (e) { setMsg(errText(e)); }
    if (alive.current) setFresh(true);
  };

  const isSetting = (s?: string) => s === "queued" || s === "linking";
  const posting = started && items.some((i) => i.status === "applying" || i.status === "ready");
  const running = started && (posting || (!fresh && items.some((i) => i.status === "done")) ||
    items.some((i) => i.status === "done" && isSetting(linkOf(i.key)?.state)));
  const failedLink = (i: Item) => i.status === "failed" || (i.status === "done" && fresh && !posting && linkOf(i.key)?.state === "off");
  useEffect(() => {
    if (!running || posting) return;
    const t = setInterval(() => { fetchList(pair).catch(() => {}); }, 1500);
    return () => clearInterval(t);
  }, [running, posting, fetchList, pair]);

  const checking = items.some((i) => i.status === "checking");
  const readyItems = items.filter((i) => i.status === "ready");
  const sum = (f: (p: LinkPreview) => number) => items.reduce((n, i) => n + (i.preview ? f(i.preview) : 0), 0);

  // ---- legacy (an old pair that is not linked yet) ------------------------------------------
  const loadLegacy = async () => {
    setLegacy(null);
    setMsg("");
    try { setLegacy(await Service.LinkPreview(pair)); }
    catch (e) { setMsg(errText(e)); }
  };
  const linkLegacy = () => run(async () => {
    await Service.LinkApply(pair, legacy!.token);
    setStep("start");
    setStarted(true);
    setFresh(true);
  });

  // ---- step indicator -------------------------------------------------------------------------
  const idx = step === "legacy" ? 5 : STEPS.findIndex(([s]) => s === step);
  const phase: SignInPhase = step === "twofa" ? "twofa" : "signin";

  const afterSignIn = () => run(async () => {
    if (props.legacy) { setStep("legacy"); await loadLegacy(); } else await loadChoices();
  });

  return (
    <section className="setup-page" aria-label="Set up CloudFerry">
      <div className="setup-card">
        <div className="stepper" role="group" aria-label={`Step ${idx + 1} of ${STEPS.length}: ${STEPS[idx]?.[1]}`}>
          <ol>
            {STEPS.map(([s, label], i) => (
              <li key={s} className={i < idx ? "done" : i === idx ? "current" : ""} aria-current={i === idx ? "step" : undefined}>
                <span className="dot">{i < idx ? <Icon name="check" size={12} /> : i + 1}</span>
                <span className="step-label">{label}</span>
              </li>
            ))}
          </ol>
          <p className="step-now">Step {idx + 1} of {STEPS.length} · {STEPS[idx]?.[1]}</p>
        </div>
        {msg && <Notice tone="bad">{msg}</Notice>}

        {step === "welcome" && (
          <div className="welcome">
            <div className="logo" aria-hidden="true"><Icon name="sync" size={38} /></div>
            <h1>CloudFerry</h1>
            <p className="lead">Carries your files between your cloud and your desktop, both ways.</p>
            <p className="muted">It keeps the folders you choose in your home folder in sync with iCloud Drive, in the background.</p>
            <button className="primary big" onClick={() => setStep("cloud")}>Connect to iCloud</button>
            <button className="quiet" onClick={onCancel}>Not now</button>
          </div>
        )}

        {step === "cloud" && (
          <form onSubmit={(e) => {
            e.preventDefault();
            run(async () => {
              const name = freeName(existing);
              await api.addPair({ name, local: "", remote_path: cloudName.trim(), home_mode: true });
              setPair(name);
              setStep("signin");
            });
          }}>
            <h2>Your iCloud folder</h2>
            <label htmlFor="cloudname">Folder name in iCloud Drive</label>
            <input id="cloudname" value={cloudName} autoFocus onChange={(e) => setCloudName(e.target.value)} />
            <p className="muted">CloudFerry only uses this folder in your iCloud Drive. Nothing else in your iCloud is touched.</p>
            <div className="buttons">
              <button type="submit" className="primary" disabled={busy || !cloudName.trim()}>{busy ? "Setting up…" : "Next"}</button>
              <button type="button" disabled={busy} onClick={() => setStep("welcome")}>Back</button>
            </div>
          </form>
        )}

        {(step === "signin" || step === "twofa") && (
          <SignIn pair={pair} phase={phase} onPhase={(p) => setStep(p)} onDone={afterSignIn} onCancel={onCancel}
            preset={mock?.step === "signin" || mock?.step === "twofa" ? { signinError: mock.signinError, twofaError: mock.twofaError } : undefined} />
        )}

        {step === "choose" && (
          <div>
            <h2>Choose folders</h2>
            <p className="muted">These are the folders in your home folder. Everything inside a folder you switch on is synced. Folders you leave off never leave this computer.</p>
            {!list ? <Skeleton rows={5} label="Loading your folders" /> : (
              <ul className="frows">
                {root && <ChooseRow k={ROOT_KEY} title={ROOT_LABEL} sub={`${root.count} file${root.count === 1 ? "" : "s"}, not inside any folder`}
                  size={sizeText(root.size_bytes)} on={!!picked[ROOT_KEY]} locked={root.state === "on"} onChange={(v) => setPicked((c) => ({ ...c, [ROOT_KEY]: v }))} />}
                {folders.map((f) => (
                  <ChooseRow key={f.name} k={f.name} title={f.name} sub={f.reason || f.note || (f.where === "cloud" ? "Only in iCloud so far. It will be downloaded here." : "")}
                    size={sizeText(f.size_bytes)} on={!!picked[f.name]} locked={f.state === "on" || !!f.reason} onChange={(v) => setPicked((c) => ({ ...c, [f.name]: v }))} />
                ))}
              </ul>
            )}
            {list && folders.length === 0 && !root && <p className="muted">There are no folders in your home folder to sync.</p>}
            {list && (
              <p className="total" aria-live="polite">
                {chosen.length} selected · {totalKnown ? formatBytes(totalBytes) : `${formatBytes(totalBytes)} so far, counting…`}
                {counting(folders) && <Spinner />}
              </p>
            )}
            <p className="muted">You can change this any time.</p>
            <div className="buttons">
              <button className="primary" disabled={chosen.length === 0} onClick={goPreview}>Next: see what will happen</button>
              <button onClick={onCancel}>Not now</button>
            </div>
          </div>
        )}

        {step === "preview" && (
          <div>
            <h2>What will happen</h2>
            <p className="muted">Nothing happens until you press Start. No file is deleted: files that differ on both sides are kept as two versions.</p>
            {checking && <p className="working"><Spinner /> Comparing your folders with iCloud. This can take a while…</p>}
            <div className="pv-list">
              {items.map((i) => (
                <section key={i.key} className={`pv-item ${i.status}`}>
                  <h3><Icon name={folderIcon(i.key)} size={18} /> {i.label}</h3>
                  {i.status === "checking" && <Skeleton rows={1} label={`Checking ${i.label}`} />}
                  {i.status === "failed" && <p className="field-error"><Icon name="alert" size={16} /> {i.error}</p>}
                  {i.preview && <PreviewBody preview={i.preview} compact />}
                </section>
              ))}
            </div>
            {!checking && readyItems.length > 1 && (
              <p className="muted total-line">In total: {sum((p) => p.upload_count)} to upload, {sum((p) => p.download_count)} to download, {sum((p) => p.rename_count)} kept twice.</p>
            )}
            <div className="buttons">
              <button className="primary" disabled={checking || readyItems.length === 0} onClick={() => setStep("start")}>Continue</button>
              <button disabled={checking} onClick={() => setStep("choose")}>Back</button>
              <button className="quiet" disabled={checking} onClick={onCancel}>Cancel</button>
            </div>
          </div>
        )}

        {step === "legacy" && (
          <div>
            <h2>What will happen</h2>
            {!legacy && !msg && <p className="working"><Spinner /> Comparing the two folders…</p>}
            {!legacy && msg && <div className="buttons"><button onClick={loadLegacy}>Try again</button><button onClick={onCancel}>Not now</button></div>}
            {legacy && (
              <>
                <p className="muted paths">{legacy.local} ↔ {legacy.remote}</p>
                <PreviewBody preview={legacy} />
                <div className="buttons">
                  <button className="primary" disabled={busy} onClick={linkLegacy}>{busy ? "Starting…" : "Start syncing"}</button>
                  <button disabled={busy} onClick={onCancel}>Cancel</button>
                </div>
              </>
            )}
          </div>
        )}

        {step === "start" && !started && (
          <div className="welcome">
            <div className="logo ok" aria-hidden="true"><Icon name="shield" size={36} /></div>
            <h2>Ready when you are</h2>
            <p className="muted">{readyItems.length} folder{readyItems.length === 1 ? "" : "s"} will be synced with "{cloudName}" in iCloud Drive. Nothing is synced until you press the button.</p>
            <button className="primary big" onClick={startSyncing}>Start syncing</button>
            <button className="quiet" onClick={() => setStep("preview")}>Back</button>
          </div>
        )}

        {step === "start" && started && (
          <div>
            <h2>{running ? "Setting up…" : items.some(failedLink) ? "Finished, with problems" : "You are all set"}</h2>
            {items.length > 0 && (
              <ul className="items">
                {items.filter((i) => i.status !== "checking").map((i) => {
                  const l = linkOf(i.key);
                  const st = l?.state;
                  return (
                    <li key={i.key} className={i.status}>
                      <span className="item-name"><Icon name={folderIcon(i.key)} size={18} /> {i.label}</span>
                      <span className="item-state">
                        {i.status === "ready" && "waiting…"}
                        {i.status === "applying" && <><Spinner /> starting…</>}
                        {i.status === "done" && (!fresh || !l || st === "queued") && <span className="chip warn"><Icon name="pause" size={12} /> Waiting for its turn</span>}
                        {i.status === "done" && fresh && st === "linking" && (
                          <span className="inline-progress"><Bar value={percent(l?.progress ? { ...l.progress } : undefined)} label={`Setting up ${i.label}`} /><span className="muted">{progressText(l?.progress)}</span></span>
                        )}
                        {i.status === "done" && fresh && st === "on" && <span className="chip ok"><Icon name="check" size={12} /> Synced</span>}
                        {i.status === "done" && fresh && st === "off" && <span className="field-error"><Icon name="alert" size={14} /> Not switched on: {l?.note || "it did not start"}</span>}
                        {i.status === "failed" && <span className="field-error"><Icon name="alert" size={14} /> Not started: {i.error}</span>}
                      </span>
                    </li>
                  );
                })}
              </ul>
            )}
            {running ? (
              <>
                <p className="muted">The first sync can take a while for big folders. It runs in the background, so you do not have to wait here. Nothing is lost if you close this window.</p>
                <div className="buttons"><button onClick={onClose}>Continue in the background</button></div>
              </>
            ) : (
              <>
                <p>Your files are kept in sync with iCloud Drive, both ways. You can switch folders on or off on the main screen.</p>
                <div className="buttons"><button className="primary" onClick={onClose}>Open CloudFerry</button></div>
              </>
            )}
          </div>
        )}
      </div>
    </section>
  );
}

function ChooseRow(props: { k: string; title: string; sub: string; size: string; on: boolean; locked: boolean; onChange: (v: boolean) => void }) {
  return (
    <li className={`frow ${props.on ? "on" : ""}`}>
      <div className="frow-main">
        <span className="frow-icon"><Icon name={folderIcon(props.k)} size={22} /></span>
        <div className="frow-text">
          <strong>{props.title}</strong>
          {props.sub && <span className="muted">{props.sub}</span>}
        </div>
        <span className="frow-ctl">
          <span className={`size ${props.size === "counting…" ? "counting" : ""}`}>{props.size}</span>
          <Toggle checked={props.on} disabled={props.locked} label={`Sync ${props.title}`} onChange={props.onChange} />
        </span>
      </div>
    </li>
  );
}
