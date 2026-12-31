// Settings card "Startup" (FR-42, FR-47): start the sync daemon and the tray icon at login.
import { useCallback, useEffect, useState } from "react";
import { api, Startup } from "./api";
import { Notice, Skeleton, Toggle, errText } from "./ui";
import { Icon } from "./icons";
import type { Store } from "./store";
import { words } from "./platform";

export function StartupCard(props: { toast: Store["toast"] }) {
  const [startup, setStartup] = useState<Startup | null>(null);
  const [err, setErr] = useState("");
  const [saving, setSaving] = useState<boolean | null>(null); // the value being saved

  const label = words().startAtLogin;

  const load = useCallback(() => {
    setErr("");
    api.getStartup().then(setStartup, (e) => setErr(errText(e)));
  }, []);
  useEffect(load, [load]);

  const change = async (on: boolean) => {
    setSaving(on);
    try {
      setStartup(await api.setStartup(on));
    } catch (e) {
      props.toast(`The startup setting was not changed: ${errText(e)}`, "bad");
    } finally {
      setSaving(null);
    }
  };

  return (
    <div className="card">
      <h2>Startup</h2>
      {err ? (
        <>
          <Notice tone="bad">Could not read the startup setting: {err}</Notice>
          <div className="buttons"><button onClick={load}>Try again</button></div>
        </>
      ) : !startup ? (
        <Skeleton rows={1} label="Loading the startup setting" />
      ) : (
        <>
          <div className="switch-row">
            <span>
              <strong>{label}</strong>
              <span className="muted">Keeps your files syncing in the background and shows the tray icon after you sign in to your computer.</span>
            </span>
            <Toggle label={label} checked={saving ?? startup.start_at_login} disabled={saving !== null} onChange={change} />
          </div>
          {startup.note && <p className="muted note-line" role="status"><Icon name="info" size={16} /> {startup.note}</p>}
        </>
      )}
    </div>
  );
}
