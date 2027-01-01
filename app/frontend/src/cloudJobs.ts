// Follows one transfer until it ends. Lives outside the components so that "open" still opens the
// file when the user has moved to another tab meanwhile.
import { api, CloudJob } from "./api";
import { jobRunning } from "./explorerModel";
import { errText } from "./ui";

const EVERY = 600;

export function watchJob(pair: string, id: string, onEnd: (job: CloudJob) => void, onLost: (message: string) => void) {
  let fails = 0;
  const tick = async () => {
    try {
      const job = (await api.cloudJobs(pair)).find((j) => j.id === id);
      if (!job) return onLost("The transfer was lost, probably because CloudFerry restarted. Try again.");
      if (!jobRunning(job)) return onEnd(job);
      fails = 0;
    } catch (e) {
      if (++fails > 5) return onLost(errText(e));
    }
    window.setTimeout(tick, EVERY);
  };
  window.setTimeout(tick, EVERY);
}
