// Small shared building blocks: dialog, toggle, progress bar, skeleton, empty state, file list.
import { ReactNode, useEffect, useId, useRef, useState } from "react";
import { Icon } from "./icons";

export const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** A modal dialog on the native <dialog> element: focus stays inside, Escape closes it unless `locked`. */
export function Dialog(props: { title: string; onClose: () => void; children: ReactNode; wide?: boolean; keepOnBackdrop?: boolean; locked?: boolean; describedBy?: string }) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) d.showModal();
    return () => { if (d?.open) d.close(); };
  }, []);
  return (
    <dialog ref={ref} className={props.wide ? "dialog wide" : "dialog"} aria-labelledby={id} aria-describedby={props.describedBy}
      onCancel={(e) => { e.preventDefault(); props.onClose(); }}
      onKeyDown={(e) => { if (props.locked && e.key === "Escape") e.preventDefault(); }}
      // Some engines close on a second Escape whatever "cancel" says.
      onClose={() => { if (props.locked && ref.current && !ref.current.open) ref.current.showModal(); }}
      onClick={(e) => { if (e.target === ref.current && !props.keepOnBackdrop) props.onClose(); }}>
      <div className="dialog-body">
        <h2 id={id}>{props.title}</h2>
        {props.children}
      </div>
    </dialog>
  );
}

export function Toggle(props: { checked: boolean; onChange: (next: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <label className="switch">
      <input type="checkbox" role="switch" aria-label={props.label} checked={props.checked} disabled={props.disabled}
        onChange={(e) => props.onChange(e.target.checked)} />
      <span className="track" aria-hidden="true" />
    </label>
  );
}

/** A progress bar; `value` null means "working, no percentage yet". */
export function Bar(props: { value: number | null; label: string }) {
  const { value, label } = props;
  return (
    <div className={value === null ? "bar indeterminate" : "bar"} role="progressbar" aria-label={label}
      aria-valuemin={0} aria-valuemax={100} aria-valuenow={value ?? undefined}>
      <span style={value === null ? undefined : { width: `${value}%` }} />
    </div>
  );
}

// Marks the test app (vite dev server) apart from the release app; production builds drop it.
export function TestBadge() {
  if (!import.meta.env.DEV) return null;
  return <span className="test-badge">{import.meta.env.VITE_CLOUDFERRY_LIVE ? "TEST · REAL FOLDERS" : "TEST"}</span>;
}

export function Spinner() {
  return <span className="spinner" aria-hidden="true" />;
}

/** Grey placeholder rows while a list loads. */
export function Skeleton(props: { rows?: number; label?: string }) {
  return (
    <div className="skeleton" role="status" aria-label={props.label ?? "Loading"}>
      {Array.from({ length: props.rows ?? 3 }, (_, i) => (
        <div key={i} className="skel-row"><span className="skel round" /><span className="skel line" style={{ width: `${70 - i * 12}%` }} /><span className="skel short" /></div>
      ))}
    </div>
  );
}

export function Empty(props: { icon: string; title: string; children?: ReactNode }) {
  return (
    <div className="empty-state">
      <span className="empty-icon"><Icon name={props.icon} size={28} /></span>
      <p className="empty-title">{props.title}</p>
      {props.children && <p className="muted">{props.children}</p>}
    </div>
  );
}

export function Notice(props: { tone: "ok" | "bad" | "warn" | "info"; children: ReactNode; onClose?: () => void }) {
  const icon = props.tone === "ok" ? "check-circle" : props.tone === "info" ? "info" : "alert";
  return (
    <div className={`notice ${props.tone}`} role={props.tone === "bad" ? "alert" : "status"}>
      <Icon name={icon} size={18} />
      <span>{props.children}</span>
      {props.onClose && <button className="icon-btn" onClick={props.onClose} aria-label="Dismiss"><Icon name="x" size={16} /></button>}
    </div>
  );
}

/** The daemon's instructions for a sign-in the app cannot do (`auth_help`), with a Copy button. */
export function CopyHelp(props: { text: string }) {
  const [copied, setCopied] = useState(false);
  if (!props.text) return null;
  const copy = () => navigator.clipboard.writeText(props.text).then(() => setCopied(true), () => setCopied(false));
  return (
    <div className="copy-help">
      <p>{props.text}</p>
      <button type="button" onClick={copy}><Icon name="file" size={16} /> {copied ? "Copied" : "Copy"}</button>
      <span className="sr-only" role="status">{copied ? "Copied to the clipboard" : ""}</span>
    </div>
  );
}

/** At most `max` names in an expandable list, then "…and N more". */
export function FileList(props: { title: string; names: string[]; total: number; max?: number; render?: (n: string) => ReactNode }) {
  const { title, names, total, max = 200, render } = props;
  if (total === 0) return null;
  const shown = names.slice(0, max);
  return (
    <details className="filelist">
      <summary>{title} <span className="count">{total}</span></summary>
      <ul tabIndex={0} aria-label={title}>
        {shown.map((n) => <li key={n}>{render ? render(n) : n}</li>)}
        {total > shown.length && <li className="muted">…and {total - shown.length} more</li>}
      </ul>
    </details>
  );
}

/** Messages at the bottom of the window. A polite live region: screen readers announce them, nothing steals focus. */
export function Toasts(props: { items: { id: number; tone: "ok" | "info" | "bad"; text: string }[]; onDismiss: (id: number) => void }) {
  return (
    <div className="toasts" role="status" aria-live="polite" aria-atomic="false">
      {props.items.map((t) => (
        <div key={t.id} className={`toast ${t.tone}`} role={t.tone === "bad" ? "alert" : undefined}>
          <Icon name={t.tone === "ok" ? "check-circle" : t.tone === "info" ? "info" : "alert"} size={18} />
          <span>{t.text}</span>
          <button className="icon-btn" onClick={() => props.onDismiss(t.id)} aria-label="Dismiss"><Icon name="x" size={16} /></button>
        </div>
      ))}
    </div>
  );
}
