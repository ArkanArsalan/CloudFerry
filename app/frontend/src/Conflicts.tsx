import { useEffect, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import { Conflict, formatBytes, formatTime } from "./model";

type Keep = "original" | "copy" | "both";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** One row per conflict, both versions side by side; every choice is confirmed first. */
export default function Conflicts(props: {
  conflicts: Conflict[]; highlight?: string; now: number; reload: () => Promise<void>; setError: (m: string) => void;
}) {
  const { conflicts, highlight, reload, setError } = props;
  useEffect(() => {
    if (highlight) document.getElementById(`conflict-${highlight}`)?.scrollIntoView({ block: "center" });
  }, [highlight, conflicts.length]);
  const [asking, setAsking] = useState<{ key: string; keep: Keep } | null>(null);
  const [working, setWorking] = useState(false);

  const resolve = async (c: Conflict, keep: Keep) => {
    setWorking(true);
    setError("");
    try {
      await Service.ResolveConflict({ pair: c.pair, path: c.path, copy: c.copy, keep });
      setAsking(null);
    } catch (e) {
      setError(errText(e));
    } finally {
      setWorking(false);
    }
    await reload();
  };

  if (conflicts.length === 0) return <p className="muted">No conflicts. Nothing needs your decision.</p>;
  return (
    <section>
      <p className="muted">
        A conflict means the file changed in two places at once. CloudFerry kept both. The version you do not keep
        is moved to the CloudFerry trash, not deleted; you can bring it back with <code>cloudferry trash restore</code>.
      </p>
      {conflicts.map((c) => {
        const key = `${c.pair}/${c.copy}`;
        const q = asking?.key === key ? asking.keep : null;
        return (
          <article key={key} id={`conflict-${key}`} className={key === highlight ? "card conflict picked" : "card conflict"}>
            <div className="title">
              <h2>{c.path}</h2>
              <span className="muted">{c.pair}</span>
            </div>
            <div className="versions">
              <div>
                <strong>Original</strong>
                <p className="muted">{c.path}</p>
                <p className="muted">{c.original_mtime ? `${formatBytes(c.original_size)} · ${formatTime(c.original_mtime as any)}` : "missing"}</p>
              </div>
              <div>
                <strong>Conflict copy</strong>
                <p className="muted">{c.copy}</p>
                <p className="muted">{formatBytes(c.copy_size)} · {formatTime(c.copy_mtime as any)}</p>
              </div>
            </div>
            {q === null ? (
              <div className="buttons">
                <button disabled={working} onClick={() => setAsking({ key, keep: "original" })}>Keep this version (original)</button>
                <button disabled={working} onClick={() => setAsking({ key, keep: "copy" })}>Keep this version (copy)</button>
                <button disabled={working} onClick={() => setAsking({ key, keep: "both" })}>Keep both</button>
              </div>
            ) : (
              <div className="confirm" role="alertdialog">
                <p>
                  {q === "both"
                    ? "Keep both files as they are? The conflict will no longer be listed here."
                    : `Keep the ${q === "original" ? "original" : "conflict copy"}? The other version moves to the CloudFerry trash and the cloud is updated on the next sync.`}
                </p>
                <div className="buttons">
                  <button disabled={working} onClick={() => resolve(c, q)}>Yes, do it</button>
                  <button disabled={working} onClick={() => setAsking(null)}>Cancel</button>
                </div>
              </div>
            )}
          </article>
        );
      })}
    </section>
  );
}
