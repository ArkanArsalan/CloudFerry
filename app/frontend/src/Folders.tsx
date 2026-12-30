import { useCallback, useEffect, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import HomeFolders from "./HomeFolders";
import { useCloud } from "./cloudContext";
import { signInState } from "./cloud";
import { SignInPrompt } from "./SignIn";
import type { Store } from "./store";
import type { Pair } from "./api";
import type { FolderInfo, FolderList, LinkPreview } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

const WHERE: Record<string, string> = {
  local: "this computer only", cloud: "{cloud} only", both: "this computer and {cloud}", none: "not found now",
};
const STATE: Record<string, string> = { on: "On", off: "Off", new: "New", missing: "Missing" };

/** "30d" -> "30 days"; "forever" -> never emptied. */
function retentionText(r: string): string {
  if (!r || r === "forever") return "it is never emptied automatically";
  const m = /^(\d+)d$/.exec(r);
  return `it is emptied after ${m ? `${m[1]} day${m[1] === "1" ? "" : "s"}` : r}`;
}

function Names(props: { title: string; names: string[] | null | undefined; count: number }) {
  const { title, names, count } = props;
  if (count === 0) return null;
  const shown = (names ?? []).slice(0, 5);
  return (
    <li>
      <strong>{count}</strong> {title}
      {shown.length > 0 && <span className="muted">: {shown.join(", ")}{count > shown.length ? ", …" : ""}</span>}
    </li>
  );
}

/**
 * Folder toggles of one pair (FR-39, D-040). Whole mode offers "Choose
 * folders…"; folder mode shows one row per top-level folder with a switch.
 * Every change is confirmed first, and nothing is switched on by itself.
 */
export default function Folders(props: { pair: string; info?: Pair; store: Store; onClose: () => void }) {
  const { name: cloud } = useCloud();
  const { pair, info } = props;
  const { refresh, openSignIn } = props.store;
  const [signedIn, setSignedIn] = useState(0); // remounts the home folders after a sign-in
  const [list, setList] = useState<FolderList | null>(null);
  const [retention, setRetention] = useState("");
  const [busy, setBusy] = useState("");   // what is running, "" when idle
  const [msg, setMsg] = useState("");     // refusal or error text, shown as is
  const [note, setNote] = useState("");   // result of the last operation
  const [choosing, setChoosing] = useState<Record<string, boolean> | null>(null); // whole mode: folder -> on
  const [confirmEnable, setConfirmEnable] = useState(false);
  const [onFor, setOnFor] = useState<{ name: string; preview: LinkPreview } | null>(null);
  const [offFor, setOffFor] = useState<string | null>(null);
  const [removeLocal, setRemoveLocal] = useState(false);
  const [confirmDisable, setConfirmDisable] = useState(false);

  const load = useCallback(async () => {
    try {
      setList(await Service.Folders(pair));
    } catch (e) {
      setMsg(errText(e));
      refresh(); // a sign-in error flags the pair: offer to sign in
    }
  }, [pair, refresh]);

  useEffect(() => {
    load();
    Service.GetConfig().then((c) => setRetention(c.pairs?.find((p) => p.name === pair)?.trash_retention ?? ""), () => {});
  }, [load, pair]);

  const run = async (what: string, f: () => Promise<void>) => {
    setBusy(what);
    setMsg("");
    try {
      await f();
    } catch (e) {
      setMsg(errText(e));
      await refresh();
    } finally {
      setBusy("");
    }
    await load();
  };

  const startChoosing = () =>
    run("Reading the folders…", async () => {
      const l = await Service.Folders(pair);
      setChoosing(Object.fromEntries((l.folders ?? []).map((f) => [f.name, true])));
    });

  const enable = () =>
    run("Checking that both sides are identical, then setting up the folders. This can take a while…", async () => {
      const off = Object.entries(choosing ?? {}).filter(([, on]) => !on).map(([n]) => n);
      const r = await Service.FoldersEnable(pair, off);
      setConfirmEnable(false);
      setChoosing(null);
      setNote(`Folder choice is on: ${(r.linked ?? []).length} folder${(r.linked ?? []).length === 1 ? "" : "s"} sync, ${(r.off ?? []).length} left off.`);
    });

  const preview = (name: string) =>
    run(`Syncing first, then checking ${name}. This can take a while…`, async () => {
      setNote("");
      setOnFor({ name, preview: await Service.FolderPreview(pair, name) });
    });

  const apply = () =>
    run(`Switching ${onFor!.name} on. This can take a while…`, async () => {
      const name = onFor!.name;
      await Service.FolderApply(pair, name, onFor!.preview.token);
      setOnFor(null);
      setNote(`${name} is on now.`);
    });

  const off = () =>
    run(`Switching ${offFor} off…`, async () => {
      const name = offFor!;
      const r = await Service.FolderOff(pair, name, removeLocal);
      setOffFor(null);
      setRemoveLocal(false);
      const parts = [`${name} is off. Nothing was deleted in ${cloud}.`];
      parts.push(r.removed_local ? "The copy on this computer was moved to CloudFerry's trash." : "The files on this computer were kept.");
      if (r.unblocked) parts.push("The folder is unblocked and syncs normally again.");
      if (r.warning) parts.push(r.warning);
      setNote(parts.join(" "));
    });

  const disable = () =>
    run("Syncing, then comparing both sides. This can take a while…", async () => {
      const r = await Service.FoldersDisable(pair, offNames);
      setConfirmDisable(false);
      setNote(`Everything syncs again.${(r.included ?? []).length ? ` ${(r.included ?? []).join(", ")} ${(r.included ?? []).length === 1 ? "is" : "are"} now part of the sync.` : ""}`);
    });

  const toggle = (f: FolderInfo) => {
    setNote("");
    setMsg("");
    if (f.state === "on" || f.state === "missing") { setOffFor(f.name); setRemoveLocal(false); }
    else preview(f.name);
  };

  // Folders that are not synced now (off or new): they join the whole sync, so they are named to the daemon.
  const offNames = (list?.folders ?? []).filter((f) => (f.state === "off" || f.state === "new") && f.where !== "none").map((f) => f.name);

  const header = (
    <div className="title">
      <h2>Folders of {pair}</h2>
      <button disabled={!!busy} onClick={props.onClose}>Back</button>
    </div>
  );

  const reload = () => { setMsg(""); load(); setSignedIn((n) => n + 1); };
  const signIn = info && signInState(info) && <SignInPrompt pair={info} onSignIn={() => openSignIn(pair, { after: reload })} />;

  if (!list) return <section className="card">{header}{msg ? <p className="error" role="alert">{msg}</p> : <p className="muted">Loading…</p>}{signIn}</section>;

  return (
    <section className="card folders" aria-busy={!!busy}>
      {header}
      {msg && <p className="error" role="alert">{msg}</p>}
      {signIn}
      {note && <p className="ok" role="status">{note}</p>}
      {busy && <p className="working"><span className="spinner" aria-hidden="true" /> {busy}</p>}

      {list.mode !== "units" && !choosing && (
        <>
          <p className="muted">
            This folder syncs everything in it, both ways. You can choose which top-level folders to sync instead.
          </p>
          <div className="buttons">
            <button disabled={!!busy} onClick={startChoosing}>Choose folders…</button>
          </div>
        </>
      )}

      {list.mode !== "units" && choosing && (
        <>
          <p>Which folders should sync? Folders you leave off stay where they are and are no longer synced.</p>
          {Object.keys(choosing).length === 0 && <p className="muted">There are no folders inside this one.</p>}
          <ul className="folder-list">
            {Object.keys(choosing).map((n) => (
              <li key={n}>
                <label><input type="checkbox" disabled={!!busy || confirmEnable} checked={choosing[n]}
                  onChange={(e) => setChoosing({ ...choosing, [n]: e.target.checked })} /> {n}</label>
              </li>
            ))}
          </ul>
          <p className="muted">Files directly in the folder (not inside a subfolder) always sync.</p>
          {!confirmEnable ? (
            <div className="buttons">
              <button disabled={!!busy} onClick={() => setConfirmEnable(true)}>Continue…</button>
              <button disabled={!!busy} onClick={() => setChoosing(null)}>Cancel</button>
            </div>
          ) : (
            <div className="confirm" role="alertdialog">
              <p>
                CloudFerry first checks that both sides are identical, and refuses if anything differs. You can go
                back to "sync everything" later. Folders left off stay where they are and are no longer synced. Continue?
              </p>
              <div className="buttons">
                <button disabled={!!busy} onClick={enable}>Yes, choose folders</button>
                <button disabled={!!busy} onClick={() => setConfirmEnable(false)}>Cancel</button>
              </div>
            </div>
          )}
        </>
      )}

      {list.mode === "units" && (
        <>
          <p className="muted">
            Only the folders switched on are synced. Files directly in the pair folder always sync; they cannot be switched off.
            Switching a folder off never deletes anything in {cloud}.
          </p>
          {(list.folders ?? []).filter((f) => !f.home).length === 0 && <p className="muted">There are no folders here.</p>}
          <ul className="folder-list">
            {(list.folders ?? []).filter((f) => !f.home).map((f) => (
              <li key={f.id || f.name} className={`folder ${f.state}`}>
                <label>
                  <input type="checkbox" disabled={!!busy} checked={f.state === "on" || f.state === "missing"} onChange={() => toggle(f)} />
                  {" "}<strong>{f.name}</strong>
                </label>
                <span className="muted"> {(WHERE[f.where] ?? f.where).replace("{cloud}", cloud)}</span>
                <span className={`pill folder-${f.state}`}>{STATE[f.state] ?? f.state}</span>
                {f.reason && <div className="muted">{f.reason}</div>}
                {f.state === "new" && !busy && onFor?.name !== f.name && (
                  <div className="muted">New: switch on? <button className="link" onClick={() => toggle(f)}>Switch on…</button></div>
                )}

                {onFor?.name === f.name && (
                  <div className="confirm" role="alertdialog">
                    <p>Switching <strong>{f.name}</strong> on would:</p>
                    {onFor.preview.upload_count + onFor.preview.download_count + (onFor.preview.replaced_count ?? 0) + onFor.preview.rename_count === 0
                      ? <p className="muted">Change nothing: both sides are already the same ({onFor.preview.identical} identical files).</p>
                      : (
                        <ul>
                          <Names title="files to upload" names={onFor.preview.uploads} count={onFor.preview.upload_count} />
                          <Names title="files to download" names={onFor.preview.downloads} count={onFor.preview.download_count} />
                          <Names title="files that differ: the newer version wins, the older goes to the trash"
                            names={(onFor.preview.replaced ?? []).map((r) => `${r.path} (newer: ${r.newer === "local" ? "this computer" : "cloud"})`)} count={onFor.preview.replaced_count ?? 0} />
                          <Names title="files that differ and will be kept as both versions"
                            names={(onFor.preview.renames ?? []).map((r) => r.path)} count={onFor.preview.rename_count} />
                        </ul>
                      )}
                    <p className="muted">Nothing is deleted. Files deleted on one side while the folder was off come back from the other.</p>
                    <div className="buttons">
                      <button disabled={!!busy} onClick={apply}>Switch on</button>
                      <button disabled={!!busy} onClick={() => setOnFor(null)}>Cancel</button>
                    </div>
                  </div>
                )}

                {offFor === f.name && (
                  <div className="confirm" role="alertdialog">
                    <p>Switch <strong>{f.name}</strong> off? It stops syncing. Nothing is ever deleted in {cloud}.</p>
                    <label><input type="radio" name="off" disabled={!!busy} checked={!removeLocal} onChange={() => setRemoveLocal(false)} />
                      {" "}Keep the files on this computer</label><br />
                    <label><input type="radio" name="off" disabled={!!busy} checked={removeLocal} onChange={() => setRemoveLocal(true)} />
                      {" "}Remove from this computer (moved to CloudFerry's trash; {retentionText(retention)})</label>
                    {removeLocal && <p className="warn">Changes on this computer that have not synced yet are moved to the trash too, not to {cloud}.</p>}
                    <div className="buttons">
                      <button disabled={!!busy} onClick={off}>Switch off</button>
                      <button disabled={!!busy} onClick={() => setOffFor(null)}>Cancel</button>
                    </div>
                  </div>
                )}
              </li>
            ))}
          </ul>
          {!confirmDisable ? (
            <div className="buttons">
              <button disabled={!!busy} onClick={() => { setNote(""); setMsg(""); setConfirmDisable(true); }}>Sync everything again…</button>
            </div>
          ) : (
            <div className="confirm" role="alertdialog">
              <p>Sync everything in this folder again? CloudFerry syncs once first, then compares both sides.</p>
              {offNames.length > 0 && (
                <p>
                  These folders are off or new now: <strong>{offNames.join(", ")}</strong>. They will be synced too. First they are
                  compared with {cloud}; a file that exists on both sides with different content keeps both versions (your copy is
                  renamed), and a file on only one side is copied to the other. Nothing is deleted.
                </p>
              )}
              <div className="buttons">
                <button disabled={!!busy} onClick={disable}>Yes, sync everything</button>
                <button disabled={!!busy} onClick={() => setConfirmDisable(false)}>Cancel</button>
              </div>
            </div>
          )}
        </>
      )}
      <HomeFolders key={signedIn} pair={pair} home={props.info?.local} onError={refresh} mode={list.mode} busy={!!busy} onChanged={load}
        onEnableFolders={list.mode !== "units" && !choosing ? startChoosing : undefined} />
    </section>
  );
}
