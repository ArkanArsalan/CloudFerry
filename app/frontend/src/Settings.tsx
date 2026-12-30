import { ReactNode, useState } from "react";
import { api, Pair } from "./api";
import { CopyHelp, Dialog, Notice, Skeleton } from "./ui";
import { Icon } from "./icons";
import { StartupCard } from "./Startup";
import { SwitchCloudDialog } from "./SwitchCloud";
import { cloudLabel, otherProviders, ownKeyForm, Provider, PROVIDERS, shortCloud, signInState, signOutNote } from "./cloud";
import { OwnKey } from "./OwnKey";
import { retentionDays } from "./view";
import { Store } from "./store";
import { CloudFolderDialog } from "./CloudFolderDialog";
import { VersionRow } from "./Update";
import { words } from "./platform";

function Row(props: { label: string; children: ReactNode }) {
  return <div className="setting"><span>{props.label}</span><span className="value">{props.children}</span></div>;
}

function signInText(p: Pair): string {
  const why = signInState(p);
  if (why === "signed-out") return "Signed out";
  if (why) return "Sign-in needed";
  const age = p.auth_age_days;
  if (age === null || age === undefined) return "Signed in";
  return age === 0 ? "Signed in today" : age === 1 ? "Signed in yesterday" : `Signed in ${age} days ago`;
}

/**
 * Settings. The daemon has no endpoint to change settings (docs/API.md: "Not in v1"), so values that
 * live in the config file are shown, not edited; "Sign in again" and the links do work.
 * Left out on purpose: the account name (the daemon does not give it out) and Disconnect.
 */
export default function Settings(props: { store: Store }) {
  const { store } = props;
  const { config } = store;
  const [switching, setSwitching] = useState<Provider | null>(() => PROVIDERS.find((x) => x.id === api.dev?.start().switchDialog) ?? null);
  const [confirmOut, setConfirmOut] = useState(false);
  const [cloudDialog, setCloudDialog] = useState<"" | "rename" | "switch">("");
  const p = store.pairs.find((x) => x.home_mode) ?? store.pairs[0];
  const cp = config?.pairs?.find((x) => x.name === p?.name) ?? config?.pairs?.[0];
  const cloud = p?.remote.includes(":") ? p.remote.slice(p.remote.indexOf(":") + 1) : p?.remote ?? "";
  const days = retentionDays(cp?.trash_retention);
  const label = cloudLabel(p);
  const name = shortCloud(label);
  const why = signInState(p);
  const outNote = signOutNote(p);

  return (
    <section aria-labelledby="settings-h">
      <h1 id="settings-h" className="page-title">Settings</h1>
      {store.error && <Notice tone="bad" onClose={() => store.setError("")}>{store.error}</Notice>}

      <div className="card">
        <h2>Cloud</h2>
        <Row label="Cloud storage">{p ? label : "…"}</Row>
        <Row label="Sign-in">{p ? signInText(p) : "…"}</Row>
        {p && why && !p.can_sign_in && <CopyHelp text={p.auth_help} />}
        {outNote && <Notice tone="warn">{outNote}</Notice>}
        <div className="buttons">
          {p?.can_sign_in && (
            <button className={why ? "primary" : undefined} onClick={() => store.openSignIn(p.name)}>
              <Icon name="user" size={16} /> {why === "signed-out" ? "Sign in" : "Sign in again"}
            </button>
          )}
          {p && !p.signed_out && <button disabled={store.busy} onClick={() => setConfirmOut(true)}>Sign out</button>}
          {p?.home_mode && p.can_sign_in && otherProviders(p).map((o) => (
            <button key={o.id} disabled={store.busy} onClick={() => setSwitching(o)}>Switch to {o.label}…</button>
          ))}
        </div>
        <p className="muted">CloudFerry syncs with one cloud at a time.</p>
        {p && ownKeyForm(p) !== "hidden" && <OwnKey key={p.name} store={store} pair={p} />}
      </div>

      <div className="card">
        <h2>{name} folder</h2>
        <Row label={`Folder in ${label}`}>{p?.cloud_folder || cloud || "…"}</Row>
        {p?.cloud_folder_note && <Notice tone="bad">{p.cloud_folder_note}</Notice>}
        <div className="buttons">
          <button disabled={!p || !!p.cloud_folder_note} onClick={() => setCloudDialog("rename")}>Rename…</button>
          <button disabled={!p || !!p.cloud_folder_note} onClick={() => setCloudDialog("switch")}>Use another folder…</button>
        </div>
        <p className="muted">CloudFerry only uses this folder. Renaming keeps your files and what CloudFerry knows about them. Using another folder checks your folders against it first; the old folder stays in {name} untouched.</p>
      </div>

      <StartupCard toast={store.toast} />

      <div className="card">
        <h2>Safety and notifications</h2>
        {!config ? <Skeleton rows={3} /> : (
          <>
            <Row label="Notifications">{config.daemon.notifications ? "On" : "Off"}</Row>
            <Row label="Start syncing by itself when the check finds nothing to decide">{config.daemon.auto_start ? "On" : "Off"}</Row>
            <Row label="Delete guard">Ask before deleting more than {cp?.max_delete_percent ?? 25}% of a folder</Row>
            <Row label="When a file changed in both places">
              {cp?.conflicts === "keep-both" ? "Keep both versions (side by side)" : "Keep the newer version (the older one goes to the trash)"}
            </Row>
            <Row label="Trash">{days ? `Kept for ${days} days` : "Kept until you remove it"}</Row>
            <p className="muted">These come from the settings file. To change one, open the file under Advanced and restart CloudFerry.</p>
          </>
        )}
      </div>

      <details className="card advanced">
        <summary><h2>Advanced</h2></summary>
        <Row label="Settings file"><code>{config?.config_path ?? "…"}</code></Row>
        <div className="buttons"><button disabled={!config} onClick={() => store.act(() => api.openConfigFile())}><Icon name="external" size={16} /> Open</button></div>
        <Row label={words().keyringRow}>
          {config?.daemon.rclone_mode === "advanced" ? "Advanced setup (managed by you)"
            : config?.daemon.rclone_config_encrypted ? "Encrypted" : words().notEncrypted}
        </Row>
      </details>

      <div className="card">
        <h2>About</h2>
        <VersionRow store={store} />
        <p className="muted">Carries your files between your cloud and your desktop, both ways.</p>
        <div className="buttons"><button onClick={() => store.act(() => api.openProjectPage())}><Icon name="external" size={16} /> CloudFerry on GitHub</button></div>
      </div>

      {confirmOut && p && (
        <Dialog title={`Sign out of ${name}?`} onClose={() => setConfirmOut(false)}>
          <p>Syncing stops. Your files and folders stay on this computer and in {name}.</p>
          <div className="buttons">
            <button className="primary" disabled={store.busy} onClick={() => { setConfirmOut(false); store.act(() => api.signOut(p.name)); }}>Sign out</button>
            <button onClick={() => setConfirmOut(false)}>Cancel</button>
          </div>
        </Dialog>
      )}
      {cloudDialog && p && (
        <CloudFolderDialog store={store} pair={p} current={p.cloud_folder || cloud} mode={cloudDialog} onClose={() => setCloudDialog("")}
          onDone={() => { setCloudDialog(""); store.refresh(); }} />
      )}

      {switching && p && (
        <SwitchCloudDialog pair={p} to={switching} onClose={() => setSwitching(null)} onSwitched={async () => {
          setSwitching(null);
          await store.refresh();
          store.openSignIn(p.name, { note: `CloudFerry checks every folder that was on against ${switching.label} before anything syncs.` });
        }} />
      )}
    </section>
  );
}
