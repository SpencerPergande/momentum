import { create } from "@bufbuild/protobuf";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { friendlyError, timeZone, useClient } from "../api/clients";
import { Icon } from "../components/Icon";
import { Nav, Ring, Squares } from "../components/Map";
import type { User } from "../gen/momentum/identity/v1/user_pb";
import { RhythmScoreSchema, type RhythmScore } from "../gen/momentum/momentum/v1/day_score_pb";
import { RhythmKind, RhythmState, type Rhythm } from "../gen/momentum/rhythm/v1/rhythm_pb";
import { RhythmService } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import type { Step } from "../gen/momentum/step/v1/step_pb";
import { shortLabel } from "../map/dates";
import type { Message } from "../map/messages";
import { useMomentumMap } from "../map/queries";
import { cells, statusOf, todayOf, type Range } from "../map/score";
import { Link, Redirect } from "../router";
import { StepSheet, type SheetMode } from "./StepSheet";
import { TodaySteps } from "./TodaySteps";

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

const isActive = (r: Rhythm) => r.state !== RhythmState.ENDED;

type Ui =
  | null
  | { kind: "sheet"; rhythmId: string; mode: SheetMode; step?: Step }
  | { kind: "today"; rhythmId: string };

/** Home is the Momentum Map (Workflow 3), with the sheets that open on it. */
export function Home({ user }: { user: User }) {
  const rhythms = useRhythms();
  const map = useMomentumMap();
  const [range, setRange] = useState<Range>("5 weeks");
  const [ui, setUi] = useState<Ui>(null);
  const [message, setMessage] = useState<Message | null>(null);
  const [messageError, setMessageError] = useState("");
  const zone = user.timezone || timeZone();

  const scores = useMemo(() => {
    const m = new Map<string, RhythmScore>();
    for (const t of map.data?.tiles ?? []) if (t.score) m.set(t.score.rhythmId, t.score);
    return m;
  }, [map.data]);

  // Only a fresh empty list sends the person to /first. Old cached data can
  // be empty from before a rhythm was built.
  if (rhythms.data && !rhythms.isFetching && rhythms.data.filter(isActive).length === 0) return <Redirect to="/first" />;

  const active = (rhythms.data ?? []).filter(isActive);
  // Shared rhythms come first, then personal ones, each in list order.
  const ordered = [
    ...active.filter((r) => r.kind === RhythmKind.SHARED),
    ...active.filter((r) => r.kind !== RhythmKind.SHARED),
  ];
  const scoreOf = (r: Rhythm) => scores.get(r.id) ?? create(RhythmScoreSchema, { rhythmId: r.id });
  const headDay = todayOf(map.data?.tiles[0]?.score, zone);
  const overall = Math.round(map.data?.overallMomentum ?? 0);

  const uiRhythm = ui ? active.find((r) => r.id === ui.rhythmId) : undefined;

  const finish = (m: Message | null) => {
    setUi(null);
    setMessageError("");
    setMessage(m);
  };

  const undo = async () => {
    if (!message?.undo) return;
    try {
      await message.undo();
      setMessage(null);
      setMessageError("");
    } catch (e) {
      setMessageError(friendlyError(e));
    }
  };

  const open = (r: Rhythm) => {
    const status = statusOf(scoreOf(r));
    setUi(status.button === "see" ? { kind: "today", rhythmId: r.id } : { kind: "sheet", rhythmId: r.id, mode: "first" });
  };

  return (
    <div className="screen">
      <div className="screen-inner" inert={ui !== null}>
        <main className="screen-main" style={{ gap: 18 }}>
          <header className="stack" style={{ gap: 6 }}>
            <div className="map-header">
              <h1 className="title">Momentum</h1>
              <span className="small muted">{shortLabel(headDay)}</span>
            </div>
            <p className="overall">
              <span className="overall-number" role="group" aria-label="Overall momentum">
                {overall}
              </span>
              <span className="small muted">overall</span>
            </p>
            <Switch range={range} onChange={setRange} />
          </header>

          {(rhythms.isPending || map.isPending) && !rhythms.isError && <p className="muted">Loading rhythms…</p>}
          {rhythms.isError && (
            <p role="alert" className="alert">
              {friendlyError(rhythms.error)}
            </p>
          )}
          {map.isError && (
            <p role="alert" className="alert">
              We could not load your scores. {friendlyError(map.error)}{" "}
              <button type="button" className="btn-link" onClick={() => void map.refetch()}>
                Try again
              </button>
            </p>
          )}
          {rhythms.data && !map.isPending && (
            <ul className="tile-grid" role="list">
              {ordered.map((r) => (
                <li key={r.id} className={r.kind === RhythmKind.SHARED ? "tile-wide" : undefined}>
                  <Tile rhythm={r} score={scoreOf(r)} zone={zone} range={range} onOpen={() => open(r)} />
                </li>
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
        <Nav current="momentum" />
      </div>

      <div className="messages" role="status">
        {message && (
          <div className="message">
            <p>{message.text}</p>
            {messageError && <p className="error">{messageError}</p>}
            <div className="message-actions">
              {message.undo && (
                <button type="button" className="btn-link" onClick={() => void undo()}>
                  Undo
                </button>
              )}
              <button type="button" className="btn-link" onClick={() => setMessage(null)}>
                Dismiss
              </button>
            </div>
          </div>
        )}
      </div>

      {ui?.kind === "today" && uiRhythm && (
        <TodaySteps
          rhythm={uiRhythm}
          today={todayOf(scoreOf(uiRhythm), zone)}
          zone={zone}
          expectSteps={scoreOf(uiRhythm).stepsToday}
          onClose={() => setUi(null)}
          onAdd={() => setUi({ kind: "sheet", rhythmId: uiRhythm.id, mode: "another" })}
          onEdit={(step) => setUi({ kind: "sheet", rhythmId: uiRhythm.id, mode: "edit", step })}
        />
      )}
      {ui?.kind === "sheet" && uiRhythm && (
        <StepSheet
          key={`${ui.mode}-${ui.step?.id ?? ""}`}
          rhythm={uiRhythm}
          mode={ui.mode}
          step={ui.step}
          zone={zone}
          expectSteps={scoreOf(uiRhythm).stepsToday}
          onClose={() => setUi(null)}
          onDone={finish}
        />
      )}
    </div>
  );
}

function Switch({ range, onChange }: { range: Range; onChange: (r: Range) => void }) {
  return (
    <div role="radiogroup" aria-label="Map range" className="segmented">
      {(["5 weeks", "This week"] as const).map((r) => (
        <label key={r} className="segment">
          <input type="radio" name="range" checked={range === r} onChange={() => onChange(r)} />
          <span>{r}</span>
        </label>
      ))}
    </div>
  );
}

function Tile({
  rhythm,
  score,
  zone,
  range,
  onOpen,
}: {
  rhythm: Rhythm;
  score: RhythmScore;
  zone: string;
  range: Range;
  onOpen: () => void;
}) {
  const status = statusOf(score);
  const today = todayOf(score, zone);
  const nameId = `tile-${rhythm.id}`;
  const button = {
    take: { label: `Take a step in ${rhythm.name}`, icon: "plus", cls: "" },
    see: { label: `See today's steps in ${rhythm.name}`, icon: "check", cls: " tile-btn-done" },
    rest: { label: `Rest day in ${rhythm.name}. Take a step instead`, icon: "moon", cls: "" },
  }[status.button];

  return (
    <article className="tile" aria-labelledby={nameId} data-state={status.off ? "off" : undefined}>
      <div className="tile-head">
        <Ring value={score.momentum} icon={rhythm.icon} size={36} />
        <h2 className="tile-name" id={nameId}>
          {rhythm.name}
        </h2>
        <span className="tile-momentum" role="group" aria-label="Momentum">
          {Math.round(score.momentum)}
        </span>
      </div>
      <Squares cells={cells(score, today, range)} range={range} />
      <div className="tile-foot">
        <p className="tile-status">{status.text}</p>
        <button type="button" className={`tile-btn${button.cls}`} aria-label={button.label} onClick={onOpen}>
          <Icon name={button.icon} size={22} strokeWidth={2.2} />
        </button>
      </div>
    </article>
  );
}
