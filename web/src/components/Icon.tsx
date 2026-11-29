// Stroke icons. Rhythm icon keys are stored on the server as given.
const paths: Record<string, string> = {
  prayer: "M12 3c2 3 4 4.5 4 7.5a4 4 0 0 1-8 0C8 8 10 6 12 3zM8 21h8M12 14.5V21",
  running: "M13 4a2 2 0 1 0 0-.01M7 21l3-6 3 2v4M10 15l-1-5 4-2 3 3 3 1M6 11l3-1",
  chores: "M3 11l9-7 9 7M5 10v10h14V10M10 20v-5h4v5",
  reading: "M4 5a2 2 0 0 1 2-2h13v16H6a2 2 0 0 0-2 2zM4 21V5M8 7h7",
  journal: "M4 20h4L19 9l-4-4L4 16zM14 6l4 4",
  custom: "M12 3l2.6 5.6 6.1.7-4.5 4.2 1.2 6L12 16.5 6.6 19.5l1.2-6L3.3 9.3l6.1-.7z",
  plus: "M12 5v14M5 12h14",
  minus: "M5 12h14",
  back: "M15 6l-6 6 6 6",
  mark: "M4 17l5-5 4 3 7-8",
  me: "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 21a8 8 0 0 1 16 0",
  check: "M5 12.5l4.5 4.5L19 7.5",
  moon: "M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z",
  close: "M6 6l12 12M18 6L6 18",
};

export function Icon({ name, size = 22, strokeWidth = 1.8 }: { name: string; size?: number; strokeWidth?: number }) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={strokeWidth}
      strokeLinecap="round"
      strokeLinejoin="round"
      style={{ flex: "none" }}
    >
      <path d={paths[name] ?? paths.custom} />
    </svg>
  );
}

export function Brand() {
  return (
    <div className="brand">
      <span className="brand-mark" aria-hidden="true">
        <Icon name="mark" size={20} strokeWidth={2.4} />
      </span>
      Momentum
    </div>
  );
}
