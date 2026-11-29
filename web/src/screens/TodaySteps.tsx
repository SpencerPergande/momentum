import { friendlyError } from "../api/clients";
import { Icon } from "../components/Icon";
import { Ring, Sheet } from "../components/Map";
import type { Rhythm } from "../gen/momentum/rhythm/v1/rhythm_pb";
import { StartDifficulty, type Step } from "../gen/momentum/step/v1/step_pb";
import type { Day } from "../map/dates";
import { useRhythmDetail, useTodaySteps } from "../map/queries";
import { shownGain, sizeName } from "../map/score";
import { formatAmount } from "../rhythms/tempo";

const startName: Record<number, string> = {
  [StartDifficulty.EASY]: "Easy",
  [StartDifficulty.OKAY]: "Okay",
  [StartDifficulty.HARD]: "Hard",
};

/** TodaySteps is Workflow 5: every step in a rhythm today. */
export function TodaySteps({
  rhythm,
  today,
  zone,
  expectSteps,
  onClose,
  onAdd,
  onEdit,
}: {
  rhythm: Rhythm;
  today: Day;
  zone: string;
  expectSteps?: number;
  onClose: () => void;
  onAdd: () => void;
  onEdit: (step: Step) => void;
}) {
  const detail = useRhythmDetail(rhythm.id, expectSteps);
  const steps = useTodaySteps(rhythm.id, today);
  const score = detail.data?.score;
  const unit = rhythm.tempo?.unit ?? "";
  const failed = detail.isError || steps.isError;

  const time = (s: Step) =>
    s.takenAt
      ? new Date(Number(s.takenAt.seconds) * 1000 + Math.round(s.takenAt.nanos / 1e6)).toLocaleTimeString("en-US", {
          hour: "numeric",
          minute: "2-digit",
          timeZone: zone,
        })
      : "";

  return (
    <Sheet label={`${rhythm.name} today`} onClose={onClose}>
      <div className="sheet-body">
        <header className="sheet-head">
          <Ring value={score?.momentum ?? 0} icon={rhythm.icon} />
          <div className="sheet-title">
            <p className="sheet-name">{rhythm.name} today</p>
          </div>
          <button type="button" className="icon-btn" aria-label="Close" onClick={onClose}>
            <Icon name="close" size={20} />
          </button>
        </header>

        {score && detail.ready && score.stepsToday > 0 && (
          <div className="summary">
            <span>{sizeName(score.largestSizeToday)} step today</span>
            <span className="gain">+{shownGain(score.todayGain)} momentum</span>
          </div>
        )}

        {failed && (
          <p role="alert" className="alert">
            {friendlyError(detail.error ?? steps.error)}
          </p>
        )}
        {steps.isPending && !failed && (
          <p className="muted" aria-busy="true">
            Loading…
          </p>
        )}
        {steps.data && (
          <ul className="step-list" role="list" aria-label="Steps today">
            {steps.data.steps.map((s) => {
              const count = s.counts.find((c) => c.rhythmId === rhythm.id) ?? s.counts[0];
              const size = count?.size || s.chosenSize;
              return (
                <li key={s.id} className="step-card">
                  <div className="step-card-main">
                    <p className="step-title">
                      {sizeName(size)} step
                      {s.amount !== undefined && unit ? ` · ${formatAmount(s.amount)} ${unit}` : ""}
                    </p>
                    <p className="small muted">
                      {[time(s), startName[s.start] ? `Start: ${startName[s.start]}` : ""].filter(Boolean).join(" · ")}
                    </p>
                    {s.picks.length > 0 && <p className="small">{s.picks.join(", ")}</p>}
                  </div>
                  <button type="button" className="btn-link" onClick={() => onEdit(s)}>
                    Edit
                  </button>
                </li>
              );
            })}
          </ul>
        )}
      </div>
      <footer className="sheet-footer">
        <button type="button" className="btn btn-primary" disabled={!score || !detail.ready} onClick={onAdd}>
          Add another step
        </button>
      </footer>
    </Sheet>
  );
}
