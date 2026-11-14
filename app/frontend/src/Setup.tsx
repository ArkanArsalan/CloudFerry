import { useEffect, useState } from "react";
import { Dialogs } from "@wailsio/runtime";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import type { LinkPreview, LoginStep } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";

type Step = "folder" | "connect" | "preview" | "done";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** A free pair name: "icloud", then "icloud-2", ... */
function freeName(existing: string[]): string {
  let n = "icloud";
  for (let i = 2; existing.includes(n); i++) n = `icloud-${i}`;
  return n;
}

/**
 * The first-run flow (docs/DECISIONS.md D-039): choose a folder, connect
 * iCloud, look at the preview, link. With mode "signin" only the second step
 * runs, for a pair that already works but needs a new sign-in.
 */
export default function Setup(props: {
  pair: string; mode: "first" | "signin"; existing: string[]; onClose: () => void; onCancel: () => void;
}) {
  const { mode, existing, onClose, onCancel } = props;
  const [pair, setPair] = useState(props.pair);
  const [step, setStep] = useState<Step>(props.pair ? "connect" : "folder");
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState("");

  const [folder, setFolder] = useState("");
  const [cloudName, setCloudName] = useState("Fedora Link");
  const [appleId, setAppleId] = useState("");
  const [password, setPassword] = useState("");
  const [login, setLogin] = useState<LoginStep | null>(null);
  const [answer, setAnswer] = useState("");
  const [preview, setPreview] = useState<LinkPreview | null>(null);

  useEffect(() => {
    if (!props.pair) Service.DefaultFolder().then(setFolder, () => {});
  }, [props.pair]);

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

  const browse = () =>
    run(async () => {
      const r = await Dialogs.OpenFile({
        CanChooseDirectories: true, CanChooseFiles: false, CanCreateDirectories: true,
        Title: "Choose a folder on this computer", Directory: folder || undefined,
      });
      const picked = Array.isArray(r) ? r[0] : r;
      if (picked) setFolder(picked);
    });

  const addFolder = () =>
    run(async () => {
      const name = freeName(existing);
      await Service.AddPair({ name, local: folder.trim(), remote_path: cloudName.trim() });
      setPair(name);
      setStep("connect");
    });

  const afterLogin = async (st: LoginStep) => {
    setLogin(st);
    setAnswer(st.question?.default ?? "");
    if (!st.done) return;
    if (mode === "signin") setStep("done");
    else await loadPreview();
  };

  const loadPreview = async () => {
    setStep("preview");
    setPreview(null);
    setMsg("");
    try {
      setPreview(await Service.LinkPreview(pair));
    } catch (e) {
      setMsg(errText(e));
    }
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

  const link = () =>
    run(async () => {
      await Service.LinkApply(pair, preview!.token);
      setStep("done");
    });

  return (
    <section className="card setup" aria-label="Set up CloudFerry">
      {msg && <p className="error" role="alert">{msg}</p>}

      {step === "folder" && (
        <form onSubmit={(e) => { e.preventDefault(); addFolder(); }}>
          <h2>1. Choose a folder on this computer</h2>
          <p className="muted">Files in this folder are kept in sync with your iCloud Drive. It is created if it does not exist.</p>
          <div className="row">
            <input aria-label="Folder on this computer" value={folder} onChange={(e) => setFolder(e.target.value)} />
            <button type="button" disabled={busy} onClick={browse}>Browse…</button>
          </div>
          <label>Name of the folder in iCloud Drive
            <input value={cloudName} onChange={(e) => setCloudName(e.target.value)} />
          </label>
          <p className="muted">You can change the name. Only this folder in iCloud Drive is synced; the rest of your iCloud Drive is not touched.</p>
          <div className="buttons">
            <button type="submit" disabled={busy || !folder.trim() || !cloudName.trim()}>Next</button>
            <button type="button" disabled={busy} onClick={onCancel}>Not now</button>
          </div>
        </form>
      )}

      {step === "connect" && !(login && !login.done && login.question) && (
        <form onSubmit={(e) => { e.preventDefault(); signIn(); }}>
          <h2>{mode === "signin" ? "Sign in to iCloud again" : "2. Connect iCloud"}</h2>
          <p className="muted">Use your regular Apple ID password (app-specific passwords do not work). Your password is passed to rclone and not stored by CloudFerry.</p>
          <label>Apple ID
            <input type="email" autoComplete="username" value={appleId} onChange={(e) => setAppleId(e.target.value)} />
          </label>
          <label>Password
            <input type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </label>
          <div className="buttons">
            <button type="submit" disabled={busy || !appleId.trim() || !password}>{busy ? "Signing in…" : "Sign in"}</button>
            <button type="button" disabled={busy} onClick={onCancel}>Not now</button>
          </div>
        </form>
      )}

      {step === "connect" && login && !login.done && login.question && (
        <form onSubmit={(e) => { e.preventDefault(); sendAnswer(); }}>
          <h2>{mode === "signin" ? "Sign in to iCloud again" : "2. Connect iCloud"}</h2>
          {login.error && <p className="error" role="alert">{login.error}</p>}
          <p>{login.question.help}</p>
          <label>Your answer
            <input type={login.question.secret ? "password" : "text"} autoFocus autoComplete="one-time-code"
              value={answer} onChange={(e) => setAnswer(e.target.value)} />
          </label>
          <div className="buttons">
            <button type="submit" disabled={busy}>{busy ? "Checking…" : "Continue"}</button>
            <button type="button" disabled={busy} onClick={onCancel}>Not now</button>
          </div>
        </form>
      )}

      {step === "preview" && (
        <div>
          <h2>3. Preview</h2>
          {!preview && !msg && <p className="muted">Comparing the two folders…</p>}
          {!preview && msg && <div className="buttons"><button onClick={loadPreview}>Try again</button><button onClick={onCancel}>Not now</button></div>}
          {preview && (
            <>
              <p className="paths">{preview.local} <span aria-label="syncs with">↔</span> {preview.remote}</p>
              <PreviewList title="will be uploaded to iCloud" items={preview.uploads ?? []} total={preview.upload_count} />
              <PreviewList title="will be downloaded to this computer" items={preview.downloads ?? []} total={preview.download_count} />
              <PreviewList title="exist in both places with different content: both versions are kept"
                items={(preview.renames ?? []).map((r) => `${r.path}: your copy becomes ${r.local_becomes}, the iCloud copy keeps its name`)}
                total={preview.rename_count} />
              <p>{preview.identical} file{preview.identical === 1 ? " is" : "s are"} identical in both places.</p>
              {preview.size_only && (
                <p className="warn">iCloud offers no checksums, so files were compared by size only. A file whose content changed but whose size did not could be treated as identical.</p>
              )}
              <p><strong>No file will be deleted.</strong></p>
              <div className="buttons">
                <button disabled={busy} onClick={link}>{busy ? "Linking…" : "Link"}</button>
                <button disabled={busy} onClick={onCancel}>Cancel</button>
              </div>
              {busy && <p className="muted">The first sync can take a while for a big folder. You can close this window; it keeps going.</p>}
            </>
          )}
        </div>
      )}

      {step === "done" && (
        <div>
          <h2>{mode === "signin" ? "Signed in" : "Syncing started"}</h2>
          <p>{mode === "signin" ? "CloudFerry will sync again now." : "Your folder and iCloud Drive are now kept in sync, both ways."}</p>
          <div className="buttons"><button onClick={onClose}>Done</button></div>
        </div>
      )}
    </section>
  );
}

function PreviewList(props: { title: string; items: string[]; total: number }) {
  const { title, items, total } = props;
  return (
    <div>
      <p>{total} file{total === 1 ? "" : "s"} {title}{total > 0 ? ":" : "."}</p>
      {total > 0 && (
        <ul className="plist">
          {(items ?? []).map((i) => <li key={i}>{i}</li>)}
          {total > (items ?? []).length && <li className="muted">and {total - (items ?? []).length} more</li>}
        </ul>
      )}
    </div>
  );
}
