import { useCallback, useEffect, useRef, useState } from "react";
import "./explorer.css";
import { api, CloudListing } from "./api";
import { Empty, Notice, Skeleton, errText } from "./ui";
import { Icon } from "./icons";
import { formatBytes, relativeTime } from "./model";
import { crumbs, hasTime, joinPath, sizeText, syncBadge } from "./explorer";
import { Store } from "./store";

/** Read-only look into the whole iCloud Drive of a pair, one folder at a time (FR-27, D-056). */
export default function Explorer(props: { store: Store }) {
  const { store } = props;
  const pairs = store.pairs;
  const [chosen, setChosen] = useState("");
  const pair = pairs.find((p) => p.name === chosen) ?? pairs[0];
  const pairName = pair?.name ?? "";
  const signedOut = !!pair?.signed_out;

  const [path, setPath] = useState("");
  const [listing, setListing] = useState<CloudListing | null>(null);
  const [err, setErr] = useState("");
  const [loading, setLoading] = useState(false);
  const seq = useRef(0); // answers of older requests are ignored

  const load = useCallback((name: string, p: string) => {
    const mine = ++seq.current;
    if (!name) { setLoading(false); return; }
    setLoading(true);
    setErr("");
    api.listCloud(name, p).then(
      (l) => { if (mine === seq.current) { setListing(l); setLoading(false); } },
      (e) => { if (mine === seq.current) { setListing(null); setErr(errText(e)); setLoading(false); } },
    );
  }, []);

  useEffect(() => {
    if (signedOut) { seq.current++; setLoading(false); setListing(null); setErr(""); return; }
    load(pairName, path);
  }, [load, pairName, path, signedOut]);

  const open = (p: string) => { setListing(null); setPath(p); };
  const entries = listing?.entries ?? [];
  const inCloudFolder = !!listing?.inside_cloud_folder;
  const atCloudFolder = inCloudFolder && listing?.path === listing?.cloud_folder;

  return (
    <section aria-labelledby="cloud-h">
      <h1 id="cloud-h" className="page-title">Cloud</h1>
      <p className="muted lead-note">Browse your iCloud Drive. Nothing here is changed or downloaded.</p>
      {pairs.length > 1 && (
        <label className="xp-pair muted">Account
          <select value={pairName} onChange={(e) => { setChosen(e.target.value); setPath(""); setListing(null); }}>
            {pairs.map((p) => <option key={p.name} value={p.name}>{p.name}</option>)}
          </select>
        </label>
      )}
      <div className="xp-bar">
        <nav aria-label="Folder path">
          <ol className="xp-crumbs">
            {crumbs(path).map((c, i, all) => (
              <li key={c.path}>
                {i > 0 && <Icon name="chevron" size={14} />}
                {i === all.length - 1
                  ? <span aria-current="page">{c.label}</span>
                  : <button onClick={() => open(c.path)}>{c.label}</button>}
              </li>
            ))}
          </ol>
        </nav>
        <button onClick={() => load(pairName, path)} disabled={loading || signedOut || !pairName}>
          <Icon name="restore" size={16} /> Refresh
        </button>
      </div>
      {inCloudFolder && (
        <p className="xp-note"><Icon name="cloud" size={16} />
          {atCloudFolder ? "This is the folder CloudFerry syncs with your computer." : "This is inside the folder CloudFerry syncs with your computer."}
        </p>
      )}
      {!pair ? (
        <div className="card"><Empty icon="cloud" title="No iCloud account yet">Set up CloudFerry first, then you can browse your iCloud Drive here.</Empty></div>
      ) : signedOut ? (
        <div className="card"><Empty icon="lock" title="You are signed out of iCloud">Sign in again on the Status tab to browse your iCloud Drive.</Empty></div>
      ) : err ? (
        <Notice tone="bad">{err}</Notice>
      ) : loading || !listing ? (
        <div className="card flush"><Skeleton rows={5} label="Loading the folder" /></div>
      ) : entries.length === 0 ? (
        <div className="card"><Empty icon="folder" title="This folder is empty" /></div>
      ) : (
        <div className="card xp-card">
        <div className="frows-head xp-head" aria-hidden="true"><span>Name</span><span className="xp-h-size">Size</span><span className="xp-h-mod">Modified</span></div>
        <ul className="xp-list" aria-label="Contents of this folder">
          {entries.map((e) => {
            const badge = syncBadge(e.sync);
            const inner = (
              <>
                <span className="xp-icon"><Icon name={e.is_dir ? "folder" : "file"} size={18} /></span>
                <span className="xp-name">
                  {e.is_dir && <span className="sr-only">Open folder </span>}{e.name}
                  {badge && <span className={e.sync === "on" ? "chip ok" : "chip xp-tag"}>{e.sync === "on" && <Icon name="check" size={12} />}{badge}</span>}
                </span>
                <span className="xp-size">{sizeText(e.is_dir, e.size, formatBytes)}</span>
                <span className="xp-mod">{hasTime(e.mod_time) ? relativeTime(e.mod_time, store.now) : ""}</span>
              </>
            );
            return (
              <li key={e.name}>
                {e.is_dir
                  ? <button className="xp-row xp-dir" onClick={() => open(joinPath(path, e.name))}>{inner}</button>
                  : <div className="xp-row">{inner}</div>}
              </li>
            );
          })}
        </ul>
        </div>
      )}
    </section>
  );
}
