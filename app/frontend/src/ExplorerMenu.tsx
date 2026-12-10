import { KeyboardEvent, useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Icon } from "./icons";

export interface MenuItem { label: string; icon: string; run: () => void; keys?: string; danger?: boolean; disabled?: boolean; sep?: boolean }

/** A context menu at a point of the window; arrows move, Escape or a click outside closes it. */
export default function ExplorerMenu(props: { x: number; y: number; items: MenuItem[]; note?: string; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ left: props.x, top: props.y });
  const close = useRef(props.onClose);
  close.current = props.onClose;

  useLayoutEffect(() => {
    const el = ref.current!;
    const { width, height } = el.getBoundingClientRect();
    setPos({
      left: Math.max(8, Math.min(props.x, window.innerWidth - width - 8)),
      top: Math.max(8, Math.min(props.y, window.innerHeight - height - 8)),
    });
  }, [props.x, props.y]);

  useEffect(() => {
    const back = document.activeElement as HTMLElement | null;
    ref.current?.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus({ preventScroll: true });
    const outside = (e: Event) => { if (!ref.current?.contains(e.target as Node)) close.current(); };
    const gone = () => close.current();
    document.addEventListener("pointerdown", outside, true);
    window.addEventListener("resize", gone);
    window.addEventListener("blur", gone);
    window.addEventListener("scroll", gone);
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("resize", gone);
      window.removeEventListener("blur", gone);
      window.removeEventListener("scroll", gone);
      if (back?.isConnected && (!document.activeElement || document.activeElement === document.body)) back.focus({ preventScroll: true });
    };
  }, []);

  const key = (e: KeyboardEvent) => {
    e.stopPropagation();
    const all = [...ref.current!.querySelectorAll<HTMLButtonElement>("button:not(:disabled)")];
    const i = all.indexOf(document.activeElement as HTMLButtonElement);
    const to = e.key === "ArrowDown" ? i + 1 : e.key === "ArrowUp" ? i - 1 : e.key === "Home" ? 0 : e.key === "End" ? all.length - 1 : null;
    if (to !== null) { e.preventDefault(); all[(to + all.length) % all.length]?.focus(); }
    else if (e.key === "Escape" || e.key === "Tab") { e.preventDefault(); props.onClose(); }
  };

  return createPortal(
    <div ref={ref} className="xp-menu" style={pos} onKeyDown={key} onContextMenu={(e) => e.preventDefault()}>
      <div role="menu" aria-label="Actions">
        {props.items.map((it) => (
          <button key={it.label} role="menuitem" tabIndex={-1} disabled={it.disabled}
            className={`${it.danger ? "danger-item" : ""}${it.sep ? " sep" : ""}`}
            onClick={() => { props.onClose(); it.run(); }}>
            <Icon name={it.icon} size={16} /><span>{it.label}</span>{it.keys && <kbd>{it.keys}</kbd>}
          </button>
        ))}
      </div>
      {props.note && <p className="xp-menu-note"><Icon name="lock" size={14} /><span>{props.note}</span></p>}
    </div>,
    document.body,
  );
}
