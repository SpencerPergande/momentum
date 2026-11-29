import { useState } from "react";
import { Icon } from "../components/Icon";
import { navigate } from "../router";
import { templateHints, templates, type TemplateId } from "../rhythms/templates";

/** PickFirst is Pick your first rhythm (workflow 1). */
export function PickFirst() {
  const [pick, setPick] = useState<TemplateId>("running");
  const chosen = templates.find((t) => t.id === pick) ?? templates[0]!;
  const cta = chosen.id === "custom" ? "Name your rhythm" : `Build my ${chosen.label.toLowerCase()} rhythm`;
  return (
    <div className="screen">
      <main className="screen-main">
        <div className="stack">
          <p className="small" style={{ color: "var(--accent)", fontWeight: 600, fontSize: 15 }}>
            Signed in
          </p>
          <h1 className="title">What is hard to start?</h1>
          <p className="lead">
            Pick one to begin. We will set a small step together, one that still fits on a bad day.
          </p>
        </div>
        <fieldset>
          <legend className="visually-hidden">First rhythm</legend>
          <div className="idea-grid">
            {templates.map((t) => (
              <label key={t.id} className="idea">
                <input
                  type="radio"
                  name="first-rhythm"
                  value={t.id}
                  checked={pick === t.id}
                  onChange={() => setPick(t.id)}
                />
                <Icon name={t.icon} size={24} />
                <span className="idea-title">{t.label}</span>
                <span className="idea-hint">{templateHints[t.id]}</span>
              </label>
            ))}
          </div>
        </fieldset>
      </main>
      <div className="screen-footer">
        <button type="button" className="btn btn-primary" onClick={() => navigate(`/new?t=${chosen.id}&first=1`)}>
          {cta}
        </button>
      </div>
    </div>
  );
}
