// Settings > Cloud: the confirmation of "Switch to OneDrive / iCloud Drive" (FR-43).
import { useState } from "react";
import { api, Pair } from "./api";
import { Dialog, errText } from "./ui";
import { Icon } from "./icons";
import { cloudLabel, isKeyringError, Provider } from "./cloud";

export function SwitchCloudDialog(props: { pair: Pair; to: Provider; onClose: () => void; onSwitched: () => void }) {
  const [{ from, to }] = useState(() => ({ from: cloudLabel(props.pair), to: props.to })); // the pair changes under the dialog
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const go = async () => {
    setBusy(true);
    setError("");
    try {
      await api.switchProvider(props.pair.name, to.id);
      props.onSwitched();
    } catch (e) {
      setError(errText(e));
      setBusy(false);
    }
  };

  return (
    <Dialog title={`Switch to ${to.label}?`} onClose={busy ? () => {} : props.onClose}>
      <p>
        Your files stay on this computer and in {from}. CloudFerry signs out, you sign in to {to.label}, and every folder
        that was on is checked again; nothing is deleted.
      </p>
      {error && <p className="field-error" role="alert"><Icon name="alert" size={16} /> {error}</p>}
      <div className="buttons">
        <button className="primary" disabled={busy} onClick={go}>{busy ? "Switching…" : isKeyringError(error) ? "Try again" : `Switch to ${to.label}`}</button>
        <button disabled={busy} onClick={props.onClose}>Cancel</button>
      </div>
    </Dialog>
  );
}
