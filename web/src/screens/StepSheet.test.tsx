import { Code, ConnectError } from "@connectrpc/connect";
import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StartDifficulty, StepSize } from "../gen/momentum/step/v1/step_pb";
import { CHORES_ID, PRAYER_ID, SUNDAY, chores, score, setup } from "../test/fixtures";

async function openSheet(over: Parameters<typeof score>[1] = {}, opts: Parameters<typeof setup>[1] = {}) {
  const utils = setup("/", {
    ...opts,
    world: { scores: { [PRAYER_ID]: score(PRAYER_ID, over) }, ...opts.world },
  });
  await utils.user.click(await screen.findByRole("button", { name: "Take a step in Prayer" }));
  const dialog = await screen.findByRole("dialog", { name: "Prayer" });
  await within(dialog).findByRole("radio", { name: /^Steady/ });
  return { ...utils, dialog };
}

describe("the step sheet", () => {
  it("opens with Steady chosen and a gain on each size", async () => {
    const { dialog } = await openSheet();
    expect(within(dialog).getByRole("radio", { name: "Steady +8 momentum" })).toBeChecked();
    expect(within(dialog).getByRole("radio", { name: "Light +5 momentum" })).not.toBeChecked();
    expect(within(dialog).getByRole("radio", { name: "Strong +11 momentum" })).not.toBeChecked();
    expect(within(dialog).getByText("Your small step: 2 minutes of quiet")).toBeVisible();
    expect(within(dialog).getByRole("button", { name: "Take a step · +8 momentum" })).toBeVisible();
    // Nothing is chosen for the start question until the person answers.
    for (const r of within(screen.getByRole("radiogroup", { name: "How hard was it to start?" })).getAllByRole("radio")) {
      expect(r).not.toBeChecked();
    }
    expect(within(dialog).getByRole("group", { name: "What was it?" })).toBeVisible();
    expect(within(dialog).getAllByRole("checkbox").map((c) => c.closest("label")?.textContent)).toEqual([
      "Gratitude",
      "Scripture",
      "For others",
    ]);
    // Phase 3 has no voice note and no nudge switch.
    expect(within(dialog).queryByText(/voice/i)).not.toBeInTheDocument();
    expect(within(dialog).queryByText(/nudge/i)).not.toBeInTheDocument();
  });

  it("rounds the gain and never shows less than +1", async () => {
    const { dialog } = await openSheet({}, { world: { previews: { [PRAYER_ID]: { chainWithToday: 1, lightGain: 0.2, steadyGain: 0.4, strongGain: 1.5 } } } });
    expect(within(dialog).getByRole("radio", { name: "Light +1 momentum" })).toBeVisible();
    expect(within(dialog).getByRole("radio", { name: "Strong +2 momentum" })).toBeVisible();
    expect(within(dialog).getByRole("button", { name: "Take a step · +1 momentum" })).toBeVisible();
  });

  it("moves the counter and the size together", async () => {
    const { dialog, user } = await openSheet();
    const amount = within(dialog).getByRole("spinbutton", { name: "Amount in minutes" });
    expect(amount).toHaveValue(2);
    await user.click(within(dialog).getByRole("button", { name: "More" }));
    expect(amount).toHaveValue(3);
    expect(within(dialog).getByRole("radio", { name: /^Steady/ })).toBeChecked();
    expect(within(dialog).getByText("3 minutes · 1.5× your small step")).toBeVisible();
    await user.click(within(dialog).getByRole("radio", { name: /^Strong/ }));
    expect(amount).toHaveValue(5);
    expect(within(dialog).getByRole("radio", { name: /^Strong/ })).toBeChecked();
    expect(within(dialog).getByRole("button", { name: "Take a step · +11 momentum" })).toBeVisible();
    await user.click(within(dialog).getByRole("radio", { name: /^Light/ }));
    expect(amount).toHaveValue(1);
    // Less and More move by 1 unit and stop at 1.
    expect(within(dialog).getByRole("button", { name: "Less" })).toBeDisabled();
  });

  it("shows the days-off note only after two or more days off", async () => {
    const { dialog } = await openSheet({ daysOff: 3, streak: 0 });
    expect(within(dialog).getByText("3 days off. Any amount today starts your chain again.")).toBeVisible();
  });

  it("has no days-off note and no counter when it does not apply", async () => {
    const { user } = setup("/", { world: { rhythms: [chores], scores: { [CHORES_ID]: score(CHORES_ID, { daysOff: 1 }) } } });
    await user.click(await screen.findByRole("button", { name: "Take a step in Chores" }));
    const dialog = await screen.findByRole("dialog", { name: "Chores" });
    await within(dialog).findByRole("radio", { name: /^Steady/ });
    expect(within(dialog).queryByRole("spinbutton")).not.toBeInTheDocument();
    expect(within(dialog).queryByText(/days off/)).not.toBeInTheDocument();
  });

  it("saves nothing when closed", async () => {
    const { dialog, user, calls } = await openSheet();
    await user.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(calls.takeStep).toHaveLength(0);
  });
});

describe("Take a step", () => {
  it("sends today's step with the answers, then shows the bump", async () => {
    const { dialog, user, calls } = await openSheet();
    await user.click(within(dialog).getByRole("button", { name: "More" }));
    await user.click(within(dialog).getByRole("radio", { name: "Hard" }));
    await user.click(within(dialog).getByRole("checkbox", { name: "Gratitude" }));
    await user.click(within(dialog).getByRole("button", { name: /Take a step · \+\d+ momentum/ }));

    expect(await within(dialog).findByRole("heading", { level: 2, name: "Day 13. Keep rolling." })).toBeVisible();
    expect(calls.takeStep).toHaveLength(1);
    const req = calls.takeStep[0]!;
    expect(req.localDate).toMatchObject(SUNDAY);
    expect(req.rhythmId).toBe(PRAYER_ID);
    expect(req.size).toEqual({ case: "amount", value: 3 });
    expect(req.start).toBe(StartDifficulty.HARD);
    expect(req.picks).toEqual(["Gratitude"]);
    expect(req.requestId).toMatch(/^[0-9a-f-]{36}$/);

    expect(within(dialog).getByText("Small steps every day add up. You did today's.")).toBeVisible();
    expect(within(dialog).getByLabelText("Momentum")).toHaveTextContent("56");
    expect(within(dialog).getByText("+8 momentum")).toBeVisible();
    const week = within(dialog).getByRole("list", { name: "This week" });
    expect(within(week).getAllByRole("listitem")).toHaveLength(7);
    expect(within(week).getByLabelText("Sunday November 29: Steady step")).toBeVisible();
  });

  it("uses the same request_id when a failed step is tried again", async () => {
    const { dialog, user, calls } = await openSheet(
      {},
      { takeStepFails: { times: 1, error: new ConnectError("down", Code.Unavailable) } },
    );
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(/could not reach/i);
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    await within(dialog).findByRole("heading", { level: 2 });
    expect(calls.takeStep).toHaveLength(2);
    expect(calls.takeStep[1]!.requestId).toBe(calls.takeStep[0]!.requestId);
  });

  it("sends the chosen size for a rhythm without a unit", async () => {
    const { user, calls } = setup("/", { world: { rhythms: [chores], scores: { [CHORES_ID]: score(CHORES_ID) } } });
    await user.click(await screen.findByRole("button", { name: "Take a step in Chores" }));
    const dialog = await screen.findByRole("dialog", { name: "Chores" });
    await user.click(await within(dialog).findByRole("radio", { name: /^Strong/ }));
    await user.click(within(dialog).getByRole("button", { name: "Take a step · +11 momentum" }));
    await within(dialog).findByRole("heading", { level: 2 });
    expect(calls.takeStep[0]!.size).toEqual({ case: "chosenSize", value: StepSize.STRONG });
    // No unit, so there is no small step to change tomorrow.
    expect(within(dialog).queryByRole("radiogroup", { name: "Tomorrow's small step" })).not.toBeInTheDocument();
  });

  it("says the rhythm is moving again after two or more days off", async () => {
    const { dialog, user } = await openSheet({ daysOff: 3, streak: 0 });
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    expect(await within(dialog).findByRole("heading", { level: 2, name: "Prayer is moving again" })).toBeVisible();
    expect(
      within(dialog).getByText("Day one of a new streak. Day one is the hardest one, and it is done."),
    ).toBeVisible();
  });

  it("says Extra fuel on a second step", async () => {
    const { user } = setup("/", {
      world: { scores: { [PRAYER_ID]: score(PRAYER_ID, { stepsToday: 1, largestSizeToday: StepSize.STEADY }) } },
    });
    await user.click(await screen.findByRole("button", { name: "See today's steps in Prayer" }));
    await user.click(await screen.findByRole("button", { name: "Add another step" }));
    const dialog = await screen.findByRole("dialog", { name: "Another step" });
    await user.click(await within(dialog).findByRole("button", { name: /Take a step/ }));
    expect(await within(dialog).findByRole("heading", { level: 2, name: "Step 2 today. Extra fuel." })).toBeVisible();
    expect(within(dialog).getByText("Small steps every day add up. You did today's.")).toBeVisible();
  });
});

describe("Tomorrow's small step and Done", () => {
  it("offers a smaller step after Hard, and changes the tempo when picked", async () => {
    const { dialog, user, calls } = await openSheet();
    await user.click(within(dialog).getByRole("radio", { name: "Hard" }));
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    const group = await within(dialog).findByRole("radiogroup", { name: "Tomorrow's small step" });
    const [keep, other] = within(group).getAllByRole("radio");
    expect(keep).toBeChecked();
    expect(keep).toHaveAccessibleName("Keep today's step: 2 minutes of quiet");
    expect(within(group).getAllByRole("radio")).toHaveLength(2);
    expect(within(group).getByRole("radio", { name: "Smaller step: 1 minutes" })).toBeVisible();
    await user.click(other!);
    await user.click(within(dialog).getByRole("button", { name: "Done" }));

    await waitFor(() => expect(calls.updateTempo).toHaveLength(1));
    const t = calls.updateTempo[0]!.tempo!;
    expect([t.lightAmount, t.steadyAmount, t.strongAmount]).toEqual([0.75, 1, 5]);
    expect(t.unit).toBe("minutes");
    expect(t.picks).toEqual(["Gratitude", "Scripture", "For others"]);
    expect(calls.updateTempo[0]!.name).toBe("Prayer");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("offers a bigger step after Easy", async () => {
    const { dialog, user, calls } = await openSheet();
    await user.click(within(dialog).getByRole("radio", { name: "Easy" }));
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    const group = await within(dialog).findByRole("radiogroup", { name: "Tomorrow's small step" });
    expect(within(group).getByRole("radio", { name: "Bigger step: 3 minutes" })).toBeVisible();
    await user.click(within(group).getAllByRole("radio")[1]!);
    await user.click(within(dialog).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(calls.updateTempo).toHaveLength(1));
    expect(calls.updateTempo[0]!.tempo?.steadyAmount).toBe(3);
  });

  it("leaves the tempo alone when today's step is kept", async () => {
    const { dialog, user, calls } = await openSheet();
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    await user.click(await within(dialog).findByRole("button", { name: "Done" }));
    expect(await screen.findByText("Step taken · Prayer +8 momentum")).toBeVisible();
    expect(calls.updateTempo).toHaveLength(0);
  });
});

describe("the message and Undo", () => {
  it("says what happened and removes the step on Undo", async () => {
    const { dialog, user, calls } = await openSheet();
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    await user.click(await within(dialog).findByRole("button", { name: "Done" }));
    const status = screen.getByRole("status");
    expect(await within(status).findByText("Step taken · Prayer +8 momentum")).toBeVisible();
    await user.click(within(status).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(calls.removeStep).toHaveLength(1));
    expect(calls.removeStep[0]!.stepId).toBe("99999999-9999-4999-8999-999999999999");
    await waitFor(() => expect(within(status).queryByText(/Step taken/)).not.toBeInTheDocument());
  });

  it("dismisses", async () => {
    const { dialog, user } = await openSheet();
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    await user.click(await within(dialog).findByRole("button", { name: "Done" }));
    const status = screen.getByRole("status");
    await user.click(await within(status).findByRole("button", { name: "Dismiss" }));
    expect(within(status).queryByText(/Step taken/)).not.toBeInTheDocument();
  });
});

describe("the Strong counter", () => {
  it("starts at the steady amount and jumps to the strong amount when Strong is picked", async () => {
    const { dialog, user } = await openSheet();
    const amount = within(dialog).getByRole("spinbutton", { name: "Amount in minutes" });
    expect(amount).toHaveValue(2);
    await user.click(within(dialog).getByRole("radio", { name: /^Strong/ }));
    expect(amount).toHaveValue(5);
    await user.click(within(dialog).getByRole("button", { name: "More" }));
    expect(amount).toHaveValue(6);
    expect(within(dialog).getByRole("radio", { name: /^Strong/ })).toBeChecked();
  });
});

describe("lag and edge cases", () => {
  it("decides the headline from the day before the step, not the refetched score", async () => {
    const { dialog, user } = await openSheet({}, { scoreFollowsStep: true });
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    expect(await within(dialog).findByRole("heading", { level: 2, name: "Day 13. Keep rolling." })).toBeVisible();
    // Give the refetch time to land; the headline stays.
    await new Promise((r) => setTimeout(r, 700));
    expect(within(dialog).getByRole("heading", { level: 2, name: "Day 13. Keep rolling." })).toBeVisible();
  });

  it("lets Less go from 1.5 down to 1", async () => {
    const { dialog, user } = await openSheet();
    const amount = within(dialog).getByRole("spinbutton", { name: "Amount in minutes" });
    await user.clear(amount);
    await user.type(amount, "1.5");
    await user.click(within(dialog).getByRole("button", { name: "Less" }));
    expect(amount).toHaveValue(1);
    expect(within(dialog).getByRole("button", { name: "Less" })).toBeDisabled();
  });

  it("offers no tempo change when the start question is skipped", async () => {
    const { dialog, user } = await openSheet();
    await user.click(within(dialog).getByRole("button", { name: /Take a step/ }));
    await within(dialog).findByRole("button", { name: "Done" });
    expect(within(dialog).queryByRole("radiogroup", { name: "Tomorrow's small step" })).not.toBeInTheDocument();
  });
});
