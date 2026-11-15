import { useEffect, useState } from "react";
import { api } from "./api";

/** Mock mode only: a small control to flip between states. Hide it with &nosw. Light/dark with &scheme=dark|light. */
export default function DevSwitcher() {
  const [cur, setCur] = useState(api.dev?.current() ?? "");
  const params = new URLSearchParams(window.location.search);
  const scheme = params.get("scheme");
  useEffect(() => {
    if (scheme === "dark" || scheme === "light") document.documentElement.dataset.scheme = scheme;
    if (params.has("still")) document.documentElement.classList.add("still"); // screenshots: no animation
  }, [scheme]); // eslint-disable-line react-hooks/exhaustive-deps
  if (api.mode !== "mock" || params.has("nosw")) return null;
  return (
    <div className="devsw">
      <label>
        <span>Demo state</span>
        <select value={cur} onChange={(e) => { api.dev!.set(e.target.value); setCur(e.target.value); }}>
          {api.dev!.states.map((s) => <option key={s.id} value={s.id}>{s.label}</option>)}
        </select>
      </label>
    </div>
  );
}
