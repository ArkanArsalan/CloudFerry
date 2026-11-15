import { useCallback, useEffect, useRef, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import type { HomeFolderList, LinkPreview, LoginStep } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";
import FolderRows, { LinkState, ROOT_KEY, counting, settingUp } from "./FolderRows";
import { formatBytes } from "./model";

type Step = "welcome" | "cloud" | "signin" | "choose" | "preview" | "start" | "legacy";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));
const STEPS = ["Connect", "Choose", "Preview", "Start"];
const STEP_INDEX: Partial<Record<Step, number>> = { cloud: 0, signin: 0, choose: 1, preview: 2, start: 3 };

/** A free pair name: "icloud", then "icloud-2", ... */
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
 * The first-run flow (D-048): welcome, cloud folder name, Apple sign-in with
 * 2FA, choose folders, preview, start. With mode "signin" only the sign-in
 * runs. An old non-home pair that is not linked yet gets the old preview+link.
 * Nothing syncs before "Start syncing".
 */
export default function Setup(props: {
  pair: string; mode: "first" | "signin"; existing: string[]; onClose: () => void; onCancel: () => void;
}) {
  const { mode, existing, onClose, onCancel } = props;
  const [pair, setPair] = useState(props.pair);
  const [step, setStep] = useState<Step>(props.pair ? "signin" : "welcome");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");
  const [signedIn, setSignedIn] = useState(false);

  const [cloudName, setCloudName] = useState("Fedora Link");
  const [appleId, setAppleId] = useState("");
  const [password, setPassword] = useState("");
  const [login, setLogin] = useState<LoginStep | null>(null);
  const [answer, setAnswer] = useState("");

  const [list, setList] = useState<HomeFolderList | null>(null);
  const [picked, setPicked] = useState<Record<string, boolean>>({});
  const seen = useRef(new Set<string>());
  const [items, setItems] = useState<Item[]>([]);
  const [fresh, setFresh] = useState(false); // the list was read again after the last apply
  const [legacy, setLegacy] = useState<LinkPreview | null>(null);
  const alive = useRef(true);
  useEffect(() => () => { alive.current = false; }, []);

  const run = async (f: () => Promise<void>) => {
    setBusy(true);
    setMsg("");
    try {
      await f();
    } catch (e) {
      setMsg(errText(e));
    } finally {
      setBusy(false);
    }
  };

  const addPair = () =>
    run(async () => {
      const name = freeName(existing);
      await Service.AddPair({ name, local: "", remote_path: cloudName.trim(), home_mode: true });
      setPair(name);
      setStep("signin");
    });

  const afterLogin = async (st: LoginStep) => {
    setLogin(st);
    setAnswer(st.question?.default ?? "");
    if (!st.done) return;
    setSignedIn(true);
    if (mode === "signin") return;
    await loadChoices();
  };

  const signIn = () =>
    run(async () => {
      const pw = password;
      setPassword(""); // the app keeps it no longer than this call
      await afterLogin(await Service.LoginStart(pair, { apple_id: appleId.trim(), password: pw }));
    });

  const sendAnswer = () =>
    run(async () => {
      await afterLogin(await Service.LoginContinue(pair, { state: login?.state ?? "", answer }));
    });

  // Folder choice: pre-toggle what the daemon suggests, only for folders not seen before.
  const fetchList = useCallback(async () => {
    const l = await Service.HomeFolders(pair);
    if (!alive.current) return l;
    setList(l);
    setPicked((cur) => {
      const next = { ...cur };
      for (const f of l.folders ?? []) {
        if (seen.current.has(f.name)) continue;
        seen.current.add(f.name);
        next[f.name] = f.state === "on" || (f.suggested && !f.reason);
      }
      if (l.root_files && !seen.current.has(ROOT_KEY)) {
        seen.current.add(ROOT_KEY);
        next[ROOT_KEY] = true;
      }
      return next;
    });
    return l;
  }, [pair]);

  const loadChoices = async () => {
    const l = await fetchList();
    if (l.home_mode) setStep("choose");
    else await loadLegacy();
  };

  const loadLegacy = async () => {
    setStep("legacy");
    setLegacy(null);
    setMsg("");
    try {
      setLegacy(await Service.LinkPreview(pair));
    } catch (e) {
      setMsg(errText(e));
    }
  };

  const linkLegacy = () =>
    run(async () => {
      await Service.LinkApply(pair, legacy!.token);
      setStep("start");
    });

  // Sizes are counted in the background: ask again every few seconds until all are known.
  useEffect(() => {
    if (step !== "choose" || !list || !counting(list.folders ?? [])) return;
    const t = setInterval(() => { fetchList().catch(() => {}); }, 3000);
    return () => clearInterval(t);
  }, [step, list, fetchList]);

  // A resumed sign-in of a pair that already works ends here.
  const folders = list?.folders ?? [];
  const root = list?.root_files ?? null;
  const isOn = (k: string) => !!picked[k];
  const alreadyOn = (k: string) => (k === ROOT_KEY ? root?.state === "on" : folders.find((f) => f.name === k)?.state === "on");
  const chosen = [...(root ? [ROOT_KEY] : []), ...folders.map((f) => f.name)].filter((k) => isOn(k) && !alreadyOn(k));
  const totalKnown = chosen.every((k) => (k === ROOT_KEY ? true : (folders.find((f) => f.name === k)?.size_bytes ?? 0) >= 0));
  const totalBytes = chosen.reduce((n, k) => n + Math.max(0, k === ROOT_KEY ? root?.size_bytes ?? 0 : folders.find((f) => f.name === k)?.size_bytes ?? 0), 0);

  const setItem = (key: string, patch: Partial<Item>) =>
    alive.current && setItems((cur) => cur.map((i) => (i.key === key ? { ...i, ...patch } : i)));

  // Preview every chosen folder in turn. A failure only drops that folder.
  const startPreview = async () => {
    const todo = chosen.map<Item>((k) => ({ key: k, label: k === ROOT_KEY ? "Files in your home folder" : k, status: "checking" }));
    setItems(todo);
    setMsg("");
    setStep("preview");
    for (const it of todo) {
      if (!alive.current) return;
      try {
        const pv = it.key === ROOT_KEY ? await Service.HomeFilesPreview(pair) : await Service.HomeFolderPreview(pair, it.key);
        setItem(it.key, { status: "ready", preview: pv });
      } catch (e) {
        setItem(it.key, { status: "failed", error: errText(e) });
      }
    }
  };

  // Post every previewed item (the daemon queues them and runs them one at a time,
  // each with the token its preview gave), then follow them in the folder list.
  const startSyncing = async () => {
    setStep("start");
    setFresh(false);
    for (const it of items.filter((i) => i.status === "ready")) {
      if (!alive.current) return;
      setItem(it.key, { status: "applying" });
      try {
        if (it.key === ROOT_KEY) await Service.HomeFilesApply(pair, it.preview!.token);
        else await Service.HomeFolderApply(pair, it.key, it.preview!.token);
        setItem(it.key, { status: "done" });
      } catch (e) {
        setItem(it.key, { status: "failed", error: errText(e) });
      }
    }
    try {
      await fetchList();
    } catch (e) {
      setMsg(errText(e));
    }
    if (alive.current) setFresh(true);
  };
  const linkOf = (k: string) => (k === ROOT_KEY ? root : folders.find((f) => f.name === k));
  const posting = step === "start" && items.some((i) => i.status === "applying" || i.status === "ready");
  const running = step === "start" && (posting || !fresh && items.some((i) => i.status === "done") ||
    items.some((i) => i.status === "done" && settingUp(linkOf(i.key)?.state)));
  const failedLink = (i: Item) => i.status === "failed" || (i.status === "done" && fresh && !posting && linkOf(i.key)?.state === "off");
  // While links run in the daemon, read their state and progress every 1.5 s.
  useEffect(() => {
    if (!running || posting) return;
    const t = setInterval(() => { fetchList().catch(() => {}); }, 1500);
    return () => clearInterval(t);
  }, [running, posting, fetchList]);

  const sum = (f: (p: LinkPreview) => number) => items.reduce((n, i) => n + (i.preview ? f(i.preview) : 0), 0);
  const checking = items.some((i) => i.status === "checking");
  const readyCount = items.filter((i) => i.status === "ready").length;

  const asking = login && !login.done && login.question;
  const stepIdx = STEP_INDEX[step];

  return (
    <section className="setup-page" aria-label="Set up CloudFerry">
      <div className="setup-card">
        {mode === "first" && stepIdx !== undefined && (
          <ol className="stepper" aria-label="Progress">
            {STEPS.map((s, i) => (
              <li key={s} className={i < stepIdx ? "done" : i === stepIdx ? "current" : ""} aria-current={i === stepIdx ? "step" : undefined}>
                <span className="dot">{i < stepIdx ? "✓" : i + 1}</span>{s}
              </li>
            ))}
          </ol>
        )}
        {msg && <p className="error" role="alert">{msg}</p>}

        {step === "welcome" && (
          <div className="welcome">
            <div className="logo" aria-hidden="true">⇄</div>
            <h1>CloudFerry</h1>
            <p className="lead">Keeps the folders in your home folder in sync with iCloud Drive, both ways.</p>
            <button className="primary big" onClick={() => setStep("cloud")}>Connect to iCloud</button>
            <p className="muted">Nothing is synced until you say so.</p>
            <button className="quiet" onClick={onCancel}>Not now</button>
          </div>
        )}

        {step === "cloud" && (
          <form onSubmit={(e) => { e.preventDefault(); addPair(); }}>
            <h2>Name of your iCloud folder</h2>
            <label>Cloud folder name
              <input value={cloudName} autoFocus onChange={(e) => setCloudName(e.target.value)} />
            </label>
            <p className="muted">Only this folder in iCloud Drive is used. The rest of your iCloud Drive is never touched. You can rename it later in iCloud.</p>
            <div className="buttons">
              <button type="submit" className="primary" disabled={busy || !cloudName.trim()}>Next</button>
              <button type="button" disabled={busy} onClick={() => setStep("welcome")}>Back</button>
            </div>
          </form>
        )}

        {step === "signin" && signedIn && mode === "signin" && (
          <div className="welcome">
            <h2>Signed in</h2>
            <p>CloudFerry will sync again now.</p>
            <button className="primary" onClick={onClose}>Done</button>
          </div>
        )}

        {step === "signin" && !signedIn && !asking && (
          <form onSubmit={(e) => { e.preventDefault(); signIn(); }}>
            <h2>{mode === "signin" ? "Sign in to iCloud again" : "Sign in to iCloud"}</h2>
            <p className="muted">Use your regular Apple ID password (app-specific passwords do not work). It is passed to rclone and not stored by CloudFerry.</p>
            <label>Apple ID
              <input type="email" autoComplete="username" autoFocus value={appleId} onChange={(e) => setAppleId(e.target.value)} />
            </label>
            <label>Password
              <input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </label>
            {busy && <p className="working"><span className="spinner" aria-hidden="true" /> Talking to Apple. This can take a moment…</p>}
            <div className="buttons">
              <button type="submit" className="primary" disabled={busy || !appleId.trim() || !password}>{busy ? "Signing in…" : "Sign in"}</button>
              <button type="button" disabled={busy} onClick={onCancel}>Not now</button>
            </div>
          </form>
        )}

        {step === "signin" && !signedIn && asking && (
          <form onSubmit={(e) => { e.preventDefault(); sendAnswer(); }}>
            <h2>Two-factor code</h2>
            {login!.error && <p className="error" role="alert">{login!.error}</p>}
            <p className="lead small">Enter the code shown on your iPhone.</p>
            {login!.question!.help && <p className="muted">{login!.question!.help}</p>}
            <label>Code
              <input type={login!.question!.secret ? "password" : "text"} inputMode="numeric" autoFocus autoComplete="one-time-code"
                value={answer} onChange={(e) => setAnswer(e.target.value)} />
            </label>
            {busy && <p className="working"><span className="spinner" aria-hidden="true" /> Checking the code…</p>}
            <div className="buttons">
              <button type="submit" className="primary" disabled={busy || !answer.trim()}>{busy ? "Checking…" : "Continue"}</button>
              <button type="button" disabled={busy} onClick={onCancel}>Not now</button>
            </div>
          </form>
        )}

        {step === "choose" && (
          <div>
            <h2>Choose what to sync</h2>
            <p className="muted">Folders directly in your home folder. Everything inside a switched-on folder is synced.</p>
            <FolderRows folders={folders} root={root} isOn={isOn} disabled={(k) => alreadyOn(k) === true}
              onToggle={(k, next) => setPicked((c) => ({ ...c, [k]: next }))} />
            {folders.length === 0 && !root && <p className="muted">There are no folders in your home folder to sync.</p>}
            <p className="total" aria-live="polite">
              {chosen.length} selected · {totalKnown ? formatBytes(totalBytes) : `${formatBytes(totalBytes)} so far, counting…`}
              {counting(folders) && <span className="spinner" aria-hidden="true" />}
            </p>
            <p className="muted">Nothing is synced until you press Start. You can switch any folder off again later.</p>
            <div className="buttons">
              <button className="primary" disabled={chosen.length === 0} onClick={startPreview}>Next: see what will happen</button>
              <button onClick={onCancel}>Not now</button>
            </div>
          </div>
        )}

        {step === "preview" && (
          <div>
            <h2>What will happen</h2>
            {checking && <p className="working"><span className="spinner" aria-hidden="true" /> Comparing your folders with iCloud. This can take a while…</p>}
            <ul className="items">
              {items.map((i) => (
                <li key={i.key} className={i.status}>
                  <strong>{i.label}</strong>
                  <span className="muted">
                    {i.status === "checking" && "checking…"}
                    {i.status === "ready" && i.preview && `${i.preview.upload_count} to upload · ${i.preview.download_count} to download · ${i.preview.rename_count} kept twice`}
                    {i.status === "failed" && <span className="bad">{i.error}</span>}
                  </span>
                </li>
              ))}
            </ul>
            {!checking && readyCount > 0 && (
              <div className="totals">
                <div><b>{sum((p) => p.upload_count)}</b><span>to upload</span></div>
                <div><b>{sum((p) => p.download_count)}</b><span>to download</span></div>
                <div><b>{sum((p) => p.rename_count)}</b><span>kept twice</span></div>
              </div>
            )}
            {!checking && <p className="muted"><strong>No file will be deleted.</strong> Files that differ on both sides are kept as two versions.</p>}
            <div className="buttons">
              <button className="primary" disabled={checking || readyCount === 0} onClick={startSyncing}>Start syncing</button>
              <button disabled={checking} onClick={() => setStep("choose")}>Back</button>
              <button disabled={checking} onClick={onCancel}>Cancel</button>
            </div>
          </div>
        )}

        {step === "legacy" && (
          <div>
            <h2>What will happen</h2>
            {!legacy && !msg && <p className="working"><span className="spinner" aria-hidden="true" /> Comparing the two folders…</p>}
            {!legacy && msg && <div className="buttons"><button onClick={loadLegacy}>Try again</button><button onClick={onCancel}>Not now</button></div>}
            {legacy && (
              <>
                <p className="paths">{legacy.local} <span aria-label="syncs with">↔</span> {legacy.remote}</p>
                <div className="totals">
                  <div><b>{legacy.upload_count}</b><span>to upload</span></div>
                  <div><b>{legacy.download_count}</b><span>to download</span></div>
                  <div><b>{legacy.rename_count}</b><span>kept twice</span></div>
                </div>
                <p><strong>No file will be deleted.</strong></p>
                <div className="buttons">
                  <button className="primary" disabled={busy} onClick={linkLegacy}>{busy ? "Linking…" : "Start syncing"}</button>
                  <button disabled={busy} onClick={onCancel}>Cancel</button>
                </div>
              </>
            )}
          </div>
        )}

        {step === "start" && (
          <div>
            <h2>{running ? "Setting up…" : items.some(failedLink) ? "Finished, with problems" : "You are all set"}</h2>
            {items.length > 0 && (
              <ul className="items">
                {items.filter((i) => i.status !== "checking").map((i) => {
                  const l = linkOf(i.key);
                  return (
                    <li key={i.key} className={i.status}>
                      <strong>{i.label}</strong>
                      <span className="muted">
                        {i.status === "ready" && "waiting…"}
                        {i.status === "applying" && <><span className="spinner" aria-hidden="true" /> starting…</>}
                        {i.status === "done" && (!fresh || !l || l.state === "queued") && "waiting for its turn…"}
                        {i.status === "done" && fresh && l?.state === "linking" && <LinkState state="linking" progress={l.progress} label={i.label} />}
                        {i.status === "done" && fresh && l?.state === "on" && "✓ on"}
                        {i.status === "done" && fresh && l?.state === "off" && <span className="bad">not switched on: {l.note || "it did not start"}</span>}
                        {i.status === "failed" && <span className="bad">not started: {i.error}</span>}
                      </span>
                    </li>
                  );
                })}
              </ul>
            )}
            {running ? (
              <>
                <p className="muted">The first sync can take a while for big folders. It runs in the background, so you do not have to wait here: nothing is lost if you close this window or the app.</p>
                <div className="buttons"><button onClick={onClose}>Continue in the background</button></div>
              </>
            ) : (
              <>
                <p>{items.length === 0 ? "Your folder and iCloud Drive are now kept in sync, both ways." : "Your files are kept in sync with iCloud Drive, both ways. You can switch folders on or off on the main screen."}</p>
                <div className="buttons"><button className="primary" onClick={onClose}>Open CloudFerry</button></div>
              </>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
