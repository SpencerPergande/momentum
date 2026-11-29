import { useId } from "react";
import { Icon } from "../components/Icon";
import type { DayOfWeek } from "../gen/google/type/dayofweek_pb";
import {
  bounds,
  formatAmount,
  sizeNames,
  stepDown,
  stepUp,
  weekdays,
  type DraftErrors,
  type RestChoice,
  type TempoDraft,
} from "../rhythms/tempo";

const sizeHints = ["A short day still counts", "The everyday step", "A big day"];
const swatches = ["lv1", "lv2", "lv3"];

export interface Nudge {
  off: boolean;
  /** "HH:MM", 24-hour, from <input type="time">. */
  time: string;
}

interface Props {
  draft: TempoDraft;
  onChange: (d: TempoDraft) => void;
  nudge: Nudge;
  onNudgeChange: (n: Nudge) => void;
  errors: DraftErrors;
}

/** TempoForm holds every field of Set the tempo (workflow 2). */
export function TempoForm({ draft, onChange, nudge, onNudgeChange, errors }: Props) {
  const ids = {
    name: useId(),
    nameErr: useId(),
    step: useId(),
    stepHint: useId(),
    stepErr: useId(),
    unit: useId(),
    unitHint: useId(),
    sizesErr: useId(),
    restErr: useId(),
    picksErr: useId(),
    time: useId(),
    nudgeHint: useId(),
  };
  const set = <K extends keyof TempoDraft>(key: K, value: TempoDraft[K]) => onChange({ ...draft, [key]: value });
  const hasUnit = draft.unit.trim() !== "";

  const setSize = (i: number, v: number) => {
    const sizes = [...draft.sizes] as TempoDraft["sizes"];
    sizes[i] = v;
    set("sizes", sizes);
  };

  const toggleWeekday = (day: DayOfWeek, on: boolean) =>
    set("restWeekdays", on ? [...draft.restWeekdays, day] : draft.restWeekdays.filter((d) => d !== day));

  const restChoices: { id: RestChoice; label: string; hint: string }[] = [
    { id: "none", label: "None", hint: "Every day is a step day." },
    { id: "up1", label: "Up to 1 a week", hint: "Taken when needed. Momentum holds steady that day." },
    { id: "up2", label: "Up to 2 a week", hint: "Taken when needed. Momentum holds steady that day." },
    { id: "scheduled", label: "Scheduled weekdays", hint: "The same days every week, with no tap, for example every Sunday." },
  ];

  const picks = [...draft.picks, "", "", "", "", ""].slice(0, 5);

  return (
    <>
      <div className="stack" style={{ gap: 6 }}>
        <label className="field" htmlFor={ids.name}>
          Name
        </label>
        <input
          id={ids.name}
          className="input"
          value={draft.name}
          maxLength={40}
          autoComplete="off"
          placeholder="Stretching"
          onChange={(e) => set("name", e.target.value)}
          aria-invalid={errors.name ? true : undefined}
          aria-describedby={errors.name ? ids.nameErr : undefined}
        />
        {errors.name && (
          <p id={ids.nameErr} className="error">
            {errors.name}
          </p>
        )}
      </div>

      <div className="stack" style={{ gap: 6 }}>
        <label className="field" htmlFor={ids.step}>
          Small step
        </label>
        <input
          id={ids.step}
          className="input"
          value={draft.smallStep}
          maxLength={80}
          autoComplete="off"
          placeholder="Five minutes"
          onChange={(e) => set("smallStep", e.target.value)}
          aria-invalid={errors.smallStep ? true : undefined}
          aria-describedby={errors.smallStep ? `${ids.stepHint} ${ids.stepErr}` : ids.stepHint}
        />
        <p id={ids.stepHint} className="small muted">
          The least amount that still counts on a bad day.
        </p>
        {errors.smallStep && (
          <p id={ids.stepErr} className="error">
            {errors.smallStep}
          </p>
        )}
      </div>

      <div className="stack" style={{ gap: 6 }}>
        <label className="field" htmlFor={ids.unit}>
          Unit <span style={{ fontWeight: 400 }}>(optional)</span>
        </label>
        <input
          id={ids.unit}
          className="input"
          value={draft.unit}
          maxLength={20}
          autoComplete="off"
          placeholder="minutes"
          onChange={(e) => set("unit", e.target.value)}
          aria-describedby={ids.unitHint}
          aria-invalid={errors.unit ? true : undefined}
        />
        <p id={ids.unitHint} className="small muted">
          {errors.unit ? (
            <span className="error">{errors.unit}</span>
          ) : (
            "Miles, minutes, pages. Leave it empty and Light, Steady and Strong are words only."
          )}
        </p>
      </div>

      <section aria-labelledby="sizes-h" className="stack">
        <h2 id="sizes-h" className="section-label">
          Step sizes
        </h2>
        <ul className="card-list" aria-describedby={errors.sizes ? ids.sizesErr : undefined}>
          {sizeNames.map((label, i) => {
            const v = draft.sizes[i] ?? 0;
            const { canDown, canUp } = bounds(draft.sizes, i, draft.increment);
            return (
              <li key={label} className="size-row">
                <span className={`swatch ${swatches[i]}`} aria-hidden="true" />
                <span className="size-text">
                  <span className="size-name">{label}</span>
                  <span className="small muted">
                    {hasUnit && i === 1 ? "The small step" : sizeHints[i]}
                  </span>
                </span>
                {hasUnit && (
                  <span role="group" aria-label={label} className="stepper">
                    <button
                      type="button"
                      className="icon-btn"
                      aria-label={`Decrease ${label}`}
                      disabled={!canDown}
                      onClick={() => setSize(i, stepDown(v, draft.increment))}
                    >
                      <Icon name="minus" size={16} strokeWidth={2.4} />
                    </button>
                    <output aria-live="polite" aria-label={`${label} amount`}>
                      {formatAmount(v)}
                      {i === 2 ? "+" : ""}
                    </output>
                    <button
                      type="button"
                      className="icon-btn"
                      aria-label={`Increase ${label}`}
                      disabled={!canUp}
                      onClick={() => setSize(i, stepUp(v, draft.increment))}
                    >
                      <Icon name="plus" size={16} strokeWidth={2.4} />
                    </button>
                  </span>
                )}
              </li>
            );
          })}
        </ul>
        {hasUnit && (
          <p className="small muted">
            In {draft.unit.trim()}. Each size stays larger than the one before it.
          </p>
        )}
        {errors.sizes && (
          <p id={ids.sizesErr} className="error">
            {errors.sizes}
          </p>
        )}
      </section>

      <fieldset aria-describedby={errors.rest ? ids.restErr : undefined}>
        <legend>Rest days</legend>
        <div className="stack">
          {restChoices.map((c) => (
            <div key={c.id} className="stack" style={{ gap: 0 }}>
              <label className="choice">
                <input
                  type="radio"
                  name="rest-days"
                  value={c.id}
                  checked={draft.rest === c.id}
                  onChange={() => set("rest", c.id)}
                />
                <span className="choice-text">
                  <span className="choice-title">{c.label}</span>
                  <span className="choice-hint">{c.hint}</span>
                </span>
              </label>
              {c.id === "scheduled" && draft.rest === "scheduled" && (
                <fieldset>
                  <legend className="visually-hidden">Rest weekdays</legend>
                  <div className="weekday-row">
                    {weekdays.map((w) => (
                      <label key={w.day} className="weekday">
                        <input
                          type="checkbox"
                          aria-label={w.long}
                          checked={draft.restWeekdays.includes(w.day)}
                          onChange={(e) => toggleWeekday(w.day, e.target.checked)}
                        />
                        <span aria-hidden="true">{w.short}</span>
                      </label>
                    ))}
                  </div>
                </fieldset>
              )}
            </div>
          ))}
        </div>
        {errors.rest && (
          <p id={ids.restErr} className="error" style={{ marginTop: 8 }}>
            {errors.rest}
          </p>
        )}
      </fieldset>

      <fieldset aria-describedby={errors.picks ? ids.picksErr : undefined}>
        <legend>Picks</legend>
        <p className="small muted" style={{ marginBottom: 8 }}>
          Five short labels to tap after a step, like “Hills” or “Kitchen”.
        </p>
        <div className="stack">
          {picks.map((p, i) => (
            <input
              key={i}
              className="input"
              aria-label={`Pick ${i + 1}`}
              value={p}
              maxLength={24}
              autoComplete="off"
              onChange={(e) => {
                const next = [...picks];
                next[i] = e.target.value;
                set("picks", next);
              }}
            />
          ))}
        </div>
        {errors.picks && (
          <p id={ids.picksErr} className="error" style={{ marginTop: 8 }}>
            {errors.picks}
          </p>
        )}
      </fieldset>

      <fieldset>
        <legend>Daily nudge</legend>
        <div className="card-list">
          <label className="switch-row">
            No nudge
            <input
              type="checkbox"
              // Native switch where the browser supports it (Safari 17.4+).
              {...{ switch: "" }}
              checked={nudge.off}
              onChange={(e) => onNudgeChange({ ...nudge, off: e.target.checked })}
            />
          </label>
          <div className="switch-row" style={{ borderTop: "1px solid var(--line)" }}>
            <label htmlFor={ids.time}>Nudge time</label>
            <input
              id={ids.time}
              type="time"
              className="input"
              style={{ width: "auto", minWidth: 128 }}
              value={nudge.time}
              disabled={nudge.off}
              aria-describedby={ids.nudgeHint}
              onChange={(e) => onNudgeChange({ ...nudge, time: e.target.value })}
            />
          </div>
        </div>
        <p id={ids.nudgeHint} className="small muted" style={{ marginTop: 8 }}>
          One nudge a day, only if no step is in yet. On iPhone, nudges arrive after Momentum is added to the Home
          Screen.
        </p>
      </fieldset>
    </>
  );
}
