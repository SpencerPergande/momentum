import { useQuery } from "@tanstack/react-query";
import { friendlyError, useClient } from "../api/clients";
import { useSignOut } from "../auth";
import { Icon } from "../components/Icon";
import type { User } from "../gen/momentum/identity/v1/user_pb";
import { RhythmKind, RhythmState, type Rhythm } from "../gen/momentum/rhythm/v1/rhythm_pb";
import { RhythmService } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { Link, Redirect } from "../router";
import { describeTempo } from "../rhythms/tempo";

export const rhythmsKey = ["rhythms"] as const;

/** useRhythms reads every page of ListRhythms (at most 50 active rhythms). */
export function useRhythms() {
  const client = useClient(RhythmService);
  return useQuery({
    queryKey: rhythmsKey,
    queryFn: async () => {
      const all: Rhythm[] = [];
      let pageToken = "";
      do {
        const res = await client.listRhythms({ pageSize: 100, pageToken });
        all.push(...res.rhythms);
        pageToken = res.nextPageToken;
      } while (pageToken);
      return all;
    },
  });
}

/**
 * Home is a first, minimal Momentum Map: one tile per rhythm with its name,
 * small step and five weeks of squares. Steps and scores arrive with the
 * step and momentum services, so every square is empty for now and today's
 * square is outlined.
 */
export function Home({ user }: { user: User }) {
  const rhythms = useRhythms();
  const signOut = useSignOut();
  const today = new Date();
  const dateLabel = today.toLocaleDateString(undefined, { weekday: "short", month: "short", day: "numeric" });

  // Only a fresh empty list sends the person to /first. Old cached data can
  // be empty from before a rhythm was built.
  if (rhythms.data && !rhythms.isFetching && rhythms.data.filter(isActive).length === 0) return <Redirect to="/first" />;

  return (
    <div className="screen">
      <main className="screen-main" style={{ gap: 18 }}>
        <header className="stack" style={{ gap: 4 }}>
          <div className="map-header">
            <h1 className="title">Momentum</h1>
            <span className="small muted">{dateLabel}</span>
          </div>
          <p className="small muted">Signed in as {user.name || user.email}</p>
        </header>

        <h2 className="section-label" style={{ fontSize: 18, color: "var(--ink)", fontFamily: "var(--display)" }}>
          Rhythms
        </h2>

        {rhythms.isPending && <p className="muted">Loading rhythms…</p>}
        {rhythms.isError && (
          <p role="alert" className="alert">
            {friendlyError(rhythms.error)}
          </p>
        )}
        {rhythms.data && (
          <ul className="tile-grid">
            {rhythms.data.filter(isActive).map((r) => (
              <RhythmTile key={r.id} rhythm={r} today={today} />
            ))}
            <li>
              <Link to="/new" className="new-tile">
                <Icon name="plus" strokeWidth={2} />
                New rhythm
              </Link>
            </li>
          </ul>
        )}
      </main>
      <div style={{ padding: "8px 16px 28px" }}>
        <button type="button" className="btn" onClick={() => void signOut()}>
          Sign out
        </button>
      </div>
    </div>
  );
}

function isActive(r: Rhythm) {
  return r.state !== RhythmState.ENDED;
}

function RhythmTile({ rhythm, today }: { rhythm: Rhythm; today: Date }) {
  const shared = rhythm.kind === RhythmKind.SHARED;
  return (
    <li className={`tile${shared ? " tile-wide" : ""}`}>
      <div className="tile-head">
        <Icon name={rhythm.icon} size={18} strokeWidth={1.9} />
        <h3 className="tile-name">{rhythm.name}</h3>
      </div>
      <Squares today={today} />
      <p className="small muted" style={{ fontSize: 12 }}>
        {describeTempo(rhythm.tempo)}
      </p>
    </li>
  );
}

/**
 * Squares draws the last five ISO weeks, Monday first. Today sits in its
 * weekday column of the last row; later days that week stay blank.
 */
function Squares({ today }: { today: Date }) {
  const todayIndex = (today.getDay() + 6) % 7; // Monday = 0
  const cells = Array.from({ length: 35 }, (_, i) => {
    const lastRow = i >= 28;
    const col = i % 7;
    if (lastRow && col === todayIndex) return "today";
    if (lastRow && col > todayIndex) return "future";
    return "past";
  });
  return (
    <div className="squares" role="group" aria-label="Last 5 weeks">
      {cells.map((kind, i) =>
        kind === "today" ? (
          <span key={i} className="square square-today" role="img" aria-label="Today, no step yet" />
        ) : (
          <span key={i} aria-hidden="true" className={`square${kind === "future" ? " square-empty" : ""}`} />
        ),
      )}
    </div>
  );
}
