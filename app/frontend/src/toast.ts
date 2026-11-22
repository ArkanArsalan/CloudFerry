/** How long a toast stays: errors stay until dismissed (null), others go away by themselves. */
export const TOAST_MS = 9000;
export const MAX_TOASTS = 4;
export function toastTtl(tone: "ok" | "info" | "bad"): number | null {
  return tone === "bad" ? null : TOAST_MS;
}

/** Add a toast and keep at most `max`. The oldest non-error toast goes first; an error goes only when all are errors. */
export function capToasts<T extends { tone: string }>(list: T[], max: number = MAX_TOASTS): T[] {
  const out = [...list];
  while (out.length > max) {
    const i = out.findIndex((t) => t.tone !== "bad");
    out.splice(i === -1 ? 0 : i, 1);
  }
  return out;
}
