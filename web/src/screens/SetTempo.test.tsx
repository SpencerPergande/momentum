import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { DayOfWeek } from "../gen/google/type/dayofweek_pb";
import { IdentityService } from "../gen/momentum/identity/v1/identity_service_pb";
import { NotifyService, type SetReminderRequest } from "../gen/momentum/notify/v1/notify_service_pb";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { RhythmKind, type RhythmSchema } from "../gen/momentum/rhythm/v1/rhythm_pb";
import { RhythmService, type CreateRhythmRequest } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { RestDayMode } from "../gen/momentum/rhythm/v1/tempo_pb";
import { priya, renderApp } from "../test/render";

function setup(path: string, opts: { notify?: boolean } = {}) {
  const created: CreateRhythmRequest[] = [];
  const reminders: SetReminderRequest[] = [];
  const stored: MessageInitShape<typeof RhythmSchema>[] = [];
  const utils = renderApp(path, (r) => {
    r.service(IdentityService, { getCurrentUser: () => ({ user: priya }) });
    r.service(RhythmService, {
      listRhythms: () => ({ rhythms: stored }),
      createRhythm: (req) => {
        created.push(req);
        const rhythm = { id: "2b1f6f0e-6c43-4c7a-9a0e-3a9d4b8f1c22", name: req.name, icon: req.icon, kind: req.kind, tempo: req.tempo };
        stored.push(rhythm);
        return { rhythm };
      },
    });
    if (opts.notify)
      r.service(NotifyService, {
        setReminder: (req) => {
          reminders.push(req);
          return {};
        },
      });
  });
  return { ...utils, created, reminders };
}

describe("Pick your first rhythm", () => {
  it("offers six rhythms and names the button after the pick", async () => {
    const { user } = setup("/first");
    const radios = await screen.findAllByRole("radio");
    expect(radios.map((r) => (r as HTMLInputElement).value)).toEqual([
      "prayer",
      "running",
      "chores",
      "reading",
      "journal",
      "custom",
    ]);
    expect(screen.getByRole("button", { name: "Build my running rhythm" })).toBeVisible();
    await user.click(screen.getByRole("radio", { name: /Reading/ }));
    expect(screen.getByRole("button", { name: "Build my reading rhythm" })).toBeVisible();
    await user.click(screen.getByRole("radio", { name: /Something else/ }));
    await user.click(screen.getByRole("button", { name: "Name your rhythm" }));
    expect(await screen.findByRole("heading", { name: "Set the tempo" })).toBeVisible();
    expect(screen.getByLabelText("Name")).toHaveValue("");
  });

  it("opens Set the tempo with the suggested tempo filled in", async () => {
    const { user } = setup("/first");
    await user.click(await screen.findByRole("radio", { name: /Prayer/ }));
    await user.click(screen.getByRole("button", { name: "Build my prayer rhythm" }));
    expect(await screen.findByLabelText("Name")).toHaveValue("Prayer");
    expect(screen.getByLabelText("Small step")).toHaveValue("2 minutes of quiet");
    expect(screen.getByLabelText(/Unit/)).toHaveValue("minutes");
    expect(within(screen.getByRole("group", { name: "Light" })).getByRole("status")).toHaveTextContent("1");
    expect(within(screen.getByRole("group", { name: "Steady" })).getByRole("status")).toHaveTextContent("2");
    expect(within(screen.getByRole("group", { name: "Strong" })).getByRole("status")).toHaveTextContent("5+");
    expect(screen.getByRole("radio", { name: /Up to 1/ })).toBeChecked();
    expect(screen.getByLabelText("Pick 1")).toHaveValue("Gratitude");
    expect(screen.getByLabelText("Pick 5")).toHaveValue("With family");
  });
});

describe("Set the tempo", () => {
  it("stops − and + at the neighbor's value", async () => {
    const { user } = setup("/new?t=running");
    const light = await screen.findByRole("group", { name: "Light" });
    const steady = screen.getByRole("group", { name: "Steady" });
    const lightOut = within(light).getByRole("status");
    expect(lightOut).toHaveTextContent("0.5");

    // 0.5 → 0.75; the next tap would reach Steady (1), so + stops.
    await user.click(within(light).getByRole("button", { name: /Increase/ }));
    expect(lightOut).toHaveTextContent("0.75");
    expect(within(light).getByRole("button", { name: /Increase/ })).toBeDisabled();

    // Down to 0.25; the next tap would reach 0, so − stops.
    await user.click(within(light).getByRole("button", { name: /Decrease/ }));
    await user.click(within(light).getByRole("button", { name: /Decrease/ }));
    expect(lightOut).toHaveTextContent("0.25");
    expect(within(light).getByRole("button", { name: /Decrease/ })).toBeDisabled();

    // Steady can drop until it meets Light.
    const steadyDown = within(steady).getByRole("button", { name: /Decrease/ });
    await user.click(steadyDown);
    await user.click(steadyDown);
    expect(within(steady).getByRole("status")).toHaveTextContent("0.5");
    expect(steadyDown).toBeDisabled();
  });

  it("starts a personal rhythm with the tempo as set and goes to the map", async () => {
    const { user, created } = setup("/new?t=running");
    const name = await screen.findByLabelText("Name");
    await user.clear(name);
    await user.type(name, "Morning run");
    const strong = screen.getByRole("group", { name: "Strong" });
    await user.click(within(strong).getByRole("button", { name: /Increase/ }));
    await user.click(screen.getByRole("radio", { name: /Scheduled/ }));
    // Sunday is suggested; add Saturday.
    expect(screen.getByRole("checkbox", { name: "Sunday" })).toBeChecked();
    await user.click(screen.getByRole("checkbox", { name: "Saturday" }));
    await user.clear(screen.getByLabelText("Pick 5"));
    await user.click(screen.getByRole("button", { name: "Start this rhythm" }));

    await screen.findByRole("heading", { name: "Morning run" });
    expect(window.location.pathname).toBe("/");
    expect(created).toHaveLength(1);
    const req = created[0]!;
    expect(req.kind).toBe(RhythmKind.PERSONAL);
    expect(req.icon).toBe("running");
    expect(req.name).toBe("Morning run");
    expect(req.tempo?.unit).toBe("miles");
    expect(req.tempo?.smallStepText).toBe("One mile");
    expect([req.tempo?.lightAmount, req.tempo?.steadyAmount, req.tempo?.strongAmount]).toEqual([0.5, 1, 3.25]);
    expect(req.tempo?.restDays?.mode).toBe(RestDayMode.SCHEDULED);
    expect(req.tempo?.restDays?.weekdays).toEqual([DayOfWeek.SATURDAY, DayOfWeek.SUNDAY]);
    expect(req.tempo?.picks).toEqual(["Hills", "Track", "Treadmill", "Trail"]);
    expect(screen.getByRole("listitem", { name: /Today, no step yet/ })).toBeInTheDocument();
  });

  it("sends Up to 2 a week and no amounts for a rhythm without a unit", async () => {
    const { user, created } = setup("/new?t=custom");
    await user.type(await screen.findByLabelText("Name"), "Stretching");
    await user.type(screen.getByLabelText("Small step"), "One stretch");
    expect(screen.queryByRole("group", { name: "Light" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("radio", { name: /Up to 2/ }));
    await user.click(screen.getByRole("button", { name: "Start this rhythm" }));
    await waitFor(() => expect(created).toHaveLength(1));
    const t = created[0]!.tempo!;
    expect(t.unit).toBe("");
    expect([t.lightAmount, t.steadyAmount, t.strongAmount]).toEqual([0, 0, 0]);
    expect(t.restDays?.mode).toBe(RestDayMode.UP_TO_PER_WEEK);
    expect(t.restDays?.perWeek).toBe(2);
    expect(t.picks).toEqual([]);
  });

  it("says what to fix and sends nothing", async () => {
    const { user, created } = setup("/new?t=custom");
    await user.click(await screen.findByRole("radio", { name: /Scheduled/ }));
    await user.click(screen.getByRole("checkbox", { name: "Sunday" }));
    await user.click(screen.getByRole("button", { name: "Start this rhythm" }));
    expect(await screen.findByText("Give the rhythm a name.")).toBeVisible();
    expect(screen.getByText(/Describe the small step/)).toBeVisible();
    expect(screen.getByText("Pick at least one rest weekday.")).toBeVisible();
    expect(screen.getByLabelText("Name")).toHaveAttribute("aria-invalid", "true");
    expect(created).toHaveLength(0);
  });

  it("sets the daily nudge only when one is chosen", async () => {
    const { user, reminders } = setup("/new?t=reading", { notify: true });
    const noNudge = await screen.findByRole("checkbox", { name: "No nudge" });
    expect(noNudge).toBeChecked();
    expect(screen.getByLabelText("Nudge time")).toBeDisabled();
    await user.click(noNudge);
    const time = screen.getByLabelText("Nudge time");
    await user.clear(time);
    await user.type(time, "07:30");
    await user.click(screen.getByRole("button", { name: "Start this rhythm" }));
    await waitFor(() => expect(reminders).toHaveLength(1));
    expect(reminders[0]!.time).toMatchObject({ hours: 7, minutes: 30 });
    expect(reminders[0]!.rhythmId).toBe("2b1f6f0e-6c43-4c7a-9a0e-3a9d4b8f1c22");
  });

  it("still reaches the map when the nudge cannot be saved", async () => {
    const { user } = setup("/new?t=reading");
    await user.click(await screen.findByRole("checkbox", { name: "No nudge" }));
    await user.click(screen.getByRole("button", { name: "Start this rhythm" }));
    expect(await screen.findByText(/the nudge did not save/)).toBeVisible();
    await user.click(screen.getByRole("button", { name: "Go to the map" }));
    expect(await screen.findByRole("heading", { name: "Reading" })).toBeVisible();
  });
});
