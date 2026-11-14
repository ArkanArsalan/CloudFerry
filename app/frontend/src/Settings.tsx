import { useEffect, useState } from "react";
import * as Service from "../bindings/github.com/ArkanArsalan/CloudFerry/app/internal/bridge/service.js";
import type { Config } from "../bindings/github.com/ArkanArsalan/CloudFerry/api/models.js";

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

const seconds = (n: number) => (n % 60 === 0 && n >= 60 ? `${n / 60} min` : `${n} s`);

/** Read-only view of the config. Changes are made in the file. */
export default function Settings(props: { setError: (m: string) => void }) {
  const { setError } = props;
  const [cfg, setCfg] = useState<Config | null>(null);

  useEffect(() => {
    Service.GetConfig().then(setCfg, (e) => setError(errText(e)));
  }, [setError]);

  if (!cfg) return <p className="muted">Loading…</p>;
  return (
    <section>
      <article className="card">
        <h2>General</h2>
        <dl>
          <dt>Config file</dt><dd>{cfg.config_path}</dd>
          <dt>Notifications</dt><dd>{cfg.daemon.notifications ? "on" : "off"}</dd>
          <dt>rclone setup</dt><dd>{cfg.daemon.rclone_mode === "own" ? "CloudFerry's own" : "advanced (your rclone config)"}</dd>
        </dl>
      </article>
      {(cfg.pairs ?? []).map((p) => (
        <article className="card" key={p.name}>
          <h2>{p.name}</h2>
          <dl>
            <dt>Local folder</dt><dd>{p.local}</dd>
            <dt>Cloud folder</dt><dd>{p.remote} ({p.provider})</dd>
            <dt>Wait after a change</dt><dd>{seconds(p.debounce)} (at most {seconds(p.max_wait)})</dd>
            <dt>Check the cloud every</dt><dd>{seconds(p.poll_interval)}</dd>
            <dt>Stop if more than this share would be deleted</dt><dd>{p.max_delete_percent}%</dd>
            <dt>Keep trash for</dt><dd>{p.trash_retention === "forever" ? "forever" : p.trash_retention.replace(/d$/, " days")}</dd>
            <dt>Ignored names</dt><dd>{(p.ignore ?? []).join("  ")}</dd>
          </dl>
        </article>
      ))}
      <div className="buttons">
        <button onClick={() => Service.OpenConfigFile().catch((e) => setError(errText(e)))}>Edit config file</button>
      </div>
      <p className="muted">Restart CloudFerry after editing (<code>systemctl --user restart cloudferry</code>).</p>
    </section>
  );
}
