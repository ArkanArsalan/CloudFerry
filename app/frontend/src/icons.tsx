// Inline SVG icons (24x24 grid, stroke = currentColor). No icon library.
import type { ReactNode } from "react";

const P: Record<string, ReactNode> = {
  check: <path d="M5 12.5l4.5 4.5L19 7.5" />,
  "check-circle": <><circle cx="12" cy="12" r="9" /><path d="M8 12.5l3 3 5-6" /></>,
  sync: <><path d="M20 11a8 8 0 0 0-14.5-3.5L4 9" /><path d="M4 4v5h5" /><path d="M4 13a8 8 0 0 0 14.5 3.5L20 15" /><path d="M20 20v-5h-5" /></>,
  alert: <><circle cx="12" cy="12" r="9" /><path d="M12 7.5v5.5" /><path d="M12 16.5v.01" /></>,
  warning: <><path d="M12 3.5l9.5 16.5h-19z" /><path d="M12 10v4.5" /><path d="M12 17.5v.01" /></>,
  clock: <><circle cx="12" cy="12" r="9" /><path d="M12 7v5l3 2" /></>,
  pause: <><path d="M9 6v12" /><path d="M15 6v12" /></>,
  play: <path d="M8 5.5v13l10.5-6.5z" />,
  offline: <><path d="M3 3l18 18" /><path d="M7.5 18.5A4.5 4.5 0 0 1 6 9.8a6 6 0 0 1 4-3.2" /><path d="M17.5 17.5H8" /><path d="M13 7a6 6 0 0 1 5.5 6 3.5 3.5 0 0 1-.5 4.5" /></>,
  lock: <><rect x="5" y="11" width="14" height="9" rx="2" /><path d="M8 11V8a4 4 0 0 1 8 0v3" /></>,
  user: <><circle cx="12" cy="8.5" r="3.5" /><path d="M5 20a7 7 0 0 1 14 0" /></>,
  folder: <path d="M3.5 7.5a2 2 0 0 1 2-2h3.8l2 2.5h7.2a2 2 0 0 1 2 2v7.5a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" />,
  file: <><path d="M7 3.5h7l4 4V19a1.5 1.5 0 0 1-1.5 1.5h-9.5A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5z" /><path d="M14 3.5v4h4" /></>,
  more: <path d="M5.5 12h.01M12 12h.01M18.5 12h.01" strokeWidth="3" />,
  "folder-plus": <><path d="M3.5 7.5a2 2 0 0 1 2-2h3.8l2 2.5h7.2a2 2 0 0 1 2 2v7.5a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" /><path d="M12 11v6M9 14h6" /></>,
  up: <><path d="M12 19V6" /><path d="M6.5 11.5L12 6l5.5 5.5" /></>,
  pencil: <><path d="M4.5 19.5l1-4L16 5a2.1 2.1 0 0 1 3 3L8.5 18.500z" /><path d="M14 7l3 3" /></>,
  move: <><path d="M3.5 7.500a2 2 0 0 1 2-2h3.800l2 2.500h7.200a2 2 0 0 1 2 2v7.500a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z" /><path d="M9 14h6M12.500 11.500L15 14l-2.500 2.500" /></>,
  scissors: <><circle cx="6.5" cy="6.5" r="2.5" /><circle cx="6.5" cy="17.5" r="2.5" /><path d="M8.5 8.2L19 18M8.5 15.8L19 6" /></>,
  clipboard: <><path d="M9 5H7a1.5 1.5 0 0 0-1.5 1.5V19A1.5 1.5 0 0 0 7 20.5h10a1.5 1.5 0 0 0 1.5-1.5V6.5A1.5 1.5 0 0 0 17 5h-2" /><rect x="9" y="3.5" width="6" height="3.5" rx="1" /></>,
  upload: <><path d="M12 19V6" /><path d="M6.5 11.5L12 6l5.5 5.5" /></>,
  download: <><path d="M12 5v13" /><path d="M6.5 12.5L12 18l5.5-5.5" /></>,
  trash: <><path d="M4.5 7h15" /><path d="M9.5 7V4.5h5V7" /><path d="M6.5 7l.8 12.5h9.4L17.5 7" /></>,
  cloud: <path d="M7 18.5a4.5 4.5 0 0 1-.6-8.96A6 6 0 0 1 18 10.5a4 4 0 0 1-.5 8z" />,
  "cloud-trash": <><path d="M7 17.5a4.5 4.5 0 0 1-.6-8.96A6 6 0 0 1 18 9.5" /><path d="M11 14h8" /><path d="M12.5 14l.6 5h3.8l.6-5" /></>,
  conflict: <><rect x="3.5" y="5" width="9" height="12" rx="1.5" /><rect x="11.5" y="8" width="9" height="12" rx="1.5" /></>,
  error: <><circle cx="12" cy="12" r="9" /><path d="M9 9l6 6" /><path d="M15 9l-6 6" /></>,
  gear: <><circle cx="12" cy="12" r="3" /><path d="M12 3.5v2.2M12 18.3v2.2M3.5 12h2.2M18.3 12h2.2M6 6l1.6 1.6M16.4 16.4L18 18M6 18l1.6-1.6M16.4 7.6L18 6" /></>,
  list: <><path d="M8 7h12" /><path d="M8 12h12" /><path d="M8 17h12" /><path d="M4 7v.01M4 12v.01M4 17v.01" /></>,
  home: <path d="M4 11l8-6.5 8 6.5V19a1 1 0 0 1-1 1h-4v-5.5h-6V20H5a1 1 0 0 1-1-1z" />,
  search: <><circle cx="11" cy="11" r="6" /><path d="M16 16l4 4" /></>,
  restore: <><path d="M4.5 12a7.5 7.5 0 1 0 2.4-5.5" /><path d="M4 4.5V8.5h4" /></>,
  external: <><path d="M14 4.5h5.5V10" /><path d="M19.5 4.5L11 13" /><path d="M17 14v4a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 5 18V9.5A1.5 1.5 0 0 1 6.5 8H10" /></>,
  chevron: <path d="M9 6l6 6-6 6" />,
  shield: <><path d="M12 3.5l7 2.5v5.5c0 4.5-3 7.5-7 9-4-1.5-7-4.5-7-9V6z" /><path d="M9 12l2.2 2.2L15.5 10" /></>,
  image: <><rect x="4" y="5" width="16" height="14" rx="2" /><circle cx="9" cy="10" r="1.5" /><path d="M5 17l5-4.5 3.5 3L16 13.5 19.5 17" /></>,
  music: <><path d="M9 17.5V6l9-2v11.5" /><circle cx="7" cy="17.5" r="2" /><circle cx="16" cy="15.5" r="2" /></>,
  video: <><rect x="3.5" y="6" width="13" height="12" rx="2" /><path d="M16.5 10.5l4-2.5v8l-4-2.5" /></>,
  desktop: <><rect x="3.5" y="5" width="17" height="11" rx="2" /><path d="M9 20h6" /><path d="M12 16v4" /></>,
  code: <><path d="M8.5 8L4.5 12l4 4" /><path d="M15.5 8l4 4-4 4" /></>,
  doc: <><path d="M7 3.5h7l4 4V19a1.5 1.5 0 0 1-1.5 1.5h-9.5A1.5 1.5 0 0 1 5.5 19V5A1.5 1.5 0 0 1 7 3.5z" /><path d="M8.5 12h7M8.5 15.5h7" /></>,
  info: <><circle cx="12" cy="12" r="9" /><path d="M12 11v5.5" /><path d="M12 7.5v.01" /></>,
  ferry: <><path d="M3.5 13.5h17l-2.5 4.5H6z" /><path d="M7 13.5V9.5h9v4" /><path d="M10 9.5V6.5h4v3" /><path d="M3 21c1.5-1 3-1 4.5 0s3 1 4.5 0 3-1 4.5 0 3 1 4.5 0" /></>,
  x: <><path d="M6 6l12 12" /><path d="M18 6L6 18" /></>,
};

export type IconName = keyof typeof P;

/** Decorative by default: the meaning is always in the text next to it. */
export function Icon(props: { name: IconName | string; size?: number; label?: string }) {
  const { name, size = 20, label } = props;
  return (
    <svg className="icon" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8"
      strokeLinecap="round" strokeLinejoin="round" role={label ? "img" : undefined} aria-label={label} aria-hidden={label ? undefined : true}>
      {P[name] ?? P.file}
    </svg>
  );
}

/** An icon that fits a folder name. */
export function folderIcon(name: string): IconName {
  switch (name) {
    case "Desktop": return "desktop";
    case "Documents": return "doc";
    case "Pictures": return "image";
    case "Music": return "music";
    case "Videos": return "video";
    case "Downloads": return "download";
    case "Projects": return "code";
    case "/": return "file";
    default: return "folder";
  }
}
