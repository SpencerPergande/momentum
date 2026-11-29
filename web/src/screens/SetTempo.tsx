import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { friendlyError, requestId, useClient } from "../api/clients";
import { Icon } from "../components/Icon";
import { NotifyService } from "../gen/momentum/notify/v1/notify_service_pb";
import { RhythmKind } from "../gen/momentum/rhythm/v1/rhythm_pb";
import { RhythmService } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { navigate } from "../router";
import { draftFrom, toTempo, validate, type DraftErrors, type TempoDraft } from "../rhythms/tempo";
import { findTemplate, templates } from "../rhythms/templates";
import { rhythmsKey } from "./Home";
import { TempoForm, type Nudge } from "./TempoForm";

/** SetTempo is Set the tempo (workflow 2): one screen, then Start this rhythm. */
export function SetTempo({ templateId, fromFirst }: { templateId: string | null; fromFirst: boolean }) {
  const template = findTemplate(templateId) ?? templates.find((t) => t.id === "custom")!;
  const [draft, setDraft] = useState<TempoDraft>(() => draftFrom(template));
  const [nudge, setNudge] = useState<Nudge>({ off: true, time: "19:00" });
  const [errors, setErrors] = useState<DraftErrors>({});
  const [nudgeNote, setNudgeNote] = useState("");
  const rhythms = useClient(RhythmService);
  const notify = useClient(NotifyService);
  const queryClient = useQueryClient();

  const create = useMutation({
    mutationFn: async (d: TempoDraft) => {
      const res = await rhythms.createRhythm({
        requestId: requestId(),
        name: d.name.trim(),
        icon: d.icon,
        kind: RhythmKind.PERSONAL,
        tempo: toTempo(d),
      });
      return res.rhythm;
    },
    onSuccess: async (rhythm) => {
      // Refetch even though the map is not on screen yet. A plain invalidate
      // only marks an unmounted query stale, and the map would then redirect
      // to /first on the old, empty list.
      await queryClient.invalidateQueries({ queryKey: rhythmsKey, refetchType: "all" });
      if (rhythm && !nudge.off && nudge.time) {
        const [h, m] = nudge.time.split(":").map(Number);
        try {
          await notify.setReminder({
            requestId: requestId(),
            rhythmId: rhythm.id,
            time: { hours: h ?? 19, minutes: m ?? 0 },
          });
        } catch {
          // The rhythm is built; a missing nudge must not block the map.
          setNudgeNote("The rhythm is ready, but the nudge did not save. Set it again from the rhythm later.");
          return;
        }
      }
      navigate("/");
    },
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const found = validate(draft);
    setErrors(found);
    if (Object.keys(found).length > 0 || create.isPending) return;
    create.mutate(draft);
  };

  const hasErrors = Object.keys(errors).length > 0;

  return (
    <form className="screen" onSubmit={submit} noValidate>
      <div className="topbar">
        <button
          type="button"
          className="btn-link"
          onClick={() => (fromFirst ? navigate("/first") : navigate("/"))}
        >
          <Icon name="back" strokeWidth={2.2} />
          Back
        </button>
      </div>
      <main className="screen-main" style={{ paddingTop: 4, gap: 22 }}>
        <div className="stack" style={{ gap: 6 }}>
          <h1 className="title">Set the tempo</h1>
          <p className="lead" style={{ fontSize: 15 }}>
            The tempo is the rhythm’s settings. Every one is filled in already, so we can start as it is and change
            it any time.
          </p>
        </div>
        <TempoForm
          draft={draft}
          onChange={setDraft}
          nudge={nudge}
          onNudgeChange={setNudge}
          errors={errors}
        />
      </main>
      <div className="screen-footer">
        {hasErrors && (
          <p role="alert" className="error">
            A few settings need a second look.
          </p>
        )}
        {create.isError && (
          <p role="alert" className="alert">
            {friendlyError(create.error)}
          </p>
        )}
        {nudgeNote ? (
          <>
            <p role="status" className="alert">
              {nudgeNote}
            </p>
            <button type="button" className="btn btn-primary" onClick={() => navigate("/")}>
              Go to the map
            </button>
          </>
        ) : (
          <button type="submit" className="btn btn-primary" disabled={create.isPending}>
            {create.isPending ? "Starting…" : "Start this rhythm"}
          </button>
        )}
      </div>
    </form>
  );
}
