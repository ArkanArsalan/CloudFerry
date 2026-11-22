/** How long a toast stays: errors stay until dismissed (null), others go away by themselves. */
export const TOAST_MS = 9000;
export const MAX_TOASTS = 4;
export function toastTtl(tone: "ok" | "info" | "bad"): number | null {
  return tone === "bad" ? null : TOAST_MS;
}
