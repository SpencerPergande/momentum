import { useEffect, useId, useRef, type ReactNode } from "react";
import { Link } from "../router";
import { Icon } from "./Icon";
import type { Cell, Range } from "../map/score";

/** Squares draws a tile's squares as a list, one item per day. */
export function Squares({ cells, range }: { cells: Cell[]; range: Range }) {
  const week = range === "This week";
  return (
    <ul className={`squares${week ? " squares-week" : ""}`} role="list" aria-label={week ? "This week" : "Last 5 weeks"}>
      {cells.map((c) => (
        <li key={`${c.day.year}-${c.day.month}-${c.day.day}`} className={`square square-${c.state}`} aria-label={c.label} />
      ))}
    </ul>
  );
}

/** Ring is the momentum ring around a rhythm's icon. */
export function Ring({ value, icon, size = 44 }: { value: number; icon: string; size?: number }) {
  const r = 18;
  const circ = 2 * Math.PI * r;
  const pct = Math.min(100, Math.max(0, value)) / 100;
  return (
    <span className="ring" style={{ width: size, height: size }} aria-hidden="true">
      <svg viewBox="0 0 44 44" width={size} height={size}>
        <circle cx="22" cy="22" r={r} className="ring-track" />
        <circle
          cx="22"
          cy="22"
          r={r}
          className="ring-value"
          strokeDasharray={`${circ * pct} ${circ}`}
          transform="rotate(-90 22 22)"
        />
      </svg>
      <span className="ring-icon">
        <Icon name={icon} size={size * 0.45} strokeWidth={1.9} />
      </span>
    </span>
  );
}

/** Nav is the bottom navigation. */
export function Nav({ current }: { current: "momentum" | "me" }) {
  return (
    <nav aria-label="Main" className="bottom-nav">
      <Link to="/" aria-current={current === "momentum" ? "page" : undefined}>
        <Icon name="mark" size={22} />
        Momentum
      </Link>
      <Link to="/me" aria-current={current === "me" ? "page" : undefined}>
        <Icon name="me" size={22} />
        Me
      </Link>
    </nav>
  );
}

/**
 * Sheet is a modal sheet: a dialog that takes focus, closes on Escape and
 * hands focus back when it goes. The page behind it is set inert by the
 * caller.
 */
export function Sheet({
  label,
  onClose,
  children,
}: {
  label: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const closeRef = useRef(onClose);
  useEffect(() => {
    closeRef.current = onClose;
  });
  useEffect(() => {
    const before = document.activeElement as HTMLElement | null;
    ref.current?.focus();
    return () => before?.focus?.();
  }, []);
  const id = useId();
  return (
    <div className="sheet-backdrop">
      <div
        ref={ref}
        id={id}
        role="dialog"
        aria-modal="true"
        aria-label={label}
        tabIndex={-1}
        className="sheet"
        onKeyDown={(e) => {
          if (e.key === "Escape") {
            e.stopPropagation();
            closeRef.current();
          }
        }}
      >
        {children}
      </div>
    </div>
  );
}
