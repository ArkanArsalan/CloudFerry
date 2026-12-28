import { useCallback, useEffect, useRef, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import { api, HomeFolderList, LinkPreview, MockStart, Pair, ROOT_KEY, SetupStep } from "./api";
import { authFlow, cloudLabel, PROVIDERS, shortCloud, signInState, syncNote } from "./cloud";
import { CloudContext } from "./cloudContext";
import { Notice, Skeleton, Spinner, Toggle, errText } from "./ui";
import { Icon, folderIcon } from "./icons";
import { PreviewBody } from "./Preview";
import { SignIn, SignInPhase, SignInPrompt } from "./SignIn";
import { counting, sizeText } from "./FolderRows";
import { formatBytes } from "./model";

type Step = SetupStep | "legacy";

/** The browser sign-in has no code step. */
function stepsFor(flow: "apple_id" | "browser"): [SetupStep, string][] {
  const code: [SetupStep, string][] = flow === "apple_id" ? [["twofa", "Code"]] : [];
  return [["welcome", "Welcome"], ["provider", "Your cloud"], ["cloud", "Folder"], ["signin", "Sign in"], ...code, ["choose", "Choose folders"]];
}

const DEFAULT_CLOUD = "Fedora Link";
const ROOT_LABEL = "Files directly in your home folder";

/** A free pair name: "icloud", then "icloud-2", ... (never shown to the user). */
function freeName(existing: string[], base: string): string {
  let n = base;
  for (let i = 2; existing.includes(n); i++) n = `${base}-${i}`;
  return n;
}

/**
 * First run: Welcome, Your cloud, Folder, Sign in (and Code for iCloud), Choose folders (D-049, D-067).
 * The daemon needs the cloud folder name before sign-in (the sign-in belongs to it), so the name
 * comes first. "Start" only queues a background check for every chosen folder and opens the main
 * window; nothing is synced until the user presses Start on a checked folder there.
 */
export default function Onboarding(props: {
  pair: string; info?: Pair; legacy: boolean; existing: string[]; onClose: () => void; onCancel: () => void; mock?: MockStart;
  refresh: () => Promise<void>;
}) {
  const { existing, onClose, onCancel, mock } = props;
  const initial: Step = mock?.step ?? (props.pair ? "signin" : "welcome");
  const [pair, setPair] = useState(props.pair || (mock ? "icloud" : ""));
  const [step, setStep] = useState<Step>(initial);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [authPair, setAuthPair] = useState<Pair>(); // set when the pair needs a sign-in
  // The cloud: the pair's once it exists, else what the user picked.
  const [provider, setProvider] = useState(props.info?.provider ?? mock?.provider ?? "icloud");
  const [added, setAdded] = useState<Pair | undefined>(props.info);
  const label = cloudLabel(added?.provider === provider ? added : { provider });
  const cloud = shortCloud(label);
  const flow = authFlow(added?.provider === provider ? added : { provider } as Pair);
  const STEPS = stepsFor(flow);
  const [cloudName, setCloudName] = useState(DEFAULT_CLOUD);
  const [list, setList] = useState<HomeFolderList | null>(null);
  const [picked, setPicked] = useState<Record<string, boolean>>({});
  const seen = useRef(new Set<string>());
  const [legacy, setLegacy] = useState<LinkPreview | null>(null);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);

  /** A failed call may be a sign-in error: then offer to sign in again. */
  const checkAuth = async () => {
    try {
      const st = await api.getStatus();
      const p = (st.pairs ?? []).find((x) => x.name === pair);
      setAuthPair(signInState(p) ? p : undefined);
    } catch { /* the error on screen already says what is wrong */ }
  };
  const run = async (f: () => Promise<void>) => {
    setBusy(true);
    setMsg("");
    setAuthPair(undefined);
    try { await f(); } catch (e) { setMsg(errText(e)); await checkAuth(); } finally { setBusy(false); }
  };

  // ---- folders ----------------------------------------------------------------------------
  /** Only folders that are off can be chosen; the others are already checked or synced. */
  const isOff = (l: HomeFolderList, k: string) => (k === ROOT_KEY ? l.root_files?.state === "off" : l.folders?.find((f) => f.name === k)?.state === "off");
  const keysOf = (l: HomeFolderList) => [...(l.root_files ? [ROOT_KEY] : []), ...(l.folders ?? []).map((f) => f.name)];

  /** Reads the list; folders seen for the first time get the daemon's suggestion. */
  const fetchList = useCallback(async (name: string) => {
    const l = await api.listFolders(name);
    if (!alive.current) return { l, pk: {} as Record<string, boolean> };
    const next: Record<string, boolean> = {};
    for (const f of l.folders ?? []) {
      if (!seen.current.has(f.name)) { seen.current.add(f.name); next[f.name] = f.state !== "off" || (f.suggested && !f.reason); }
    }
    if (l.root_files && !seen.current.has(ROOT_KEY)) { seen.current.add(ROOT_KEY); next[ROOT_KEY] = true; }
    setList(l);
    setPicked((cur) => ({ ...cur, ...next }));
    return { l, pk: next };
  }, []);

  const chosenOf = (l: HomeFolderList, pk: Record<string, boolean>) => keysOf(l).filter((k) => pk[k] && isOff(l, k));

  const loadChoices = async () => {
    const { l } = await fetchList(pair);
    if (l.home_mode) setStep("choose");
    else {
      setStep("legacy");
      await loadLegacy();
    }
  };

  // A mock state can open the last step straight away.
  useEffect(() => {
    if (mock?.step !== "choose") return;
    fetchList(pair).catch((e) => setMsg(errText(e)));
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

  // Start: queue the background check (full) of every chosen folder, then open the main window.
  // Nothing is synced by this; each folder waits there for the user's Start.
  const startChecks = () => run(async () => {
    const failed: string[] = [];
    for (const k of chosen) {
      try { await api.checkFolder(pair, k, "full"); }
      catch (e) { failed.push(`${k === ROOT_KEY ? ROOT_LABEL : k}: ${errText(e)}`); }
    }
    if (failed.length > 0) {
      setMsg(`Could not queue the check of ${failed.join("; ")}`);
      await checkAuth();
      await fetchList(pair).catch(() => {});
      return;
    }
    onClose();
  });

  // ---- legacy (an old pair that is not linked yet) ------------------------------------------
  const loadLegacy = async () => {
    setLegacy(null);
    setMsg("");
    try { setLegacy(await Service.LinkPreview(pair)); }
    catch (e) { setMsg(errText(e)); await checkAuth(); }
  };
  const linkLegacy = () => run(async () => {
    await Service.LinkApply(pair, legacy!.token);
    onClose();
  });

  // ---- step indicator -------------------------------------------------------------------------
  const idx = step === "legacy" ? STEPS.length - 1 : STEPS.findIndex(([s]) => s === step);
  const phase: SignInPhase = step === "twofa" ? "twofa" : "signin";

  const afterSignIn = () => run(async () => {
    await props.refresh();
    if (props.legacy) { setStep("legacy"); await loadLegacy(); } else await loadChoices();
  });

  return (
    <section className="setup-page" aria-label="Set up CloudFerry">
      <div className="setup-card">
        <div className="stepper" role="group" aria-label={`Step ${idx + 1} of ${STEPS.length}: ${STEPS[idx]?.[1]}`}>
          <div className="stepper-route">
            <span className="term" aria-hidden="true">This computer</span>
            <ol>
              {STEPS.map(([s, label], i) => (
                <li key={s} className={i < idx ? "done" : i === idx ? "current" : ""} aria-current={i === idx ? "step" : undefined}>
                  <span className="dot">{i < idx ? <Icon name="check" size={12} /> : i === idx ? <Icon name="ferry" size={16} /> : i + 1}</span>
                  <span className="step-label">{label}</span>
                </li>
              ))}
            </ol>
            <span className="term end" aria-hidden="true">{step === "welcome" || step === "provider" ? "Your cloud" : label}</span>
          </div>
          <p className="step-now">Step {idx + 1} of {STEPS.length} · {STEPS[idx]?.[1]}</p>
        </div>
        {msg && <Notice tone="bad">{msg}</Notice>}
        {authPair && step !== "signin" && step !== "twofa" && (
          <SignInPrompt pair={authPair} onSignIn={() => { setMsg(""); setAdded(authPair); setAuthPair(undefined); setStep("signin"); }} />
        )}

        {step === "welcome" && (
          <div className="welcome">
            <div className="logo" aria-hidden="true"><Icon name="ferry" size={40} /></div>
            <h1>CloudFerry</h1>
            <p className="lead">Carries your files between your cloud and your desktop, both ways.</p>
            <p className="muted">It keeps the folders you choose in your home folder in sync with iCloud Drive, OneDrive or Google Drive, in the background.</p>
            <button className="primary big" onClick={() => setStep("provider")}>Get started</button>
            <button className="quiet" onClick={onCancel}>Not now</button>
          </div>
        )}

        {step === "provider" && (
          <div>
            <h2>Choose your cloud</h2>
            <p className="muted">CloudFerry syncs with one cloud at a time. You can switch later in Settings.</p>
            <div className="choices">
              {PROVIDERS.map((x) => (
                <button key={x.id} type="button" className="choice" autoFocus={x.id === provider} onClick={() => { setProvider(x.id); setStep("cloud"); }}>
                  <b>{x.label}</b><span>{x.how}</span>
                </button>
              ))}
            </div>
            <div className="buttons"><button type="button" onClick={() => setStep("welcome")}>Back</button></div>
          </div>
        )}

        {step === "cloud" && (
          <form onSubmit={(e) => {
            e.preventDefault();
            run(async () => {
              const name = freeName(existing, provider);
              setAdded(await api.addPair({ name, local: "", remote_path: cloudName.trim(), home_mode: true, provider }));
              setPair(name);
              setStep("signin");
            });
          }}>
            <h2>Your {cloud} folder</h2>
            <label htmlFor="cloudname">Folder name in {label}</label>
            <input id="cloudname" value={cloudName} autoFocus onChange={(e) => setCloudName(e.target.value)} />
            <p className="muted">CloudFerry only uses this folder in your {label}. Nothing else in your {cloud} is touched.</p>
            <div className="buttons">
              <button type="submit" className="primary" disabled={busy || !cloudName.trim()}>{busy ? "Setting up…" : "Next"}</button>
              <button type="button" disabled={busy} onClick={() => setStep("provider")}>Back</button>
            </div>
          </form>
        )}

        {(step === "signin" || step === "twofa") && (
          <SignIn pair={pair} flow={flow} label={label} phase={phase} onPhase={(p) => setStep(p)} onDone={afterSignIn} onCancel={onCancel}
            info={added} onPair={setAdded}
            preset={mock?.step === "signin" || mock?.step === "twofa" ? mock : undefined} />
        )}

        {step === "choose" && (
          <div>
            <h2>Choose folders</h2>
            <p className="muted">These are the folders in your home folder. Everything inside a folder you switch on is synced. Folders you leave off never leave this computer.</p>
            {syncNote(label) && <p className="muted">{syncNote(label)}</p>}
            {!list ? <Skeleton rows={5} label="Loading your folders" /> : (
              <ul className="frows">
                {root && <ChooseRow k={ROOT_KEY} title={ROOT_LABEL} sub={`${root.count} file${root.count === 1 ? "" : "s"}, not inside any folder`}
                  size={sizeText(root.size_bytes)} on={!!picked[ROOT_KEY]} locked={root.state !== "off"} onChange={(v) => setPicked((c) => ({ ...c, [ROOT_KEY]: v }))} />}
                {folders.map((f) => (
                  <ChooseRow key={f.name} k={f.name} title={f.name} sub={f.reason || f.note || (f.where === "cloud" ? `Only in ${cloud} so far. It will be downloaded here.` : "")}
                    size={sizeText(f.size_bytes)} on={!!picked[f.name]} locked={f.state !== "off" || !!f.reason} onChange={(v) => setPicked((c) => ({ ...c, [f.name]: v }))} />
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
            <p className="muted">
              Start only checks your folders against {cloud} in the background. Nothing is synced until you press Start on a checked folder in the main window. You can change this any time.
            </p>
            <div className="buttons">
              <button className="primary" disabled={chosen.length === 0 || busy} onClick={startChecks}>{busy ? "Starting…" : "Start"}</button>
              <button disabled={busy} onClick={onCancel}>Not now</button>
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
                <CloudContext.Provider value={label}><PreviewBody preview={legacy} /></CloudContext.Provider>
                <div className="buttons">
                  <button className="primary" disabled={busy} onClick={linkLegacy}>{busy ? "Starting…" : "Start syncing"}</button>
                  <button disabled={busy} onClick={onCancel}>Cancel</button>
                </div>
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
