// The state chip of a folder row. Pure, so it can be tested without the UI.
// Type-only imports: this file must stay free of runtime imports (node --test runs it directly).
import type { Pair } from "./model";
import type { BannerKind } from "./view";

export interface Chip { tone: "ok" | "info" | "warn" | "bad" | "off"; label: string; icon?: string }

interface FolderLike { state: string; outcome?: string; where?: string; name: string }

/** A folder that is on cannot say "Synced" while the banner says sync is not working. Icon and word, never colour alone. */
export function degradedChip(kind: BannerKind): Chip | null {
  switch (kind) {
    case "offline": return { tone: "warn", label: "Offline", icon: "offline" };
    case "retrying":
    case "keyring": return { tone: "warn", label: "Waiting to retry", icon: "clock" };
    case "signin": return { tone: "bad", label: "Sign in needed", icon: "user" };
    case "error": return { tone: "bad", label: "Not syncing", icon: "alert" };
    default: return null;
  }
}

/** The healthy "on" state has no chip (null): a quiet list says "all is well". The switch carries an sr-only "Synced".
 * `bannerKind` is the kind from bannerFor (view.ts), so the chip and the banner never disagree. */
export function chipFor(f: FolderLike, home: Pair, needsYou: boolean, file: string, bannerKind: BannerKind): Chip | null {
  // A folder the daemon stopped on its own (two items of one name, a missing marker) waits for the user.
  const stopped = f.state === "on" && (f.outcome === "DuplicateNames" || (home.state === "attention" && f.outcome === "AccessCheckFailed"));
  if (needsYou || stopped) return { tone: "bad", label: "Needs you", icon: "alert" };
  if (f.state === "check_queued") return { tone: "warn", label: "Waiting", icon: "clock" };
  if (f.state === "checking") return { tone: "info", label: "Checking", icon: "search" };
  if (f.state === "checked") return { tone: "warn", label: "Checked", icon: "check" };
  if (f.state === "queued") return { tone: "warn", label: "Waiting", icon: "clock" };
  if (f.state === "linking") return { tone: "info", label: "Syncing", icon: "sync" };
  if (f.state === "off") return { tone: "off", label: "Off" };
  if (f.where === "none") return { tone: "warn", label: "Missing", icon: "warning" };
  const bad = degradedChip(bannerKind);
  if (bad) return bad; // before "Paused": signed out also sets paused
  if (home.paused) return { tone: "warn", label: "Paused", icon: "pause" };
  if (home.state === "syncing" && file && file.startsWith(f.name + "/")) return { tone: "info", label: "Syncing", icon: "sync" };
  if (home.state === "pending") return { tone: "warn", label: "Waiting", icon: "clock" };
  return null;
}
