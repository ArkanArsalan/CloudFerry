import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "./api";
import { Empty, Notice, Skeleton, Spinner, errText } from "./ui";
import { Icon } from "./icons";
import { ActRow } from "./Status";
import { Act, FILTERS, FilterId, actFromHistory, filterKind, filterMatches } from "./view";
import { Store } from "./store";
import { useCloud } from "./cloudContext";

const PAGE = 50;
const WANT = 20; // narrowed filters keep reading pages until this many rows match

/** The full history: filter by type, search file names, "Load more". */
export default function Activity(props: { store: Store }) {
  const { now } = props.store;
  const { name: cloud } = useCloud();
  const [filter, setFilter] = useState<FilterId>("all");
  const [text, setText] = useState("");
  const [q, setQ] = useState("");
  const [items, setItems] = useState<Act[]>([]);
  const [next, setNext] = useState(0);
  const [loading, setLoading] = useState(true);
  const [more, setMore] = useState(false);
  const [err, setErr] = useState("");
  const gen = useRef(0);

  useEffect(() => { const t = setTimeout(() => setQ(text.trim()), 300); return () => clearTimeout(t); }, [text]);

  /** Reads pages from `before` on. Uploads/downloads/deletes are narrowed here, so a page may add nothing. */
  const read = useCallback(async (before: number, base: Act[], g: number) => {
    let out = base;
    let cur = before;
    for (let i = 0; i < 6; i++) {
      const pg = await api.listHistory({ pair: "", kind: filterKind(filter), q, before: cur, limit: PAGE });
      if (g !== gen.current) return;
      const add = pg.entries.map((e) => actFromHistory(e, cloud)).filter((a): a is Act => a !== null && filterMatches(filter, a));
      out = [...out, ...add];
      cur = pg.next_before;
      if (cur === 0 || out.length - base.length >= WANT) break;
    }
    setItems(out);
    setNext(cur);
  }, [filter, q, cloud]);

  useEffect(() => {
    const g = ++gen.current;
    setLoading(true);
    setErr("");
    read(0, [], g).catch((e) => g === gen.current && setErr(errText(e))).finally(() => g === gen.current && setLoading(false));
  }, [read]);

  const loadMore = async () => {
    const g = ++gen.current;
    setMore(true);
    try { await read(next, items, g); } catch (e) { setErr(errText(e)); } finally { setMore(false); }
  };

  return (
    <section aria-labelledby="activity-h">
      <h1 id="activity-h" className="page-title">Activity</h1>
      <div className="toolbar">
        <div className="seg" role="group" aria-label="Show">
          {FILTERS.map((f) => (
            <button key={f.id} aria-pressed={filter === f.id} className={filter === f.id ? "on" : ""} onClick={() => setFilter(f.id)}>{f.label}</button>
          ))}
        </div>
        <div className="search">
          <label htmlFor="act-q" className="sr-only">Search file names</label>
          <Icon name="search" size={16} />
          <input id="act-q" type="search" placeholder="Search file names" value={text} onChange={(e) => setText(e.target.value)} />
        </div>
      </div>
      {err && <Notice tone="bad">{err}</Notice>}
      <div className="card flush">
        {loading ? <Skeleton rows={6} label="Loading activity" /> : items.length === 0 ? (
          q || filter !== "all"
            ? <Empty icon="search" title="Nothing matches">Try another type or a different search.</Empty>
            : <Empty icon="list" title="Nothing has happened yet">Uploads, downloads and changes will be listed here.</Empty>
        ) : (
          <ul className="acts">{items.map((a) => <ActRow key={a.key} a={a} now={now} absolute />)}</ul>
        )}
      </div>
      {!loading && next > 0 && (
        <div className="center"><button disabled={more} onClick={loadMore}>{more ? <><Spinner /> Loading…</> : "Load more"}</button></div>
      )}
    </section>
  );
}
