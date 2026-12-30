import { useCallback, useEffect, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import { LinkState } from "./FolderRows";
import { useCloud } from "./cloudContext";
import { words } from "./platform";
import type { HomeFolderList, LinkPreview } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

/**
 * Home folders (D-046, FR-39 g/h): folders of the user's home folder (Documents,
 * Pictures, ...) that sync in place with "<cloud folder>/<name>". Switching on
 * shows the first-link preview and asks; switching off only stops syncing.
 */
export default function HomeFolders(props: {
  pair: string; /** The pair's local folder, which is the home folder. */ home?: string; mode: string; busy: boolean; onChanged: () => void; onEnableFolders?: () => void;
  /** A failed call may be a sign-in error: the page reads the pair again. */
  onError: () => unknown;
}) {
  const { name: cloudName } = useCloud();
  const { pair, onError } = props;
  const [list, setList] = useState<HomeFolderList | null>(null);
  const [cloud, setCloud] = useState("Fedora Link");
  const [working, setWorking] = useState("");
  const [msg, setMsg] = useState("");
  const [note, setNote] = useState("");
  const [onFor, setOnFor] = useState<{ name: string; preview: LinkPreview } | null>(null);
  const [offFor, setOffFor] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      setList(await Service.HomeFolders(pair));
    } catch (e) {
      setMsg(errText(e));
      onError();
    }
  }, [pair, props.mode, onError]);

  useEffect(() => {
    load();
    Service.GetConfig().then((c) => {
      const r = c.pairs?.find((p) => p.name === pair)?.remote ?? "";
      const name = r.slice(r.indexOf(":") + 1);
      if (r && name) setCloud(name);
    }, () => {});
  }, [load, pair]);

  // A first link runs in the daemon: read its state again every 2 s until it ends.
  const active = (list?.folders ?? []).some((f) => f.state === "queued" || f.state === "linking");
  useEffect(() => {
    if (!active) return;
    const t = setInterval(load, 2000);
    return () => clearInterval(t);
  }, [active, load]);

  const cancel = (name: string) =>
    run(`Stopping ${name}…`, async () => {
      await Service.HomeFolderCancel(pair, name);
      setNote(`Stopped setting up ${name}. Nothing was deleted; switching it on again continues safely.`);
    });

  const run = async (what: string, f: () => Promise<void>) => {
    setWorking(what);
    setMsg("");
    try {
      await f();
    } catch (e) {
      setMsg(errText(e));
      await onError();
    } finally {
      setWorking("");
    }
    await load();
    props.onChanged();
  };

  const preview = (name: string) =>
    run(`Syncing first, then checking ${name}. This can take a while…`, async () => {
      setNote("");
      setOnFor({ name, preview: await Service.HomeFolderPreview(pair, name) });
    });

  const apply = () =>
    run(`Starting ${onFor!.name}…`, async () => {
      const name = onFor!.name;
      await Service.HomeFolderApply(pair, name, onFor!.preview.token);
      setOnFor(null);
      setNote(`Setting up ${name} in the background (first sync). You can close this window; it keeps going.`);
    });

  const off = () =>
    run(`Switching ${offFor} off…`, async () => {
      const name = offFor!;
      await Service.HomeFolderOff(pair, name);
      setOffFor(null);
      setNote(`${name} is off. It stays on this computer and in ${cloudName}; it just stops syncing.`);
    });

  const disabled = props.busy || !!working;
  const folders = list?.folders ?? [];

  return (
    <div className="home-folders">
      <h3>Home folders</h3>
      <p className="muted">
        Sync folders from your home folder, such as Documents or Pictures, with a folder of the same name in "{cloud}".
        They stay where they are on this computer. Folders not switched on never leave this computer.
      </p>
      {msg && <p className="error" role="alert">{msg}</p>}
      {note && <p className="ok" role="status">{note}</p>}
      {working && <p className="working"><span className="spinner" aria-hidden="true" /> {working}</p>}
      {props.onEnableFolders && (
        <div className="buttons">
          <button disabled={disabled} onClick={props.onEnableFolders}>Choose folders…</button>
        </div>
      )}
      {list && folders.length === 0 && <p className="muted">There are no folders in your home folder to sync.</p>}
      <ul className="folder-list">
        {folders.map((f) => (
          <li key={f.name} className={`folder ${f.state}`}>
            <label>
              <input type="checkbox" disabled={disabled || f.state === "queued" || f.state === "linking" || (f.state === "off" && !!f.reason)} checked={f.state === "on"}
                onChange={() => { setNote(""); setMsg(""); if (f.state === "on") setOffFor(f.name); else preview(f.name); }} />
              {" "}<strong>{f.name}</strong>
            </label>
            <span className="muted"> {words().homePath(props.home, f.name)} ↔ {cloud}/{f.name}</span>
            {f.reason && <div className="muted">{f.reason}</div>}
            {(f.state === "off" || f.state === "on") && f.note && <div className="note">{f.note}</div>}
            {(f.state === "queued" || f.state === "linking") && (
              <div className="frow-link">
                <LinkState state={f.state} progress={f.progress} label={f.name} />
                <button disabled={!!working} onClick={() => cancel(f.name)}>Cancel</button>
              </div>
            )}

            {onFor?.name === f.name && (
              <div className="confirm" role="alertdialog">
                <p>Switching <strong>{f.name}</strong> on would:</p>
                {onFor.preview.upload_count + onFor.preview.download_count + (onFor.preview.replaced_count ?? 0) + onFor.preview.rename_count === 0
                  ? <p className="muted">Change nothing: both sides are already the same ({onFor.preview.identical} identical files).</p>
                  : (
                    <ul>
                      <li><strong>{onFor.preview.upload_count}</strong> files to upload</li>
                      <li><strong>{onFor.preview.download_count}</strong> files to download</li>
                      {(onFor.preview.replaced_count ?? 0) > 0 && <li><strong>{onFor.preview.replaced_count}</strong> files that differ: the newer version wins, the older goes to the trash</li>}
                      <li><strong>{onFor.preview.rename_count}</strong> files that differ and will be kept as both versions</li>
                    </ul>
                  )}
                <p className="muted">Nothing is deleted. The folder stays in your home folder.</p>
                <div className="buttons">
                  <button disabled={disabled} onClick={apply}>Switch on</button>
                  <button disabled={disabled} onClick={() => setOnFor(null)}>Cancel</button>
                </div>
              </div>
            )}

            {offFor === f.name && (
              <div className="confirm" role="alertdialog">
                <p>Switch <strong>{f.name}</strong> off? It stays on this computer and in {cloudName}; it just stops syncing.</p>
                <div className="buttons">
                  <button disabled={disabled} onClick={off}>Switch off</button>
                  <button disabled={disabled} onClick={() => setOffFor(null)}>Cancel</button>
                </div>
              </div>
            )}
          </li>
        ))}
      </ul>
    </div>
  );
}
