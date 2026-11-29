import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { SquareKind, type RhythmScoreSchema } from "../gen/momentum/momentum/v1/day_score_pb";
import { StepSize } from "../gen/momentum/step/v1/step_pb";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { CHORES_ID, PRAYER_ID, SUNDAY, WEDNESDAY, chores, prayer, score, setup, squares } from "../test/fixtures";

type ScoreInit = MessageInitShape<typeof RhythmScoreSchema>;

/** One tile in a given state. */
async function tile(over: Partial<ScoreInit>, name = "Prayer") {
  setup("/", { world: { scores: { [PRAYER_ID]: score(PRAYER_ID, over) } } });
  return screen.findByRole("article", { name });
}

describe("Momentum Map header", () => {
  it("shows the heading, the overall score, the switch and the navigation", async () => {
    setup("/", { world: { overall: 46.6 } });
    expect(await screen.findByRole("heading", { level: 1, name: "Momentum" })).toBeVisible();
    await waitFor(() => expect(screen.getByLabelText("Overall momentum")).toHaveTextContent("47"));
    const group = screen.getByRole("radiogroup", { name: "Map range" });
    expect(within(group).getByRole("radio", { name: "5 weeks" })).toBeChecked();
    expect(within(group).getByRole("radio", { name: "This week" })).not.toBeChecked();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Momentum" })).toHaveAttribute("href", "/");
    expect(within(nav).getByRole("link", { name: "Me" })).toHaveAttribute("href", "/me");
    expect(screen.getByRole("link", { name: "New rhythm" })).toHaveAttribute("href", "/new");
  });

  it("sends an account with no rhythms to Pick your first rhythm", async () => {
    setup("/", { world: { rhythms: [], scores: {} } });
    await screen.findByRole("heading", { name: "What is hard to start?" });
    expect(window.location.pathname).toBe("/first");
  });

  it("has Me with Sign out", async () => {
    const { user } = setup("/", {});
    await user.click(await screen.findByRole("link", { name: "Me" }));
    expect(await screen.findByRole("button", { name: "Sign out" })).toBeVisible();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeVisible();
  });
});

describe("tile states", () => {
  it("no step today, streak running: plus button, normal border", async () => {
    const t = await tile({ momentum: 47.4, streak: 12 });
    expect(within(t).getByLabelText("Momentum")).toHaveTextContent("47");
    expect(within(t).getByText("12-day streak")).toBeVisible();
    expect(within(t).getByRole("button", { name: "Take a step in Prayer" })).toBeVisible();
    expect(t).not.toHaveAttribute("data-state");
  });

  it("two or more days off: orange state and the tiny-step line", async () => {
    const t = await tile({ streak: 0, daysOff: 3 });
    expect(t).toHaveAttribute("data-state", "off");
    expect(within(t).getByText("3 days off. Tiny step?")).toBeVisible();
    expect(within(t).getByRole("button", { name: "Take a step in Prayer" })).toBeVisible();
  });

  it("stepped today: check button and the streak", async () => {
    const t = await tile({ stepsToday: 1, streak: 12, largestSizeToday: StepSize.STEADY });
    expect(within(t).getByText("12-day streak")).toBeVisible();
    expect(within(t).getByRole("button", { name: "See today's steps in Prayer" })).toBeVisible();
    expect(t).not.toHaveAttribute("data-state");
  });

  it("stepped today after a gap: Back on track", async () => {
    const t = await tile({ stepsToday: 1, streak: 1, daysOff: 3 });
    expect(within(t).getByText("Back on track · day 1")).toBeVisible();
    expect(t).not.toHaveAttribute("data-state");
  });

  it("several steps today", async () => {
    const t = await tile({ stepsToday: 3, streak: 4 });
    expect(within(t).getByText("3 steps today")).toBeVisible();
    expect(within(t).getByRole("button", { name: "See today's steps in Prayer" })).toBeVisible();
  });

  it("rest day today: moon button and momentum held", async () => {
    const t = await tile({ restDayToday: true });
    expect(within(t).getByText("Rest day · momentum held")).toBeVisible();
    expect(within(t).getByRole("button", { name: "Rest day in Prayer. Take a step instead" })).toBeVisible();
  });

  it("puts one tile per rhythm in the list order", async () => {
    setup("/", {
      world: {
        rhythms: [prayer, chores],
        scores: { [PRAYER_ID]: score(PRAYER_ID), [CHORES_ID]: score(CHORES_ID, { momentum: 12 }) },
      },
    });
    const tiles = await screen.findAllByRole("article");
    expect(tiles.map((t) => within(t).getByRole("heading").textContent)).toEqual(["Prayer", "Chores"]);
  });

  it("still shows the tiles when scores cannot load", async () => {
    setup("/", { noMomentumService: true });
    expect(await screen.findByRole("heading", { name: "Prayer" })).toBeVisible();
    expect(await screen.findByText(/We could not load your scores/)).toBeVisible();
  });
});

describe("squares", () => {
  it("lists the last 35 days, each named by day and state", async () => {
    const t = await tile({
      squares: squares(SUNDAY, {
        1: SquareKind.LIGHT,
        2: SquareKind.STEADY,
        3: SquareKind.STRONG,
        4: SquareKind.REST,
      }),
    });
    const list = within(t).getByRole("list", { name: "Last 5 weeks" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(35);
    expect(items[34]).toHaveAttribute("aria-label", "Sunday November 29: Today, no step yet");
    expect(items[33]).toHaveAttribute("aria-label", "Saturday November 28: Light step");
    expect(items[32]).toHaveAttribute("aria-label", "Friday November 27: Steady step");
    expect(items[31]).toHaveAttribute("aria-label", "Thursday November 26: Strong step");
    expect(items[30]).toHaveAttribute("aria-label", "Wednesday November 25: Rest day");
    expect(items[29]).toHaveAttribute("aria-label", "Tuesday November 24: No step");
    expect(items[0]).toHaveAttribute("aria-label", "Monday October 26: No step");
  });

  it("draws today as a step once it has one", async () => {
    const t = await tile({ stepsToday: 1, squares: squares(SUNDAY, { 0: SquareKind.STEADY }) });
    expect(within(t).getAllByRole("listitem").at(-1)).toHaveAttribute("aria-label", "Sunday November 29: Steady step");
  });

  it("switches to this week, with days after today still to come", async () => {
    const { user } = setup("/", {
      world: { scores: { [PRAYER_ID]: score(PRAYER_ID, { squares: squares(WEDNESDAY, { 1: SquareKind.STEADY }) }, WEDNESDAY) } },
    });
    const t = await screen.findByRole("article", { name: "Prayer" });
    await user.click(screen.getByRole("radio", { name: "This week" }));
    const list = within(t).getByRole("list", { name: "This week" });
    const labels = within(list)
      .getAllByRole("listitem")
      .map((i) => i.getAttribute("aria-label"));
    expect(labels).toEqual([
      "Monday November 23: No step",
      "Tuesday November 24: Steady step",
      "Wednesday November 25: Today, no step yet",
      "Thursday November 26: Still to come",
      "Friday November 27: Still to come",
      "Saturday November 28: Still to come",
      "Sunday November 29: Still to come",
    ]);
    expect(screen.getByRole("radio", { name: "This week" })).toBeChecked();
    expect(within(t).queryByRole("list", { name: "Last 5 weeks" })).not.toBeInTheDocument();
  });
});
