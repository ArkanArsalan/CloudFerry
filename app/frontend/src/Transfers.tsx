import { useEffect, useState } from "react";
import { api, CloudJob } from "./api";
import { jobPercent, jobRunning, jobTitle, plural } from "./explorerModel";
import { formatBytes } from "./model";
import { Bar, errText } from "./ui";
import { Icon } from "./icons";

const dismissed = new Set<string>(); // finished rows the user closed, for this session

/** The tray of running and finished transfers of one account. `bump` changes when one was started. */
export default function Transfers(props: { pair: string; bump: number; onError: (m: string) => void }) {
  const { pair, bump, onError } = props;
  const [jobs, setJobs] = useState<CloudJob[]>([]);
  const [, setTick] = useState(0);
  const running = jobs.some(jobRunning);

  useEffect(() => {
    let live = true;
    const read = () => api.cloudJobs(pair).then((j) => { if (live) setJobs(j); }, () => {});
    read();
    const t = running ? window.setInterval(read, 700) : 0;
    return () => { live = false; clearInterval(t); };
  }, [pair, bump, running]);

  // A finished "open" needs no row: the file is on screen.
  const shown = jobs.filter((j) => !dismissed.has(j.id) && !(j.kind === "open" && j.state === "done"));
  if (shown.length === 0) return null;
  return (
    <section className="card flush xp-tray" aria-label="Transfers">
      <ul>
        {shown.map((j) => {
          const busy = jobRunning(j);
          const pct = jobPercent(j);
          const failed = !busy && j.state !== "done" && !j.state.startsWith("cancel");
          return (
            <li key={j.id}>
              <span className={`xp-job-icon ${failed ? "bad" : j.state === "done" ? "ok" : ""}`}>
                <Icon name={failed ? "alert" : j.state === "done" ? "check-circle" : j.kind === "upload" ? "upload" : "download"} size={18} />
              </span>
              <div className="xp-job">
                <div className="xp-job-line">
                  <strong>{jobTitle(j)}</strong>
                  {busy && <span className="xp-job-file muted">{j.current}</span>}
                  <span className="xp-job-fig">
                    {busy
                      ? `${formatBytes(j.bytes_done)}${j.bytes_total > 0 ? ` of ${formatBytes(j.bytes_total)}` : ""}`
                      : j.state === "done" ? plural(j.files_done, "file") : ""}
                  </span>
                </div>
                {busy && <Bar value={pct} label={jobTitle(j)} />}
                {failed && j.error && <p className="muted">{j.error}</p>}
              </div>
              {busy
                ? <button onClick={() => api.cloudCancelJob(pair, j.id).catch((e) => onError(errText(e)))}>Cancel</button>
                : <button className="icon-btn" aria-label="Dismiss" onClick={() => { dismissed.add(j.id); setTick((n) => n + 1); }}><Icon name="x" size={16} /></button>}
            </li>
          );
        })}
      </ul>
    </section>
  );
}
