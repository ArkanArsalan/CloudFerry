// The active-tab underline is one yellow wake that glides from tab to tab (the ferry
// crossing the rail), instead of jumping. It measures the active tab and sets
// --wx / --ww on the nav; CSS moves .tab-wake with a transform. The first placement
// and resizes are instant (no slide in from the left edge); only a tab change glides.
import { RefObject, useLayoutEffect, useRef } from "react";

export function useTabWake(nav: RefObject<HTMLElement | null>, active: string) {
  const placed = useRef(false);
  const last = useRef(active);

  useLayoutEffect(() => {
    const el = nav.current;
    if (!el) { placed.current = false; return; }
    const place = (glide: boolean) => {
      const on = el.querySelector<HTMLElement>(".tab.on");
      if (!on) return;
      el.classList.toggle("wake-instant", !glide);
      el.style.setProperty("--wx", `${on.offsetLeft}px`);
      el.style.setProperty("--ww", `${on.offsetWidth}`);
      el.classList.add("glide");
      if (glide) on.scrollIntoView({ block: "nearest", inline: "nearest", behavior: "smooth" });
    };
    const changed = last.current !== active;
    last.current = active;
    place(placed.current && changed);
    placed.current = true;
    // Font loading, a badge appearing or a narrower window change the widths: follow without a slide.
    const ro = new ResizeObserver(() => place(false));
    ro.observe(el);
    el.querySelectorAll(".tab").forEach((t) => ro.observe(t));
    return () => ro.disconnect();
  }, [nav, active]);
}

/** -1 when the new tab is left of the old one, 1 when right of it, 0 for the first paint. */
export function travel(order: string[], from: string, to: string): -1 | 0 | 1 {
  const a = order.indexOf(from), b = order.indexOf(to);
  if (a < 0 || b < 0 || a === b) return 0;
  return b > a ? 1 : -1;
}
