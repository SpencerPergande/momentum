import { clone } from "@bufbuild/protobuf";
import { useRef, useState } from "react";
import { friendlyError, requestId, timeZone, useClient } from "../api/clients";
import { Ring, Sheet, Squares } from "../components/Map";
import { Icon } from "../components/Icon";
import { StartDifficulty, StepSize, type Step } from "../gen/momentum/step/v1/step_pb";
import { StepService } from "../gen/momentum/step/v1/step_service_pb";
import { RhythmKind, type Rhythm } from "../gen/momentum/rhythm/v1/rhythm_pb";
import { RhythmService } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { TempoSchema } from "../gen/momentum/rhythm/v1/tempo_pb";
import type { RhythmScore, StepPreview } from "../gen/momentum/momentum/v1/day_score_pb";
import { compareDays, longLabel, shortLabel, type Day } from "../map/dates";
import type { Message } from "../map/messages";
import { scoreIn, useRefresh, useRhythmDetail, useSettle } from "../map/queries";
import { cells, cellText, estimateGain, shiftTempo, shownGain, sizeOfAmount, todayOf, type Cell, type CellState } from "../map/score";
import { formatAmount } from "../rhythms/tempo";

export type SheetMode = "first" | "another" | "edit";

interface Props {
  rhythm: Rhythm;
  mode: SheetMode;
  step?: Step;
  /** The account's IANA zone, for the fallback "today". */
  zone?: string;
  onClose: () => void;
  /** steps_today on the map; the sheet waits for the detail to agree. */
  expectSteps?: number;
  /** The sheet is finished; message (if any) shows on the map. */
  onDone: (message: Message | null) => void;
}

const sizes = [
  { size: StepSize.LIGHT, name: "Light" },
  { size: StepSize.STEADY, name: "Steady" },
  { size: StepSize.STRONG, name: "Strong" },
] as const;

const starts = [
  { start: StartDifficulty.EASY, name: "Easy" },
  { start: StartDifficulty.OKAY, name: "Okay" },
  { start: StartDifficulty.HARD, name: "Hard" },
] as const;

const titles: Record<SheetMode, (r: Rhythm) => string> = {
  first: (r) => r.name,
  another: () => "Another step",
  edit: () => "Edit this step",
};

/** StepSheet is the Workflow 4 sheet, and its Another step and Edit forms. */
export function StepSheet(props: Props) {
  const { rhythm, mode, onClose } = props;
  const detail = useRhythmDetail(rhythm.id, props.expectSteps);
  const label = titles[mode](rhythm);
  const score = detail.data?.score;
  const preview = detail.data?.preview;

  return (
    <Sheet label={label} onClose={onClose}>
      {score && preview && detail.ready ? (
        <Loaded {...props} label={label} score={score} preview={preview} />
      ) : (
        <div className="sheet-body">
          <SheetHead rhythm={rhythm} label={label} onClose={onClose} />
          {detail.isError ? (
            <>
              <p role="alert" className="alert">
                {friendlyError(detail.error)}
              </p>
              <button type="button" className="btn" onClick={() => void detail.refetch()}>
                Try again
              </button>
            </>
          ) : (
            <p className="muted" aria-busy="true">
              Loading…
            </p>
          )}
        </div>
      )}
    </Sheet>
  );
}

function SheetHead({
  rhythm,
  label,
  onClose,
  score,
  today,
}: {
  rhythm: Rhythm;
  label: string;
  onClose: () => void;
  score?: RhythmScore;
  today?: Day;
}) {
  return (
    <header className="sheet-head">
      <Ring value={score?.momentum ?? 0} icon={rhythm.icon} />
      <div className="sheet-title">
        <p className="sheet-name">{label}</p>
        {score && today && (
          <p className="small muted">
            {label !== rhythm.name ? `${rhythm.name} · ` : ""}{shortLabel(today)} · Momentum{" "}
            <span role="group" aria-label="Current momentum">
              {Math.round(score.momentum)}
            </span>
          </p>
        )}
      </div>
      <button type="button" className="icon-btn" aria-label="Close" onClick={onClose}>
        <Icon name="close" size={20} />
      </button>
    </header>
  );
}

function Loaded(props: Props & { label: string; score: RhythmScore; preview: StepPreview }) {
  const { rhythm, mode, step, onClose, onDone, label, score, preview } = props;
  const zone = props.zone ?? timeZone();
  const today = todayOf(score, zone);
  const tempo = rhythm.tempo!;
  const hasUnit = tempo.unit !== "";
  const edit = mode === "edit";

  const stepApi = useClient(StepService);
  const rhythmApi = useClient(RhythmService);
  const refresh = useRefresh();
  const settle = useSettle();
  // What the day looked like before this sheet changed it. The detail and
  // the map refetch after a write, so headlines never read the live score.
  const [snap] = useState(score);
  const stepsBefore = snap.stepsToday;

  const [amountText, setAmountText] = useState(formatAmount(step?.amount ?? tempo.steadyAmount));
  const [chosen, setChosen] = useState<StepSize>(step?.chosenSize || StepSize.STEADY);
  const [start, setStart] = useState<StartDifficulty>(step?.start ?? StartDifficulty.UNSPECIFIED);
  const [picks, setPicks] = useState<string[]>(step?.picks ?? []);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [bump, setBump] = useState<BumpData | null>(null);
  // One key per sheet: a retry after a failure is the same step.
  const takeId = useRef(requestId());
  const saveId = useRef(requestId());

  const amount = Number(amountText);
  const amountOk = !hasUnit || (Number.isFinite(amount) && amount > 0 && amount <= 100000);
  // An edit keeps the size the server graded the step with until the amount changes.
  const countSize = step?.counts.find((c) => c.rhythmId === rhythm.id)?.size || step?.counts[0]?.size;
  const size = hasUnit ? (edit && countSize && amount === step?.amount ? countSize : sizeOfAmount(amount, tempo)) : chosen;

  const gainFor = (s: StepSize) =>
    shownGain(s === StepSize.LIGHT ? preview.lightGain : s === StepSize.STRONG ? preview.strongGain : preview.steadyGain);
  const footerGain = shownGain(hasUnit ? estimateGain(preview, tempo, amount) : gainFor(size));

  const pickSize = (s: StepSize) => {
    if (!hasUnit) return setChosen(s);
    const v = s === StepSize.LIGHT ? tempo.lightAmount : s === StepSize.STRONG ? tempo.strongAmount : tempo.steadyAmount;
    setAmountText(formatAmount(v));
  };
  const nudge = (up: boolean) => {
    const v = Number.isFinite(amount) && amount > 0 ? amount : tempo.steadyAmount;
    const next = up ? v + 1 : Math.max(1, v - 1);
    setAmountText(formatAmount(Math.round(next * 100) / 100));
  };
  const sizeBody = () =>
    hasUnit
      ? ({ case: "amount", value: amount } as const)
      : ({ case: "chosenSize", value: chosen } as const);

  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await fn();
    } catch (e) {
      setError(friendlyError(e));
    } finally {
      setBusy(false);
    }
  }

  const take = () =>
    run(async () => {
      const res = await stepApi.takeStep({
        requestId: takeId.current,
        rhythmId: rhythm.id,
        localDate: today,
        size: sizeBody(),
        start,
        picks,
      });
      const taken = res.step;
      if (!taken) throw new Error("no step in the response");
      const count = taken.counts.find((c) => c.rhythmId === rhythm.id) ?? taken.counts[0];
      void refresh().then(() => settle((m) => (scoreIn(m, rhythm.id)?.stepsToday ?? 0) > stepsBefore));
      setBump({
        step: taken,
        gain: shownGain(count?.momentumGain ?? footerGain),
        momentum: Math.min(100, Math.max(0, snap.momentum - snap.todayGain + (count?.momentumGain ?? 0))),
        size: count?.size || size,
        start,
      });
    });

  const save = () =>
    run(async () => {
      await stepApi.updateStep({ requestId: saveId.current, stepId: step!.id, size: sizeBody(), start, picks });
      void refresh().then(() =>
        settle((m) => {
          const s = scoreIn(m, rhythm.id);
          return !!s && (s.todayGain !== snap.todayGain || s.momentum !== snap.momentum);
        }),
      );
      onDone({ text: "Changes saved." });
    });

  const remove = () =>
    run(async () => {
      await stepApi.removeStep({ requestId: requestId(), stepId: step!.id });
      void refresh().then(() => settle((m) => (scoreIn(m, rhythm.id)?.stepsToday ?? 0) < stepsBefore));
      onDone({ text: "Step removed." });
    });

  const restDay = () =>
    run(async () => {
      await stepApi.takeRestDay({ requestId: requestId(), rhythmId: rhythm.id, localDate: today });
      void refresh().then(() => settle((m) => scoreIn(m, rhythm.id)?.restDayToday === true));
      onDone({
        text: `Rest day saved. ${rhythm.name} momentum held.`,
        undo: async () => {
          await stepApi.cancelRestDay({ requestId: requestId(), rhythmId: rhythm.id, localDate: today });
          await refresh();
          void settle((m) => scoreIn(m, rhythm.id)?.restDayToday !== true);
        },
      });
    });

  async function finishBump(b: BumpData, tomorrow: "keep" | "bigger" | "smaller") {
    await run(async () => {
      const shift = tomorrow === "keep" ? null : shiftTempo(tempo, tomorrow);
      if (shift) {
        const next = clone(TempoSchema, tempo);
        next.lightAmount = shift.light;
        next.steadyAmount = shift.steady;
        next.strongAmount = shift.strong;
        next.smallStepText = shift.text;
        await rhythmApi.updateTempo({ requestId: requestId(), rhythmId: rhythm.id, name: rhythm.name, icon: rhythm.icon, tempo: next });
      }
      void refresh();
      onDone({
        text: `Step taken · ${rhythm.name} +${b.gain} momentum`,
        undo: async () => {
          await stepApi.removeStep({ requestId: requestId(), stepId: b.step.id });
          await refresh();
          void settle((m) => (scoreIn(m, rhythm.id)?.stepsToday ?? 0) <= stepsBefore);
        },
      });
    });
  }

  if (bump) {
    return (
      <Bump
        rhythm={rhythm}
        before={snap}
        today={today}
        data={bump}
        busy={busy}
        error={error}
        onDone={(t) => void finishBump(bump, t)}
      />
    );
  }

  const showRest = mode === "first" && score.restDaysLeftThisWeek > 0 && !score.restDayToday && score.stepsToday === 0;
  const unit = tempo.unit;
  const ratio = tempo.steadyAmount > 0 && amountOk ? Math.round((amount / tempo.steadyAmount) * 10) / 10 : 0;

  return (
    <>
      <div className="sheet-body">
        <SheetHead rhythm={rhythm} label={label} onClose={onClose} score={score} today={today} />

        {mode === "first" && score.daysOff >= 2 && score.stepsToday === 0 && (
          <p className="note-off">{score.daysOff} days off. Any amount today starts your chain again.</p>
        )}
        {mode === "another" && <p className="note">Step {score.stepsToday + 1} today. Extra steps add a smaller boost.</p>}

        <fieldset className="stack">
          <legend id="size-legend">How far did you get?</legend>
          <div role="radiogroup" aria-labelledby="size-legend" className="stack" style={{ gap: 8 }}>
            {sizes.map(({ size: s, name }) => (
              <label key={name} className="choice">
                <input type="radio" name="size" checked={size === s} onChange={() => pickSize(s)} />
                <span className="choice-text">
                  <span className="choice-title">
                    {name}
                    {!edit && (
                      <>
                        {" "}
                        <span className="gain">+{gainFor(s)} momentum</span>
                      </>
                    )}
                  </span>
                </span>
              </label>
            ))}
          </div>
          <p className="small muted">Your small step: {tempo.smallStepText}</p>
        </fieldset>

        {hasUnit && (
          <div className="counter">
            <button type="button" className="icon-btn" aria-label="Less" disabled={!(amount > 1)} onClick={() => nudge(false)}>
              <Icon name="minus" size={20} strokeWidth={2.2} />
            </button>
            <input
              className="input counter-input"
              type="number"
              inputMode="decimal"
              min="0"
              step="any"
              aria-label={`Amount in ${unit}`}
              aria-invalid={!amountOk}
              value={amountText}
              onChange={(e) => setAmountText(e.target.value)}
            />
            <button type="button" className="icon-btn" aria-label="More" onClick={() => nudge(true)}>
              <Icon name="plus" size={20} strokeWidth={2.2} />
            </button>
            <p className="small muted counter-note">
              {amountOk ? `${formatAmount(amount)} ${unit} · ${formatAmount(ratio)}× your small step` : `Enter an amount in ${unit}.`}
            </p>
          </div>
        )}

        <fieldset className="stack">
          <legend id="start-legend">How hard was it to start?</legend>
          <div role="radiogroup" aria-labelledby="start-legend" className="row-choices">
            {starts.map(({ start: s, name }) => (
              <label key={name} className="choice choice-compact">
                <input type="radio" name="start" checked={start === s} onChange={() => setStart(s)} />
                <span className="choice-title">{name}</span>
              </label>
            ))}
          </div>
        </fieldset>

        {tempo.picks.length > 0 && (
          <fieldset className="stack">
            <legend id="picks-legend">What was it?</legend>
            <div className="row-choices wrap">
              {tempo.picks.map((p) => (
                <label key={p} className="choice choice-compact">
                  <input
                    type="checkbox"
                    checked={picks.includes(p)}
                    onChange={(e) => setPicks(e.target.checked ? [...picks, p] : picks.filter((x) => x !== p))}
                  />
                  <span className="choice-title">{p}</span>
                </label>
              ))}
            </div>
          </fieldset>
        )}

        {error && (
          <p role="alert" className="alert">
            {error}
          </p>
        )}
      </div>

      <footer className="sheet-footer">
        {edit ? (
          <>
            <button type="button" className="btn btn-primary" disabled={busy || !amountOk} onClick={() => void save()}>
              Save changes
            </button>
            <button type="button" className="btn btn-danger" disabled={busy} onClick={() => void remove()}>
              Remove this step
            </button>
          </>
        ) : (
          <>
            <button type="button" className="btn btn-primary" disabled={busy || !amountOk} onClick={() => void take()}>
              Take a step · +{footerGain} momentum
            </button>
            {showRest && (
              <button type="button" className="btn-link center" disabled={busy} onClick={() => void restDay()}>
                Take a planned rest day instead
              </button>
            )}
          </>
        )}
      </footer>
    </>
  );
}

interface BumpData {
  step: Step;
  gain: number;
  momentum: number;
  size: StepSize;
  start: StartDifficulty;
}

const rank: Record<CellState, number> = { none: 0, today: 0, future: 0, rest: 0, light: 1, steady: 2, strong: 3 };

/** Bump is the momentum bump: the new score, a headline and this week. */
function Bump({
  rhythm,
  before,
  today,
  data,
  busy,
  error,
  onDone,
}: {
  rhythm: Rhythm;
  before: RhythmScore;
  today: Day;
  data: BumpData;
  busy: boolean;
  error: string;
  onDone: (tomorrow: "keep" | "bigger" | "smaller") => void;
}) {
  const tempo = rhythm.tempo!;
  // Bigger after Easy, smaller after Okay or Hard. A skipped question offers no change.
  const offered =
    rhythm.kind === RhythmKind.PERSONAL && tempo.unit !== "" && data.start !== StartDifficulty.UNSPECIFIED;
  const dir = data.start === StartDifficulty.EASY ? "bigger" : "smaller";
  const shift = offered ? shiftTempo(tempo, dir) : null;
  const [choice, setChoice] = useState<"keep" | "shift">("keep");

  let headline: string;
  let line = "Small steps every day add up. You did today's.";
  if (before.stepsToday >= 1) headline = `Step ${before.stepsToday + 1} today. Extra fuel.`;
  else if (before.daysOff >= 2) {
    headline = `${rhythm.name} is moving again`;
    line = "Day one of a new streak. Day one is the hardest one, and it is done.";
  } else headline = `Day ${before.streak + 1}. Keep rolling.`;

  const newState: CellState = data.size === StepSize.LIGHT ? "light" : data.size === StepSize.STRONG ? "strong" : "steady";
  const week: Cell[] = cells(before, today, "This week").map((c) => {
    if (compareDays(c.day, today) !== 0) return c;
    const state = rank[newState] > rank[c.state] ? newState : c.state;
    return { ...c, state, label: `${longLabel(c.day)}: ${cellText[state]}` };
  });

  return (
    <>
      <div className="sheet-body bump">
        <div className="bump-score">
          <Ring value={data.momentum} icon={rhythm.icon} size={96} />
          <span className="bump-number" role="group" aria-label="Momentum">
            {Math.round(data.momentum)}
          </span>
          <p className="gain-big">+{data.gain} momentum</p>
        </div>
        <h2 className="bump-headline">{headline}</h2>
        <p className="muted center">{line}</p>
        <Squares cells={week} range="This week" />

        {offered && (
          <fieldset className="stack">
            <legend id="tomorrow-legend">Tomorrow's small step</legend>
            <div role="radiogroup" aria-labelledby="tomorrow-legend" className="stack" style={{ gap: 8 }}>
              <label className="choice">
                <input type="radio" name="tomorrow" checked={choice === "keep"} onChange={() => setChoice("keep")} />
                <span className="choice-text">
                  <span className="choice-title">Keep today's step: {tempo.smallStepText}</span>
                </span>
              </label>
              <label className="choice">
                <input
                  type="radio"
                  name="tomorrow"
                  disabled={!shift}
                  checked={choice === "shift"}
                  onChange={() => setChoice("shift")}
                />
                <span className="choice-text">
                  <span className="choice-title">
                    {dir === "bigger" ? "Bigger step" : "Smaller step"}: {shift ? shift.text : "not possible, this is already your smallest"}
                  </span>
                </span>
              </label>
            </div>
          </fieldset>
        )}
        {error && (
          <p role="alert" className="alert">
            {error}
          </p>
        )}
      </div>
      <footer className="sheet-footer">
        <button type="button" className="btn btn-primary" disabled={busy} onClick={() => onDone(choice === "shift" ? dir : "keep")}>
          Done
        </button>
      </footer>
    </>
  );
}
