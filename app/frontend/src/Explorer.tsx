import { DragEvent, KeyboardEvent, MouseEvent, ReactNode, useCallback, useEffect, useRef, useState } from "react";
import "./explorer.css";
import { api, CloudEntry, CloudJob, CloudListing, Conflicting, FilesDropped, JobKind } from "./api";
import { Empty, Notice, Skeleton, errText } from "./ui";
import { Icon } from "./icons";
import { formatBytes, relativeTime } from "./model";
import {
  ActionId, actionsFor, baseName, BIG_FILE, canDropInto, clashes, Clipboard, crumbs, hasTime, isExistsError, isGoogleDoc, joinPath, leavesComputer,
  lockReason, nameError, NO_SELECTION, parentPath, pasteBlocker, plural, select, Selection, sizeText, syncBadge, takeBlocker,
} from "./explorerModel";
import { words } from "./platform";
import { watchJob } from "./cloudJobs";
import ExplorerMenu, { MenuItem } from "./ExplorerMenu";
import { ClashDialog, Confirm, DeleteDialog, FolderPicker, NewFolderDialog, PropertiesDialog } from "./ExplorerDialogs";
import Transfers from "./Transfers";
import CloudEdits from "./CloudEdits";
import { Store } from "./store";
import { SignInPrompt } from "./SignIn";
import { cloudLabel, shortCloud, signInState } from "./cloud";

const DRAG = "application/x-cloudferry-items";

// Outlives the tab: cutting, visiting another tab and pasting works.
let clipboard: Clipboard<CloudEntry> | null = null;

/** The whole cloud drive of a pair as a file manager, one folder at a time (FR-45, D-070). */
export default function Explorer(props: { store: Store }) {
  const { store } = props;
  const pairs = store.pairs;
  const [chosen, setChosen] = useState("");
  const pair = pairs.find((p) => p.name === chosen) ?? pairs[0];
  const pairName = pair?.name ?? "";
  const needsSignIn = !!pair && signInState(pair) !== null;
  const label = cloudLabel(pair);
  const cloud = shortCloud(label);

  const [path, setPath] = useState("");
  const [listing, setListing] = useState<CloudListing | null>(null);
  const [err, setErr] = useState("");
  const [actionErr, setActionErr] = useState("");
  const [loading, setLoading] = useState(false);
  const [working, setWorking] = useState("");
  const [sel, setSel] = useState<Selection>(NO_SELECTION);
  const [cursor, setCursor] = useState("");
  const [renaming, setRenaming] = useState("");
  const [menu, setMenu] = useState<{ x: number; y: number; names: string[] } | null>(null);
  const [dialog, setDialog] = useState<ReactNode>(null);
  const [over, setOver] = useState<string | null>(null); // folder under a drag
  const [bump, setBump] = useState(0); // a transfer started or ended
  const [clip, setClipState] = useState(clipboard);
  const setClip = (c: Clipboard<CloudEntry> | null) => { clipboard = c; setClipState(c); };
  const seq = useRef(0); // answers of older requests are ignored
  const list = useRef<HTMLUListElement>(null);
  const here = useRef(""); // "pair path" on screen, for transfers that end later
  here.current = `${pairName}\n${path}`;

  const { refresh, toast } = store; // a failed call may have flagged the pair: show "Sign in again"
  const fail = useCallback((e: unknown) => { setActionErr(errText(e)); refresh(); }, [refresh]);

  const load = useCallback((name: string, p: string) => {
    const mine = ++seq.current;
    if (!name) { setLoading(false); return; }
    setLoading(true);
    setErr("");
    api.listCloud(name, p).then(
      (l) => { if (mine === seq.current) { setListing(l); setLoading(false); } },
      // A failed listing keeps what is on screen: a folder never looks empty because of an error.
      (e) => { if (mine === seq.current) { setErr(errText(e)); setLoading(false); refresh(); } },
    );
  }, [refresh]);

  useEffect(() => {
    if (needsSignIn) { seq.current++; setLoading(false); setListing(null); setErr(""); setDialog(null); setMenu(null); return; }
    load(pairName, path);
  }, [load, pairName, path, needsSignIn, label]);

  const go = (p: string) => {
    if (p === path) return;
    setListing(null); setSel(NO_SELECTION); setCursor(""); setRenaming(""); setMenu(null); setActionErr(""); setPath(p);
  };
  const reload = () => load(pairName, path);

  const entries = listing?.entries ?? [];
  const order = entries.map((e) => e.name);
  const selected = entries.filter((e) => sel.names.includes(e.name));
  const doc = selected.find(isGoogleDoc);
  const docWhy = doc ? lockReason(doc) : "";
  const pathOf = (e: CloudEntry) => joinPath(path, e.name);
  const localDir = listing?.local_dir ?? "";
  const bin = listing?.bin ?? "";
  const cursorName = order.includes(cursor) ? cursor : order[0] ?? "";
  const canWrite = !!listing && !working && !needsSignIn;

  /** Shows one dialog and waits for its answer. */
  const ask = <T,>(render: (done: (v: T) => void) => ReactNode) =>
    new Promise<T>((resolve) => setDialog(render((v) => { setDialog(null); resolve(v); })));

  /** A write the daemon does at once; the folder is read from the cloud again afterwards. */
  const write = async (what: string, f: () => Promise<unknown>) => {
    setWorking(what);
    setActionErr("");
    const at = here.current;
    let ok = true;
    try { await f(); } catch (e) { ok = false; fail(e); }
    setWorking("");
    if (at === here.current) reload();
    return ok;
  };

  const startJob = async (kind: JobKind, paths: string[], dest: string, conflict: Conflicting = "", synced = false) => {
    setActionErr("");
    const name = pairName;
    const at = here.current;
    let job: CloudJob;
    try {
      job = await api.cloudStartJob(name, { kind, paths, dest, conflict });
    } catch (e) {
      if (!conflict && isExistsError(errText(e))) {
        const c = await ask<Conflicting | null>((done) => <ClashDialog names={[]} onDone={done} />);
        if (c) await startJob(kind, paths, dest, c);
        return;
      }
      fail(e);
      return;
    }
    follow(job, name, at, synced);
  };

  /** Follows a transfer to its end: opens the file, or lists the folder again. */
  const follow = (job: CloudJob, name = pairName, at = here.current, synced = false) => {
    setBump((n) => n + 1);
    return new Promise<CloudJob | null>((resolve) => watchJob(name, job.id, (j) => {
      setBump((n) => n + 1);
      if (j.state === "failed") refresh();
      if (j.kind === "open") {
        const path = j.results?.[0];
        if (j.state === "done" && path) {
          api.cloudOpen(name, path).then(() => { if (!synced) toast("Opened a copy. If you change and save it, upload it from Edited files."); }, (e) => toast(errText(e), "bad"));
        }
        else if (j.state === "failed") toast(j.error || "Could not open the file.", "bad");
      } else if (j.kind !== "download" && at === here.current) load(name, at.split("\n")[1]);
      resolve(j);
    }, (m) => { toast(m, "bad"); resolve(null); }));
  };

  /** There is no link per file: the web page of the cloud opens, and the user finds the document there. */
  const openWeb = (e: CloudEntry) => api.openInCloud(pairName).then(() => toast(`Opened ${cloud} in your browser. Look for "${e.name}" there.`, "info"), fail);

  const openItem = async (e: CloudEntry) => {
    if (isGoogleDoc(e)) { openWeb(e); return; }
    if (e.is_dir) { go(pathOf(e)); return; }
    if (e.size > BIG_FILE) {
      const yes = await ask<boolean>((done) => (
        <Confirm title={`Open "${e.name}"?`} ok="Download and open" onDone={done}>
          <p>This file is {formatBytes(e.size)}. {localDir && e.sync !== "off"
            ? "Opening it downloads all of it first, unless a synced copy is already on your computer."
            : "Opening it downloads a copy of all of it first. If you change that copy, you can upload it from Edited files."}</p>
        </Confirm>
      ));
      if (!yes) return;
    }
    startJob("open", [pathOf(e)], "", "", !!localDir && e.sync !== "off");
  };

  const download = async (items: CloudEntry[]) => {
    const paths = items.map(pathOf);
    try {
      const dest = await api.pickFolder("Save to this computer");
      if (dest) startJob("download", paths, dest);
    } catch (e) { fail(e); }
  };

  /** Asks about names that are taken in `dest`; null = the user cancelled or the folder cannot be read. */
  const settle = async (names: string[], dest: string): Promise<{ conflict: Conflicting; target: CloudListing } | null> => {
    let target: CloudListing;
    try { target = await api.listCloud(pairName, dest); } catch (e) { fail(e); return null; }
    const taken = clashes(names, target.entries);
    if (!taken.length) return { conflict: "", target };
    const conflict = await ask<Conflicting | null>((done) => <ClashDialog names={taken} onDone={done} />);
    return conflict ? { conflict, target } : null;
  };

  const upload = async (files: string[], dest: string) => {
    if (!files.length) return;
    const ok = await settle(files.map(baseName), dest);
    if (ok) startJob("upload", files, dest, ok.conflict);
  };
  const pickUpload = async (folder: boolean) => {
    const dest = path;
    try {
      const files = folder ? [await api.pickFolder("Upload a folder")].filter(Boolean) : await api.pickFiles("Upload files");
      await upload(files, dest);
    } catch (e) { fail(e); }
  };

  /** Moves or copies `items` of the folder `from` into `dest`; false = nothing was moved. */
  const transfer = async (move: boolean, items: CloudEntry[], dest: string, from = { dir: path, localDir }) => {
    const paths = items.map((e) => joinPath(from.dir, e.name));
    if (!canDropInto(dest, paths, move)) return false;
    const ok = await settle(items.map((e) => e.name), dest);
    if (!ok) return false;
    if (!move) { await startJob("copy", paths, dest, ok.conflict); return true; }
    if (leavesComputer(items, from.localDir, ok.target.local_dir ?? "")) {
      const yes = await ask<boolean>((done) => (
        <Confirm title="Move out of the synced folder?" ok="Move" onDone={done}>
          <p>{items.length === 1 ? `"${items[0].name}"` : plural(items.length, "item")} will leave your computer. It stays in your {label}, and the copy
            from this computer is kept in CloudFerry's trash.</p>
        </Confirm>
      ));
      if (!yes) return false;
    }
    return write("Moving…", () => api.cloudMove(pairName, paths, dest, ok.conflict));
  };

  const take = (cut: boolean, items: CloudEntry[]) => {
    const why = takeBlocker(cut, items);
    if (why) { setActionErr(why); return; }
    setActionErr("");
    setClip({ pair: pairName, cut, dir: path, localDir, items });
  };
  const paste = async (dest: string) => {
    if (!clip || !canWrite) return;
    const why = pasteBlocker(clip, pairName, dest);
    if (why) { setActionErr(why); return; }
    setActionErr("");
    const moved = await transfer(clip.cut, clip.items, dest, clip);
    // A cut is used up once it is moved; a copy can be pasted again.
    if (moved && clip.cut && clipboard === clip) setClip(null);
  };

  const pickDest = async (move: boolean, items: CloudEntry[]) => {
    const sources = items.map(pathOf);
    const dest = await ask<string | null>((done) => (
      <FolderPicker pair={pairName} label={label} start={path} sources={sources} move={move} onDone={done} />
    ));
    if (dest !== null) transfer(move, items, dest);
  };

  const newFolder = async () => {
    const name = await ask<string | null>((done) => <NewFolderDialog entries={entries} onDone={done} />);
    if (name) write("Creating the folder…", () => api.cloudMkdir(pairName, joinPath(path, name)));
  };

  const rename = (e: CloudEntry, name: string) => {
    setRenaming("");
    requestAnimationFrame(() => focusRow(e.name));
    if (name === e.name) return;
    const bad = nameError(name, entries, e.name);
    if (bad) { setActionErr(bad); return; }
    write("Renaming…", async () => { await api.cloudRename(pairName, pathOf(e), name); setSel({ names: [name], anchor: name }); setCursor(name); });
  };

  const remove = (items: CloudEntry[]) => {
    const close = () => setDialog(null);
    setDialog(<DeleteDialog pair={pairName} paths={items.map(pathOf)} onClose={close} onFailed={refresh}
      onDeleted={() => { close(); setSel(NO_SELECTION); reload(); }} />);
  };

  const properties = (items: CloudEntry[]) =>
    setDialog(<PropertiesDialog items={items} path={path} label={label} localDir={localDir} onClose={() => setDialog(null)} />);

  const run = (id: ActionId, items: CloudEntry[]) => {
    switch (id) {
      case "web": openWeb(items.find(isGoogleDoc) ?? items[0]); break;
      case "open": openItem(items[0]); break;
      case "show": api.showLocal(pairName, joinPath(localDir, items[0].name)).catch(fail); break;
      case "download": download(items); break;
      case "cut": take(true, items); break;
      case "clip": take(false, items); break;
      case "paste": paste(pathOf(items[0])); break;
      case "copy": pickDest(false, items); break;
      case "move": pickDest(true, items); break;
      case "rename": setRenaming(items[0].name); break;
      case "delete": remove(items); break;
      case "properties": properties(items); break;
    }
  };

  const menuEntry: Record<ActionId, Omit<MenuItem, "run">> = {
    web: { label: `Open in ${cloud}`, icon: "external" },
    open: { label: "Open", icon: "external", keys: "Enter" },
    show: { label: words().showInFiles, icon: "folder" },
    download: { label: "Save to computer…", icon: "download" },
    cut: { label: "Cut", icon: "scissors", keys: "Ctrl+X", sep: true },
    clip: { label: "Copy", icon: "conflict", keys: "Ctrl+C" },
    paste: { label: "Paste into folder", icon: "clipboard" },
    copy: { label: "Copy to…", icon: "conflict", sep: true },
    move: { label: "Move to…", icon: "move" },
    rename: { label: "Rename", icon: "pencil", keys: "F2" },
    delete: { label: "Delete…", icon: "trash", keys: "Del", danger: true },
    properties: { label: "Properties", icon: "info", sep: true },
  };
  const writes: ActionId[] = ["paste", "copy", "move", "rename", "delete"];

  const menuContent = (names: string[]) => {
    const items = entries.filter((e) => names.includes(e.name));
    if (!items.length) {
      return {
        note: "",
        items: [
          { label: "New folder…", icon: "folder-plus", run: newFolder, disabled: !canWrite },
          { label: "Upload files…", icon: "upload", run: () => pickUpload(false), disabled: !canWrite },
          { label: "Upload a folder…", icon: "folder", run: () => pickUpload(true), disabled: !canWrite },
          { label: "Paste", icon: "clipboard", keys: "Ctrl+V", sep: true, run: () => paste(path), disabled: !canWrite || !clip },
          { label: "Select all", icon: "check", keys: "Ctrl+A", sep: true, run: () => setSel({ names: order, anchor: order[0] ?? "" }), disabled: !order.length },
          { label: "Refresh", icon: "restore", keys: "F5", run: reload },
        ] as MenuItem[],
      };
    }
    const { actions, note } = actionsFor(items, { bin, localDir, canPaste: !!clip });
    return { note, items: actions.map((id): MenuItem => ({ ...menuEntry[id], run: () => run(id, items), disabled: !!working && writes.includes(id) })) };
  };

  const focusRow = (name: string) =>
    [...(list.current?.querySelectorAll<HTMLElement>("[data-name]") ?? [])].find((el) => el.dataset.name === name)?.focus();

  const openMenu = (names: string[], x: number, y: number) => setMenu({ x, y, names });

  const contextMenu = (ev: MouseEvent, e?: CloudEntry) => {
    ev.preventDefault();
    ev.stopPropagation();
    if (!listing) return;
    let names: string[] = [];
    if (e) {
      names = sel.names.includes(e.name) ? sel.names : [e.name];
      if (!sel.names.includes(e.name)) setSel({ names, anchor: e.name });
      setCursor(e.name);
    } else setSel(NO_SELECTION);
    openMenu(names, ev.clientX, ev.clientY);
  };

  // Keys of a file manager. Typing, dialogs and the menu keep theirs.
  const keys = useRef<(e: globalThis.KeyboardEvent) => void>(() => {});
  keys.current = (e) => {
    const t = e.target as HTMLElement;
    if (!pair || needsSignIn || dialog || menu || t.closest?.("input, select, textarea, dialog, .appbar")) return;
    const inList = !!list.current?.contains(t);
    const free = inList || t === document.body;
    if (e.key === "F5") { e.preventDefault(); reload(); }
    else if ((e.altKey && e.key === "ArrowUp") || (e.key === "Backspace" && !e.ctrlKey)) { e.preventDefault(); if (path) go(parentPath(path)); }
    else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "a") { e.preventDefault(); setSel({ names: order, anchor: order[0] ?? "" }); }
    else if (!free) return;
    else if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && ["x", "c", "v"].includes(e.key.toLowerCase())) {
      const k = e.key.toLowerCase();
      if (window.getSelection()?.toString()) return; // copying text of the page stays the browser's
      e.preventDefault();
      if (k === "v") paste(path);
      else if (selected.length) take(k === "x", selected);
    }
    else if (e.key === "Escape") { setSel(NO_SELECTION); if (clip?.cut) setClip(null); }
    else if (e.key === "F2" && docWhy) { e.preventDefault(); setActionErr(docWhy); }
    else if (e.key === "F2" && selected.length === 1 && canWrite && !selected[0].locked) { e.preventDefault(); setRenaming(selected[0].name); }
    else if (e.key === "Delete" && selected.length && canWrite && actionsFor(selected, { bin, localDir }).actions.includes("delete")) { e.preventDefault(); remove(selected); }
    else if (e.key === "Delete" && selected.length) { setActionErr(actionsFor(selected, { bin, localDir }).note); }
    else if (e.key === "Enter" && selected.length) {
      e.preventDefault();
      if (e.altKey) properties(selected); else if (selected.length === 1) openItem(selected[0]);
    } else if (e.key === "ContextMenu" || (e.shiftKey && e.key === "F10")) {
      e.preventDefault();
      const r = (inList ? t : list.current)?.getBoundingClientRect();
      if (r) openMenu(selected.map((x) => x.name), r.left + 48, r.top + Math.min(r.height, 40));
    }
  };
  useEffect(() => {
    const h = (e: globalThis.KeyboardEvent) => keys.current(e);
    window.addEventListener("keydown", h);
    return () => window.removeEventListener("keydown", h);
  }, []);

  const rowKey = (ev: KeyboardEvent, e: CloudEntry) => {
    const i = order.indexOf(e.name);
    const to = ev.key === "ArrowDown" ? i + 1 : ev.key === "ArrowUp" && !ev.altKey ? i - 1 : ev.key === "Home" ? 0 : ev.key === "End" ? order.length - 1 : null;
    if (to !== null) {
      ev.preventDefault();
      const name = order[Math.max(0, Math.min(order.length - 1, to))];
      setCursor(name);
      if (!ev.ctrlKey) setSel(select(sel, order, name, { shift: ev.shiftKey }));
      focusRow(name);
    } else if (ev.key === " ") {
      ev.preventDefault();
      setSel(select(sel, order, e.name, { ctrl: true }));
    }
  };

  // Files from the computer (drag and drop through the window).
  const dropped = useRef<(d: FilesDropped) => void>(() => {});
  dropped.current = (d) => {
    setOver(null);
    if (canWrite && !dialog) upload(d.paths ?? [], d.target || path);
  };
  useEffect(() => api.onFilesDropped((d) => dropped.current(d)), []);

  // Dragging entries onto a folder of this list or of the path moves them (Ctrl copies).
  const dragged = useRef<CloudEntry[]>([]);
  const dragStart = (ev: DragEvent, e: CloudEntry) => {
    const items = sel.names.includes(e.name) ? selected : [e];
    if (!canWrite || items.some((x) => x.locked)) {
      ev.preventDefault();
      if (items.some(isGoogleDoc)) setActionErr(takeBlocker(true, items));
      return;
    }
    if (!sel.names.includes(e.name)) setSel({ names: [e.name], anchor: e.name });
    dragged.current = items;
    ev.dataTransfer.setData(DRAG, String(items.length));
    ev.dataTransfer.effectAllowed = "copyMove";
  };
  const dropProps = (dest: string) => ({
    onDragOver: (ev: DragEvent) => {
      if (!ev.dataTransfer.types.includes(DRAG) || !canDropInto(dest, dragged.current.map(pathOf), !ev.ctrlKey)) return;
      ev.preventDefault();
      ev.dataTransfer.dropEffect = ev.ctrlKey ? "copy" : "move";
      setOver(dest);
    },
    onDragLeave: () => setOver((o) => (o === dest ? null : o)),
    onDrop: (ev: DragEvent) => {
      if (!ev.dataTransfer.types.includes(DRAG)) return;
      ev.preventDefault();
      setOver(null);
      transfer(!ev.ctrlKey, dragged.current, dest);
    },
  });

  const inCloudFolder = !!listing?.inside_cloud_folder;
  const atCloudFolder = inCloudFolder && listing?.path === listing?.cloud_folder;
  const selSize = selected.reduce((n, e) => n + (e.is_dir || e.size < 0 ? 0 : e.size), 0);
  const content = menu && menuContent(menu.names);

  return (
    <section aria-labelledby="cloud-h">
      <h1 id="cloud-h" className="page-title">Cloud</h1>
      <p className="muted lead-note">Your {label}. Changes here happen in the cloud, and only when you make them.</p>
      {pairs.length > 1 && (
        <label className="xp-pair muted">Account
          <select value={pairName} onChange={(e) => { setChosen(e.target.value); setPath(""); setListing(null); setSel(NO_SELECTION); setActionErr(""); }}>
            {pairs.map((p) => <option key={p.name} value={p.name}>{p.name}</option>)}
          </select>
        </label>
      )}
      <div className="xp-bar">
        <button className="xp-tool" aria-label="Parent folder" title="Parent folder (Backspace)" disabled={!path} onClick={() => go(parentPath(path))}><Icon name="up" size={16} /></button>
        <nav aria-label="Folder path" className="xp-path">
          <ol className="xp-crumbs">
            {crumbs(path, label).map((c, i, all) => (
              <li key={c.path}>
                {i > 0 && <Icon name="chevron" size={14} />}
                {i === all.length - 1
                  ? <span aria-current="page">{c.label}</span>
                  : <button className={over === c.path ? "xp-over" : undefined} onClick={() => go(c.path)} {...dropProps(c.path)}>{c.label}</button>}
              </li>
            ))}
          </ol>
        </nav>
        <button className="xp-tool" aria-label="Refresh" title="Refresh (F5)" onClick={reload} disabled={loading || needsSignIn || !pairName}><Icon name="restore" size={16} /></button>
      </div>
      {pair && !needsSignIn && (
        <div className="xp-toolbar" role="toolbar" aria-label="File actions">
          <button onClick={newFolder} disabled={!canWrite}><Icon name="folder-plus" size={16} /> New folder</button>
          <button onClick={() => pickUpload(false)} disabled={!canWrite}><Icon name="upload" size={16} /> Upload</button>
          <button onClick={() => download(selected)} disabled={!selected.length || !!doc} title={docWhy || undefined}><Icon name="download" size={16} /> Download</button>
          <button className="xp-tool" aria-label="More actions" title="More actions" aria-haspopup="menu" disabled={!listing}
            onClick={(e) => { const r = e.currentTarget.getBoundingClientRect(); openMenu(selected.map((x) => x.name), r.left, r.bottom + 4); }}>
            <Icon name="more" size={16} />
          </button>
        </div>
      )}
      {inCloudFolder && (
        <p className="xp-note"><Icon name="cloud" size={16} />
          {atCloudFolder ? "This is the folder CloudFerry syncs with your computer." : "This is inside the folder CloudFerry syncs with your computer."}
        </p>
      )}
      {pair && !needsSignIn && <CloudEdits pair={pairName} label={label} bump={bump} ask={ask} follow={follow} onError={setActionErr} toast={toast} />}
      {actionErr && <Notice tone="bad" onClose={() => setActionErr("")}>{actionErr}</Notice>}
      {!pair ? (
        <div className="card"><Empty icon="cloud" title="No cloud account yet">Set up CloudFerry first, then you can browse your cloud here.</Empty></div>
      ) : needsSignIn ? (
        <div className="card">
          <Empty icon="lock" title={pair.signed_out ? `You are signed out of ${cloud}` : `${cloud} needs you to sign in again`}>
            Nothing was lost. Sign in to browse your {label}.
          </Empty>
          <div className="center"><SignInPrompt pair={pair} onSignIn={() => store.openSignIn(pair.name)} /></div>
        </div>
      ) : (
        <>
          {err && (
            <>
              <Notice tone="bad">{err}{listing ? " Showing what was there before." : ""}</Notice>
              <div><button onClick={reload}>Try again</button></div>
            </>
          )}
          {!listing ? (!err && <div className="card flush"><Skeleton rows={5} label="Loading the folder" /></div>) : (
            <div className={over === path ? "card xp-card xp-over" : "card xp-card"} data-file-drop-target="" data-drop-path={path}
              aria-busy={loading || !!working} onContextMenu={(e) => contextMenu(e)}
              onClick={(e) => { if (e.target === e.currentTarget) setSel(NO_SELECTION); }}>
              {entries.length === 0 ? (
                <Empty icon="folder" title="This folder is empty">Use Upload or New folder, or drag files here from your computer.</Empty>
              ) : (
                <>
                  <div className="frows-head xp-head" aria-hidden="true"><span>Name</span><span className="xp-h-size">Size</span><span className="xp-h-mod">Modified</span></div>
                  <ul className="xp-list" ref={list} role="listbox" aria-multiselectable="true" aria-label="Contents of this folder">
                    {entries.map((e) => {
                      const badge = syncBadge(e.sync);
                      const full = pathOf(e);
                      const isSel = sel.names.includes(e.name);
                      const isCut = !!clip?.cut && clip.pair === pairName && clip.dir === path && clip.items.some((x) => x.name === e.name);
                      return (
                        <li key={e.name} role="option" aria-selected={isSel} data-name={e.name} tabIndex={e.name === cursorName ? 0 : -1}
                          className={`xp-row${e.is_dir ? " xp-dir" : ""}${over === full ? " xp-over" : ""}${isCut ? " xp-cut" : ""}`}
                          draggable={!renaming && !e.locked} onDragStart={(ev) => dragStart(ev, e)} onDragEnd={() => setOver(null)}
                          {...(e.is_dir ? { ...dropProps(full), "data-file-drop-target": "", "data-drop-path": full } : {})}
                          onClick={(ev) => { setSel(select(sel, order, e.name, { ctrl: ev.ctrlKey || ev.metaKey, shift: ev.shiftKey })); setCursor(e.name); ev.currentTarget.focus(); }}
                          onDoubleClick={(ev) => { if (!ev.ctrlKey && !ev.shiftKey) openItem(e); }}
                          onKeyDown={(ev) => rowKey(ev, e)} onFocus={() => setCursor(e.name)} onContextMenu={(ev) => contextMenu(ev, e)}>
                          <span className="xp-icon"><Icon name={e.is_dir ? "folder" : isGoogleDoc(e) ? "doc" : "file"} size={18} /></span>
                          <span className="xp-name">
                            {e.is_dir && <span className="sr-only">Folder </span>}
                            {renaming === e.name
                              ? <RenameInput name={e.name} isDir={e.is_dir} onDone={(v) => { if (v === null) { setRenaming(""); requestAnimationFrame(() => focusRow(e.name)); } else rename(e, v); }} />
                              : e.name}
                            {badge && <span className={e.sync === "on" ? "chip ok" : "chip xp-tag"}>{e.sync === "on" && <Icon name="check" size={12} />}{badge}</span>}
                            {isGoogleDoc(e) && <span className="chip xp-tag"><Icon name="external" size={12} />Google file</span>}
                            {isCut && <span className="chip xp-tag">Cut</span>}
                          </span>
                          <span className="xp-size">{sizeText(e.is_dir, e.size, formatBytes)}</span>
                          <span className="xp-mod">{hasTime(e.mod_time) ? relativeTime(e.mod_time, store.now) : ""}</span>
                        </li>
                      );
                    })}
                  </ul>
                </>
              )}
            </div>
          )}
          <p className="xp-status muted" role="status">
            {working || (!listing ? "" : [
              selected.length
                ? `${selected.length === 1 ? `"${selected[0].name}" selected` : `${selected.length} items selected`}${selSize ? ` (${formatBytes(selSize)})` : ""}.`
                : entries.length ? `${plural(entries.length, "item")}.` : "",
              docWhy,
              clip && clip.pair === pairName
                ? `${plural(clip.items.length, "item")} ${clip.cut ? "cut" : "copied"}, Ctrl+V pastes.`
                : !selected.length && entries.length ? "Double-click to open, right-click for actions." : "",
            ].filter(Boolean).join(" "))}
          </p>
        </>
      )}
      {pair && <Transfers pair={pairName} bump={bump} onError={setActionErr} />}
      {menu && content && <ExplorerMenu x={menu.x} y={menu.y} items={content.items} note={content.note} onClose={() => setMenu(null)} />}
      {dialog}
    </section>
  );
}

/** Rename in place: Enter keeps, Escape or leaving the field drops it. The extension is not selected. */
function RenameInput(props: { name: string; isDir: boolean; onDone: (value: string | null) => void }) {
  const [value, setValue] = useState(props.name);
  const ref = useRef<HTMLInputElement>(null);
  const done = useRef(false);
  const finish = (v: string | null) => { if (!done.current) { done.current = true; props.onDone(v); } };
  useEffect(() => {
    const dot = props.isDir ? -1 : props.name.lastIndexOf(".");
    ref.current?.focus();
    ref.current?.setSelectionRange(0, dot > 0 ? dot : props.name.length);
  }, []);
  const stop = (e: { stopPropagation(): void }) => e.stopPropagation();
  return (
    <input ref={ref} className="xp-rename" aria-label={`New name for ${props.name}`} value={value} onChange={(e) => setValue(e.target.value)}
      onClick={stop} onDoubleClick={stop} onContextMenu={stop} onBlur={() => finish(null)}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.key === "Enter") { e.preventDefault(); finish(value); }
        else if (e.key === "Escape") { e.preventDefault(); finish(null); }
      }} />
  );
}
