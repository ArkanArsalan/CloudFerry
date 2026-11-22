import { useEffect, useState } from "react";
import { api, Conflict } from "./api";
import { Empty, Notice, Skeleton } from "./ui";
import { Icon } from "./icons";
import { formatBytes } from "./model";
import { whenText } from "./view";
import { Store } from "./store";

type Keep = "original" | "copy" | "both";

const base = (p: string) => p.slice(p.lastIndexOf("/") + 1);

/** One card per conflict, both versions side by side. Keeping one asks first; the other goes to the trash. */
export default function Conflicts(props: { store: Store; highlight: string }) {
  const { store, highlight } = props;
  const { conflicts, now } = store;
  const [asking, setAsking] = useState<{ key: string; keep: Keep } | null>(null);

  useEffect(() => {
    if (highlight) document.getElementById(`conflict-${highlight}`)?.scrollIntoView({ block: "center" });
  }, [highlight, conflicts.length]);

  const resolve = async (c: Conflict, keep: Keep) => {
    setAsking(null);
    const ok = await store.act(() => api.resolveConflict({ pair: c.pair, path: c.path, copy: c.copy, keep }));
    if (ok) store.setNotice(keep === "both" ? `Kept both versions of ${base(c.path)}.` : `Kept one version of ${base(c.path)}. The other is in the trash.`);
    await store.reloadConflicts();
  };

  return (
    <section aria-labelledby="conflicts-h">
      <h1 id="conflicts-h" className="page-title">Conflicts</h1>
      {store.notice && <Notice tone="ok" onClose={() => store.setNotice("")}>{store.notice}</Notice>}
      {store.error && <Notice tone="bad" onClose={() => store.setError("")}>{store.error}</Notice>}
      {!store.loaded ? <Skeleton rows={2} label="Loading conflicts" /> : conflicts.length === 0 ? (
        <div className="card"><Empty icon="check-circle" title="No conflicts">When a file changes in two places, both versions are kept and shown here.</Empty></div>
      ) : (
        <>
          <p className="muted lead-note">The same file changed in two places, so CloudFerry kept both versions. Nothing was lost. Pick which one to keep, or keep both.</p>
          {conflicts.map((c) => {
            const key = `${c.pair}/${c.copy}`;
            const q = asking?.key === key ? asking.keep : null;
            const newer = c.original_mtime && c.copy_mtime ? (Date.parse(c.original_mtime) >= Date.parse(c.copy_mtime) ? "original" : "copy") : "";
            return (
              <article key={key} id={`conflict-${key}`} className={key === highlight ? "card conflict picked" : "card conflict"}>
                <h2><Icon name="conflict" size={18} /> {c.path}</h2>
                <div className="versions">
                  <div className="version">
                    <h3>Current version {newer === "original" && <span className="chip info">Newer</span>}</h3>
                    <p className="file">{base(c.path)}</p>
                    <p className="muted">{c.original_mtime ? `${formatBytes(c.original_size)} · ${whenText(c.original_mtime, now)}` : "This version no longer exists"}</p>
                  </div>
                  <div className="version">
                    <h3>Other version {newer === "copy" && <span className="chip info">Newer</span>}</h3>
                    <p className="file">{base(c.copy)}</p>
                    <p className="muted">{c.copy_mtime ? `${formatBytes(c.copy_size)} · ${whenText(c.copy_mtime, now)}` : `${formatBytes(c.copy_size)}`}</p>
                  </div>
                </div>
                {q ? (
                  <div className="confirm" role="alertdialog" aria-label="Confirm">
                    <p>{q === "original" ? "Keep current version?" : "Keep other version?"} The version you don't keep goes to the trash.</p>
                    <div className="buttons">
                      <button className="primary" disabled={store.busy} onClick={() => resolve(c, q)}>Yes, keep it</button>
                      <button disabled={store.busy} onClick={() => setAsking(null)}>Cancel</button>
                    </div>
                  </div>
                ) : (
                  <>
                    <div className="buttons">
                      <button disabled={store.busy} onClick={() => setAsking({ key, keep: "original" })}>Keep current version</button>
                      <button disabled={store.busy} onClick={() => setAsking({ key, keep: "copy" })}>Keep other version</button>
                      <button disabled={store.busy} onClick={() => resolve(c, "both")}>Keep both</button>
                    </div>
                    <p className="muted">The version you don't keep goes to the trash.</p>
                  </>
                )}
              </article>
            );
          })}
        </>
      )}
    </section>
  );
}
