import { ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { api, CloudEdit, CloudJob } from "./api";
import { baseName, parentPath, pendingEdits, uploadedText } from "./explorerModel";
import { Confirm } from "./ExplorerDialogs";
import { errText, Notice } from "./ui";
import { Icon } from "./icons";

const EVERY = 20_000;

interface Props {
  pair: string;
  label: string;
  /** Changes when a transfer started or ended. */
  bump: number;
  ask: <T>(render: (done: (v: T) => void) => ReactNode) => Promise<T>;
  /** Follows an upload; resolves with the finished job, or null if it was lost. */
  follow: (job: CloudJob) => Promise<CloudJob | null>;
  onError: (message: string) => void;
  toast: (message: string) => void;
}

/** Opened copies that were changed on this computer and not sent back yet. Nothing here = nothing shown. */
export default function CloudEdits(props: Props) {
  const { pair, label, bump } = props;
  const [edits, setEdits] = useState<CloudEdit[]>([]);
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState<string[]>([]);
  const seq = useRef(0);

  const read = useCallback(() => {
    const mine = ++seq.current;
    api.cloudEdits(pair).then(
      (e) => { if (mine === seq.current) { setEdits(e); setErr(""); } },
      (e) => { if (mine === seq.current) setErr(errText(e)); }, // what was listed stays
    );
  }, [pair]);

  useEffect(() => { setEdits([]); setErr(""); }, [pair]);
  useEffect(() => { read(); }, [read, bump]);
  useEffect(() => {
    const t = window.setInterval(() => { if (!document.hidden) read(); }, EVERY);
    window.addEventListener("focus", read);
    return () => { clearInterval(t); window.removeEventListener("focus", read); seq.current++; };
  }, [read]);

  const upload = async (e: CloudEdit) => {
    setBusy((b) => [...b, e.id]);
    props.onError("");
    try {
      const job = await props.follow(await api.cloudUploadEdit(pair, e.id));
      const said = job?.state === "done" ? uploadedText(e, job.results?.[0]) : "";
      if (said) props.toast(said);
    } catch (x) { props.onError(errText(x)); }
    setBusy((b) => b.filter((id) => id !== e.id));
    read();
  };

  const discard = async (e: CloudEdit) => {
    const yes = await props.ask<boolean>((done) => (
      <Confirm title={`Discard your changes to "${baseName(e.path)}"?`} ok="Discard changes" danger onDone={done}>
        <p>The changed copy on this computer is thrown away and cannot be brought back. The file in your {label} is not touched.</p>
      </Confirm>
    ));
    if (!yes) return;
    try { await api.cloudDiscardEdit(pair, e.id); } catch (x) { props.onError(errText(x)); }
    read();
  };

  const shown = pendingEdits(edits);
  if (!shown.length && !err) return null;
  return (
    <section className="card flush xp-edits" aria-labelledby="edits-h">
      <h2 id="edits-h">Edited files</h2>
      {err && (
        <div className="xp-edits-err">
          <Notice tone="bad">Could not check for edited files. {err}</Notice>
          <button onClick={read}>Try again</button>
        </div>
      )}
      <ul>
        {shown.map((e) => {
          const name = baseName(e.path);
          const clash = e.state === "conflict";
          const going = busy.includes(e.id);
          return (
            <li key={e.id}>
              <div className="xp-edit">
                <div className="xp-edit-line">
                  <strong title={e.local}>{name}</strong>
                  <span className={clash ? "chip bad" : "chip warn"}><Icon name={clash ? "alert" : "pencil"} size={12} />{clash ? "Cloud file changed or gone" : "Not uploaded"}</span>
                </div>
                <p className="muted">
                  In {[label, ...parentPath(e.path).split("/").filter(Boolean)].join(" / ")}
                  {clash && ". If a file still has this name, yours is added beside it as a conflicted copy; if not, yours is uploaded under this name."}
                </p>
              </div>
              <div className="xp-edit-do">
                <button onClick={() => upload(e)} disabled={going} aria-label={`Upload changes to ${name}`}>
                  <Icon name="upload" size={16} /> {going ? "Uploading…" : "Upload changes"}
                </button>
                <button onClick={() => discard(e)} disabled={going} aria-label={`Discard changes to ${name}`}>Discard</button>
              </div>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
