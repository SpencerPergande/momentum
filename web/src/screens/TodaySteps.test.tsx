import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StartDifficulty, StepSize } from "../gen/momentum/step/v1/step_pb";
import { PRAYER_ID, SUNDAY, score, setup } from "../test/fixtures";

const STEP_A = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const STEP_B = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";

// 12:30 and 08:15 in Chicago on 29 November 2026 (UTC-6).
const noon = { seconds: BigInt(Date.UTC(2026, 10, 29, 18, 30) / 1000), nanos: 0 };
const morning = { seconds: BigInt(Date.UTC(2026, 10, 29, 14, 15) / 1000), nanos: 0 };

const steps = [
  {
    id: STEP_B,
    rhythmId: PRAYER_ID,
    takenAt: noon,
    amount: 5,
    start: StartDifficulty.HARD,
    picks: ["Scripture", "For others"],
    counts: [{ rhythmId: PRAYER_ID, size: StepSize.STRONG, momentumGain: 10.6 }],
  },
  {
    id: STEP_A,
    rhythmId: PRAYER_ID,
    takenAt: morning,
    amount: 2,
    start: StartDifficulty.EASY,
    picks: ["Gratitude"],
    counts: [{ rhythmId: PRAYER_ID, size: StepSize.STEADY, momentumGain: 8.4 }],
  },
];

async function openToday() {
  const utils = setup("/", {
    world: {
      steps,
      scores: {
        [PRAYER_ID]: score(PRAYER_ID, {
          stepsToday: 2,
          largestSizeToday: StepSize.STRONG,
          todayGain: 10.6,
          momentum: 51,
        }),
      },
    },
  });
  await utils.user.click(await screen.findByRole("button", { name: "See today's steps in Prayer" }));
  const dialog = await screen.findByRole("dialog", { name: "Prayer today" });
  await within(dialog).findByRole("list", { name: "Steps today" });
  return { ...utils, dialog };
}

describe("Today's steps", () => {
  it("summarises the day and lists each step, newest first", async () => {
    const { dialog } = await openToday();
    expect(within(dialog).getByText("Strong step today")).toBeVisible();
    expect(within(dialog).getByText("+11 momentum")).toBeVisible();
    const items = within(within(dialog).getByRole("list", { name: "Steps today" })).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent("Strong step · 5 minutes");
    expect(items[0]).toHaveTextContent("12:30 PM");
    expect(items[0]).toHaveTextContent("Start: Hard");
    expect(items[0]).toHaveTextContent("Scripture, For others");
    expect(items[1]).toHaveTextContent("Steady step · 2 minutes");
    expect(items[1]).toHaveTextContent("8:15 AM");
    expect(items[1]).toHaveTextContent("Start: Easy");
    expect(within(items[1]!).getByRole("button", { name: "Edit" })).toBeVisible();
  });

  it("closes without saving", async () => {
    const { dialog, user } = await openToday();
    await user.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("opens Another step with the smaller-boost note and no rest day", async () => {
    const { dialog, user } = await openToday();
    await user.click(within(dialog).getByRole("button", { name: "Add another step" }));
    const sheet = await screen.findByRole("dialog", { name: "Another step" });
    expect(await within(sheet).findByText("Step 3 today. Extra steps add a smaller boost.")).toBeVisible();
    expect(within(sheet).queryByRole("button", { name: "Take a planned rest day instead" })).not.toBeInTheDocument();
    expect(within(sheet).getByRole("button", { name: /Take a step · \+\d+ momentum/ })).toBeVisible();
  });
});

describe("Edit this step", () => {
  async function openEdit() {
    const ctx = await openToday();
    const items = within(within(ctx.dialog).getByRole("list", { name: "Steps today" })).getAllByRole("listitem");
    await ctx.user.click(within(items[1]!).getByRole("button", { name: "Edit" }));
    const sheet = await screen.findByRole("dialog", { name: "Edit this step" });
    await within(sheet).findByRole("button", { name: "Save changes" });
    return { ...ctx, sheet };
  }

  it("fills in the step's answers and offers Save and Remove, with no rest day", async () => {
    const { sheet } = await openEdit();
    expect(within(sheet).getByRole("spinbutton", { name: "Amount in minutes" })).toHaveValue(2);
    expect(within(sheet).getByRole("radio", { name: "Easy" })).toBeChecked();
    expect(within(sheet).getByRole("checkbox", { name: "Gratitude" })).toBeChecked();
    expect(within(sheet).getByRole("checkbox", { name: "Scripture" })).not.toBeChecked();
    expect(within(sheet).getByRole("button", { name: "Save changes" })).toBeVisible();
    expect(within(sheet).getByRole("button", { name: "Remove this step" })).toBeVisible();
    expect(within(sheet).queryByRole("button", { name: /Take a step/ })).not.toBeInTheDocument();
    expect(within(sheet).queryByRole("button", { name: "Take a planned rest day instead" })).not.toBeInTheDocument();
  });

  it("saves the changes and says so", async () => {
    const { sheet, user, calls } = await openEdit();
    await user.click(within(sheet).getByRole("button", { name: "More" }));
    await user.click(within(sheet).getByRole("radio", { name: "Okay" }));
    await user.click(within(sheet).getByRole("checkbox", { name: "Scripture" }));
    await user.click(within(sheet).getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText("Changes saved.")).toBeVisible();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(calls.updateStep).toHaveLength(1);
    const req = calls.updateStep[0]!;
    expect(req.stepId).toBe(STEP_A);
    expect(req.size).toEqual({ case: "amount", value: 3 });
    expect(req.start).toBe(StartDifficulty.OKAY);
    expect(req.picks).toEqual(["Gratitude", "Scripture"]);
  });

  it("removes the step and says so", async () => {
    const { sheet, user, calls } = await openEdit();
    await user.click(within(sheet).getByRole("button", { name: "Remove this step" }));
    expect(await screen.findByText("Step removed.")).toBeVisible();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    await waitFor(() => expect(calls.removeStep).toHaveLength(1));
    expect(calls.removeStep[0]!.stepId).toBe(STEP_A);
    // The spec gives Undo only for Take a step and rest days.
    expect(within(screen.getByRole("status")).queryByRole("button", { name: "Undo" })).not.toBeInTheDocument();
    expect(within(screen.getByRole("status")).getByRole("button", { name: "Dismiss" })).toBeVisible();
  });
});

describe("Edit grades with the server's size", () => {
  it("checks the radio of the step's count, not the current tempo", async () => {
    // 2 minutes is Steady now, but the server graded this step Strong.
    const odd = [{ ...steps[1]!, counts: [{ rhythmId: PRAYER_ID, size: StepSize.STRONG, momentumGain: 9 }] }];
    const { user } = setup("/", {
      world: { steps: odd, scores: { [PRAYER_ID]: score(PRAYER_ID, { stepsToday: 1, largestSizeToday: StepSize.STRONG, todayGain: 9 }) } },
    });
    await user.click(await screen.findByRole("button", { name: "See today's steps in Prayer" }));
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const sheet = await screen.findByRole("dialog", { name: "Edit this step" });
    expect(await within(sheet).findByRole("radio", { name: "Strong" })).toBeChecked();
  });
});

describe("planned rest days", () => {
  it("takes a rest day and undoes it", async () => {
    const { user, calls } = setup("/", {});
    await user.click(await screen.findByRole("button", { name: "Take a step in Prayer" }));
    const dialog = await screen.findByRole("dialog", { name: "Prayer" });
    await user.click(await within(dialog).findByRole("button", { name: "Take a planned rest day instead" }));
    const status = screen.getByRole("status");
    expect(await within(status).findByText("Rest day saved. Prayer momentum held.")).toBeVisible();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(calls.takeRestDay).toHaveLength(1);
    expect(calls.takeRestDay[0]!.rhythmId).toBe(PRAYER_ID);
    expect(calls.takeRestDay[0]!.localDate).toMatchObject(SUNDAY);
    await user.click(within(status).getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(calls.cancelRestDay).toHaveLength(1));
    expect(calls.cancelRestDay[0]!.localDate).toMatchObject(SUNDAY);
    await waitFor(() => expect(within(status).queryByText(/Rest day saved/)).not.toBeInTheDocument());
  });

  it("hides the option when no rest days are left this week", async () => {
    const { user } = setup("/", {
      world: { scores: { [PRAYER_ID]: score(PRAYER_ID, { restDaysLeftThisWeek: 0 }) } },
    });
    await user.click(await screen.findByRole("button", { name: "Take a step in Prayer" }));
    const dialog = await screen.findByRole("dialog", { name: "Prayer" });
    await within(dialog).findByRole("button", { name: /Take a step/ });
    expect(within(dialog).queryByRole("button", { name: "Take a planned rest day instead" })).not.toBeInTheDocument();
  });

  it("lets the moon reopen the sheet to take a step instead", async () => {
    const { user, calls } = setup("/", {
      world: { scores: { [PRAYER_ID]: score(PRAYER_ID, { restDayToday: true, restDaysLeftThisWeek: 0 }) } },
    });
    await user.click(await screen.findByRole("button", { name: "Rest day in Prayer. Take a step instead" }));
    const dialog = await screen.findByRole("dialog", { name: "Prayer" });
    expect(within(dialog).queryByRole("button", { name: "Take a planned rest day instead" })).not.toBeInTheDocument();
    await user.click(await within(dialog).findByRole("button", { name: /Take a step · \+\d+ momentum/ }));
    await within(dialog).findByRole("heading", { level: 2 });
    expect(calls.takeStep).toHaveLength(1);
  });
});
