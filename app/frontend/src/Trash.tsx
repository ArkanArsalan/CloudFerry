import { useCallback, useEffect, useState } from "react";
import { api, TrashItem } from "./api";
import { Empty, Notice, Skeleton, errText } from "./ui";
import { Icon } from "./icons";
import { formatBytes, relativeTime } from "./model";
import { dayLabel, retentionDays } from "./view";
import { Store } from "./store";

/** CloudFerry's trash on this computer, grouped by day, with Restore. */
export default function Trash(props: { store: Store }) {
  const { store } = props;
  const [items, setItems] = useState<TrashItem[] | null>(null);
  const [err, setErr] = useState("");
  const [msg, setMsg] = useState("");
  const [working, setWorking] = useState("");

  const load = useCallback(async () => {
    try { setItems(await api.listTrash()); setErr(""); } catch (e) { setErr(errText(e)); setItems([]); }
  }, []);
  useEffect(() => { load(); }, [load]);

  const restore = async (t: TrashItem) => {
    const key = `${t.run_id}/${t.path}`;
    setWorking(key);
    setMsg("");
    try {
      const as = await api.restoreTrash(t.pair, t.run_id, t.path);
      setMsg(`Restored ${t.path.slice(t.path.lastIndexOf("/") + 1)}${as && as !== t.path ? ` as ${as}` : ""}.`);
      await load();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setWorking("");
    }
  };

  // Group by run: files removed together share a time.
  const groups: { label: string; items: TrashItem[] }[] = [];
  for (const t of [...(items ?? [])].sort((a, b) => Date.parse(b.run_time) - Date.parse(a.run_time))) {
    const label = dayLabel(t.run_time, store.now);
    const g = groups.find((x) => x.label === label);
    if (g) g.items.push(t); else groups.push({ label, items: [t] });
  }
  const days = retentionDays(store.config?.pairs?.find((p) => p.name === store.home?.name)?.trash_retention ?? store.config?.pairs?.[0]?.trash_retention);
  const keepNote = store.config ? (days ? `Items are removed after ${days} days.` : "Items are kept until you remove them.") : "Items are removed after a while.";

  return (
    <section aria-labelledby="trash-h">
      <h1 id="trash-h" className="page-title">Trash</h1>
      <p className="muted lead-note">Files deleted by a sync wait here, so a mistake is never final. {keepNote}</p>
      {msg && <Notice tone="ok" onClose={() => setMsg("")}>{msg}</Notice>}
      {err && <Notice tone="bad" onClose={() => setErr("")}>{err}</Notice>}
      {items === null ? <div className="card flush"><Skeleton rows={4} label="Loading the trash" /></div> : groups.length === 0 ? (
        <div className="card"><Empty icon="trash" title="The trash is empty">Files that a sync removes from this computer wait here before they are gone.</Empty></div>
      ) : groups.map((g) => (
        <div key={g.label} className="trash-group">
          <h2 className="group-h">{g.label}</h2>
          <ul className="card flush acts">
            {g.items.map((t) => {
              const key = `${t.run_id}/${t.path}`;
              return (
                <li key={key} className="act">
                  <span className="act-icon"><Icon name="file" size={18} /></span>
                  <div className="act-text">
                    <span className="act-path">{t.path}</span>
                    <span className="muted">{formatBytes(t.size)} · removed {relativeTime(t.run_time, store.now)}</span>
                  </div>
                  <button disabled={working !== ""} onClick={() => restore(t)} aria-label={`Restore ${t.path}`}>
                    <Icon name="restore" size={16} /> {working === key ? "Restoring…" : "Restore"}
                  </button>
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </section>
  );
}
