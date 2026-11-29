import { Brand } from "../components/Icon";
import { SignInPanel } from "./SignIn";

// 35 squares that fill in over five weeks: sparse at the start, fuller at
// the end. Fixed, so the page looks the same on every visit.
const heroLevels = (() => {
  const out: number[] = [];
  let x = 17;
  for (let i = 0; i < 35; i++) {
    x = (x * 9301 + 49297) % 233280;
    const r = x / 233280;
    const p = i / 34;
    out.push(r < 0.25 + p * 0.75 ? (r < p * 0.5 ? 3 : r < 0.15 + p * 0.6 ? 2 : 1) : 0);
  }
  return out;
})();

export function Landing({ devAuth }: { devAuth?: boolean }) {
  return (
    <div className="screen">
      <main className="screen-main" style={{ gap: 28 }}>
        <Brand />
        <div className="hero-grid" aria-hidden="true">
          {heroLevels.map((lv, i) => (
            <span key={i} className={lv ? `lv${lv}` : undefined} style={{ "--i": i } as React.CSSProperties} />
          ))}
        </div>
        <div className="stack" style={{ gap: 12 }}>
          <h1 className="pitch">Some things are good for us but hard to start.</h1>
          <p className="lead" style={{ fontSize: 17 }}>
            Momentum keeps us moving in the right direction. Build your first rhythm and start taking steps today.
          </p>
        </div>
      </main>
      <div style={{ padding: "12px 16px 32px" }}>
        <SignInPanel devAuth={devAuth} />
      </div>
    </div>
  );
}
