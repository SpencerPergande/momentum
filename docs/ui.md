# UI roles and names (phase 3)

The web app and the end-to-end tests both follow this list. The tests find elements by role and accessible name. If the web app needs a change to a name, the lead changes this file first.

`<Name>` is the rhythm's name as the person typed it. `<n>` is a whole number. Copy in quotes is exact, and it comes from the V0 spec.

## Momentum Map (`/`)

| Element | Role and accessible name | Content |
|---|---|---|
| Page heading | `heading` level 1, "Momentum" | |
| Overall score | element with `aria-label="Overall momentum"` | the rounded overall score, for example `47` |
| Range switch | `radiogroup` "Map range", with `radio` "5 weeks" and `radio` "This week" | "5 weeks" is checked by default |
| A personal tile | `article` named by its rhythm name, `<Name>` | one per rhythm |
| Tile momentum | inside the tile, element with `aria-label="Momentum"` | the rounded momentum |
| Tile squares | inside the tile, `list` "Last 5 weeks" (35 items) or "This week" (7 items) | see below |
| Tile status line | plain text inside the tile | "12-day streak", "3 days off. Tiny step?", "Back on track · day 1", "3 steps today", "Rest day · momentum held" |
| Tile button, no step today | `button` "Take a step in `<Name>`" | |
| Tile button, stepped today | `button` "See today's steps in `<Name>`" | |
| Tile button, rest day today | `button` "Rest day in `<Name>`. Take a step instead" | |
| Days-off state | the tile gets `data-state="off"` (orange) | in addition to the status text |
| New rhythm | `link` "New rhythm" | ends the grid |
| Bottom navigation | `navigation` "Main", with `link` "Momentum" and `link` "Me" | |

Each square is a `listitem` with an `aria-label` of the form `<Weekday> <Month> <day>: <state>`, for example "Sunday November 29: Steady step". The states are "No step", "Light step", "Steady step", "Strong step", "Rest day" and "Today, no step yet". In the "This week" view, days after today are "<Weekday> <Month> <day>: Still to come".

## Step sheet

| Element | Role and accessible name | Content |
|---|---|---|
| The sheet | `dialog`, named by the case: first step "`<Name>`", later step "Another step", edit "Edit this step" | |
| Close | `button` "Close" | saves nothing |
| Days-off note | text | "`<n>` days off. Any amount today starts your chain again." |
| Size | `radiogroup` "How far did you get?" with `radio` whose names start with "Light", "Steady" and "Strong", followed by the gain, for example "Steady +8 momentum" | "Steady" is checked by default |
| Small step line | text | "Your small step: `<small step text>`" |
| Amount counter (rhythms with a unit) | `spinbutton` "Amount in `<unit>`", with `button` "Less" and `button` "More" | |
| Start difficulty | `radiogroup` "How hard was it to start?" with `radio` "Easy", "Okay" and "Hard" | none checked by default |
| Picks | `group` "What was it?" with one `checkbox` per pick, named by the pick | |
| Take a step | `button` whose name matches `Take a step · +<n> momentum` | |
| Rest day | `button` "Take a planned rest day instead" | only on a first step with rest days left |
| Edit footer | `button` "Save changes" and `button` "Remove this step" | |

Voice notes and the "Nudge me tomorrow" switch come in phase 4b. Phase 3 does not show them.

## Momentum bump (after Take a step)

| Element | Role and accessible name | Content |
|---|---|---|
| Headline | `heading` level 2 | "`<Name>` is moving again", "Day `<n>`. Keep rolling.", or "Step `<n>` today. Extra fuel." |
| Line under it | text | from the spec's headline table |
| New score | element with `aria-label="Momentum"` | the rounded new momentum |
| Gain | text | "+`<n>` momentum" |
| Tomorrow's small step | `radiogroup` "Tomorrow's small step" with two `radio` | One choice keeps today's step. Only a personal rhythm with a unit shows it. |
| Done | `button` "Done" | |

## Today's steps (`<Name>` today)

| Element | Role and accessible name | Content |
|---|---|---|
| The sheet | `dialog` "`<Name>` today" | |
| Summary | text | "`<Size>` step today" and "+`<n>` momentum" |
| Step list | `list` "Steps today", one `listitem` per step, newest first | size, amount, time, start difficulty, picks |
| Edit | `button` "Edit" inside each step's `listitem` | opens "Edit this step" |
| Add another step | `button` "Add another step" | opens "Another step" with "Step `<n>` today. Extra steps add a smaller boost." |
| Close | `button` "Close" | |

## Messages

Messages appear in a `status` region at the bottom of the map. Each one has a `button` "Undo" where the spec gives Undo, and a `button` "Dismiss".

| After | Text |
|---|---|
| Take a step | "Step taken · `<name>` +`<n>` momentum" |
| Save changes | "Changes saved." |
| Remove this step | "Step removed." |
| Take a planned rest day | "Rest day saved. `<Name>` momentum held." |

## Details settled after the first test pass

- Today's date: the app takes "today" from the server, never from the browser. It is the `local_date` of the last square in `RhythmScore.squares`. TakeStep and TakeRestDay send that date, so that the dev clock works.
- Streak text: "1-day streak", "7-day streak", always with a hyphen and "day" in the singular.
- Tomorrow's small step: the two `radio` names start with "Keep today's step" and with "Bigger step" (after Easy) or "Smaller step" (after Okay or Hard). The name then gives the amount, for example "Bigger step: 4 surfaces". Done saves the choice with UpdateTempo, which changes `steady_amount`.
- The momentum bump replaces the content of the same step sheet `dialog`. The dialog keeps its name.
- Another step closes Today's steps and opens the step sheet "Another step".
- The Strong counter starts at the tempo's strong amount. Less and More change it by 1 unit, and it never goes below 1 unit.
- Squares before a rhythm's first day read "No step".
