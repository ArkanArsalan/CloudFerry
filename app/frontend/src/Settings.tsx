import { ReactNode, useState } from "react";
import { api } from "./api";
import { Dialog, Notice, Skeleton } from "./ui";
import { Icon } from "./icons";
import { SignInDialog } from "./SignIn";
import { retentionDays } from "./view";
import { Store } from "./store";

function Row(props: { label: string; children: ReactNode }) {
  return <div className="setting"><span>{props.label}</span><span className="value">{props.children}</span></div>;
}

/**
 * Settings. The daemon has no endpoint to change settings (docs/API.md: "Not in v1"), so values that
 * live in the config file are shown, not edited; "Sign in again" and the links do work.
 * Left out on purpose: Apple ID (the daemon does not give it out), Disconnect, rename of the cloud folder.
 */
export default function Settings(props: { store: Store }) {
  const { store } = props;
  const { config } = store;
  const [signIn, setSignIn] = useState(false);
  const [confirmOut, setConfirmOut] = useState(false);
  const p = store.pairs.find((x) => x.home_mode) ?? store.pairs[0];
  const cp = config?.pairs?.find((x) => x.name === p?.name) ?? config?.pairs?.[0];
  const cloud = p?.remote.includes(":") ? p.remote.slice(p.remote.indexOf(":") + 1) : p?.remote ?? "";
  const days = retentionDays(cp?.trash_retention);
  const age = p?.auth_age_days;

  return (
    <section aria-labelledby="settings-h">
      <h1 id="settings-h" className="page-title">Settings</h1>
      {store.error && <Notice tone="bad" onClose={() => store.setError("")}>{store.error}</Notice>}

      <div className="card">
        <h2>Account</h2>
        <Row label="iCloud">{p?.signed_out ? "Signed out" : age === null || age === undefined ? "Signed in" : age === 0 ? "Signed in today" : age === 1 ? "Signed in yesterday" : `Signed in ${age} days ago`}</Row>
        <div className="buttons">
          <button disabled={!p} onClick={() => setSignIn(true)}><Icon name="user" size={16} /> {p?.signed_out ? "Sign in" : "Sign in again"}</button>
          {!p?.signed_out && <button disabled={!p || store.busy} onClick={() => setConfirmOut(true)}>Sign out</button>}
        </div>
      </div>

      <div className="card">
        <h2>Cloud folder</h2>
        <Row label="Folder in iCloud Drive">{cloud || "…"}</Row>
        <p className="muted">CloudFerry only uses this folder. The name is chosen when you connect; changing it means checking everything again, so it cannot be changed here yet.</p>
      </div>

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
        <Row label="Keyring">
          {config?.daemon.rclone_mode === "advanced" ? "Advanced setup (managed by you)"
            : config?.daemon.rclone_config_encrypted ? "Encrypted" : "Not encrypted (no keyring found)"}
        </Row>
      </details>

      <div className="card">
        <h2>About</h2>
        <Row label="Version">{store.version || "unknown"}</Row>
        <p className="muted">Carries your files between your cloud and your desktop, both ways.</p>
        <div className="buttons"><button onClick={() => store.act(() => api.openProjectPage())}><Icon name="external" size={16} /> CloudFerry on GitHub</button></div>
      </div>

      {confirmOut && p && (
        <Dialog title="Sign out of iCloud?" onClose={() => setConfirmOut(false)}>
          <p>Sign out of iCloud? Syncing stops. Your files and folders stay on this computer and in iCloud.</p>
          <div className="buttons">
            <button className="primary" disabled={store.busy} onClick={() => { setConfirmOut(false); store.act(() => api.signOut(p.name)); }}>Sign out</button>
            <button onClick={() => setConfirmOut(false)}>Cancel</button>
          </div>
        </Dialog>
      )}
      {signIn && p && (
        <SignInDialog pair={p.name} onClose={() => setSignIn(false)} onSignedIn={() => { setSignIn(false); store.refresh(); }} />
      )}
    </section>
  );
}
