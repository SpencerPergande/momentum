# Momentum API contracts (V0)

Every interface between the web app and the services, and between services,
is protobuf in `proto/`. There are seven services, each with Connect RPCs
and NATS JetStream events, plus one dev-only clock service for tests. This
page lists each service, its RPCs and events, who consumes each event, and
which RPCs and events serve each workflow in the
[V0 spec](https://claude.ai/artifact/1rMtQBkgqDs4H3pLkvTuR3). The
[tech stack](https://claude.ai/artifact/35AokfuvYx7X6hwifiJURm) sets the
structure. Field-level meaning lives in the comments in the `.proto` files.

## Conventions

- Package `momentum.<service>.v1` in `proto/momentum/<service>/v1/`. The
  service is in `<service>_service.proto`. Resources have their own files.
  Events are in `events.proto`. A breaking change means a new `v2` package.
- Every RPC has its own `<Rpc>Request` and `<Rpc>Response`, even when empty.
- Enum zero values are `<ENUM>_UNSPECIFIED`. Every value carries the enum's
  name as a prefix.
- Read RPCs set `idempotency_level = NO_SIDE_EFFECTS`, so Connect can serve
  them as HTTP GET.
- Write RPCs take a client-made `request_id` (UUID). A retry with the same
  `request_id` does the work once.
- IDs are UUID strings. Invite codes are short URL-safe strings.
- A local day is `google.type.Date`, in the account's time zone. An instant
  is `google.protobuf.Timestamp`. A reminder time is `google.type.TimeOfDay`.
  A rest weekday is `google.type.DayOfWeek`.
- Inputs are checked with protovalidate annotations, enforced by one shared
  interceptor. `pkg/contracts` tests the rules.
- List RPCs take `page_size` and `page_token` and return `next_page_token`.
- Removed fields are reserved by number and name. Field numbers are never
  reused.
- Inside `momentum.momentum.v1`, other Momentum packages are written with a
  leading dot (`.momentum.step.v1.StepSize`), because protobuf would
  otherwise look for `momentum.momentum.step.v1`.

**Events.** Each event is a protobuf message. It is published to the subject
`momentum.<service>.v1.<Event>` on the `MOMENTUM_EVENTS` stream, with the
message's full name in a header. Every event has `event_id` (UUID, also the
`Nats-Msg-Id`) and `occurred_at`. Consumers are durable and skip event IDs
they have already handled. Services that write state publish through an
outbox in the same transaction. Events carry no picks and no voice text,
except `VoiceNoteTranscribed`, which carries the text.

**Auth.** identity sets a 15-minute access JWT cookie and a 30-day refresh
token cookie. A shared Go interceptor checks the JWT on every RPC except
these, which work without a session: `SignInWithGoogle`, `DevSignIn`,
`RefreshSession`, `SignOut`, `ResolveInvite` and `GetPushConfig`.

## Services at a glance

| Service | RPCs | Publishes | Consumes |
| --- | --- | --- | --- |
| identity | SignInWithGoogle, DevSignIn, RefreshSession, GetCurrentUser, UpdateProfile, SignOut, DeleteAccount | UserCreated, UserUpdated, UserDeleted | none |
| rhythm | CreateRhythm, GetRhythm, ListRhythms, UpdateTempo, RemoveRhythm, CreateInvite, ResolveInvite, DisableInvite, JoinRhythm, LeaveRhythm, TakeOverTempo | RhythmCreated, TempoChanged, RhythmRemoved, MemberJoined, MemberLeft, TempoOpened, TempoTakenOver, RhythmEnded | UserCreated, UserUpdated, UserDeleted |
| step | TakeStep, UpdateStep, RemoveStep, ListSteps, TakeRestDay, CancelRestDay | StepTaken, StepUpdated, StepRemoved, RestDayTaken, RestDayCancelled | UserCreated, UserUpdated, UserDeleted, RhythmCreated, TempoChanged, RhythmRemoved, MemberJoined, MemberLeft, RhythmEnded, DayClosed, VoiceNoteTranscribed, VoiceNoteDeleted |
| momentum | GetMomentumMap, GetRhythmDetail, GetGroupToday, GetRecap | DayClosed | UserCreated, UserUpdated, UserDeleted, RhythmCreated, TempoChanged, RhythmRemoved, MemberJoined, MemberLeft, RhythmEnded, StepTaken, StepUpdated, StepRemoved, RestDayTaken, RestDayCancelled, VoiceNoteTranscribed, VoiceNoteDeleted |
| cheer | SendHeart, RemoveHeart, SendNudge, ListCheers | HeartSent, NudgeSent | UserCreated, UserUpdated, UserDeleted, MemberJoined, MemberLeft |
| voice | StartVoiceNote, CompleteVoiceNote, GetVoiceNote, DeleteVoiceNote | VoiceNoteTranscribed, VoiceNoteDeleted | UserDeleted (and TranscribeResult from voice-worker) |
| notify | GetPushConfig, RegisterPushDevice, UnregisterPushDevice, SetReminder, ListReminders | none | UserCreated, UserUpdated, UserDeleted, RhythmCreated, TempoChanged, RhythmRemoved, MemberJoined, MemberLeft, TempoOpened, TempoTakenOver, RhythmEnded, StepTaken, StepRemoved, RestDayTaken, RestDayCancelled, HeartSent, NudgeSent |
| dev (test only) | ClockService: GetTime, SetTime, AdvanceTime | none | none |

## Services

### identity (`momentum.identity.v1.IdentityService`)

Signs people in with Google. Owns users, sessions and time zones.

| RPC | What it does |
| --- | --- |
| SignInWithGoogle | Verifies a Google ID token, finds or creates the user, sets cookies. Returns `is_new_user` and echoes `invite_code`. |
| DevSignIn | Signs in as a named test user. Registered only when `MOMENTUM_DEV_AUTH=1`. |
| RefreshSession | Trades the refresh cookie for a new access JWT. |
| GetCurrentUser | Returns the signed-in user. |
| UpdateProfile | Changes name or time zone. |
| SignOut | Revokes the refresh token and clears cookies. |
| DeleteAccount | Deletes the account. Publishes UserDeleted. |

### rhythm (`momentum.rhythm.v1.RhythmService`)

Owns rhythms, tempos, memberships, links, invites and tempo ownership. Keeps
members' names and photos from identity's events.

| RPC | What it does |
| --- | --- |
| CreateRhythm | Builds a personal or shared rhythm with its tempo. For shared, the caller becomes the starter, and a personal rhythm can be linked. |
| GetRhythm | One rhythm with tempo, tempo owner, members (current and former), links, and the active invite. |
| ListRhythms | The caller's rhythms, shared first, active and ended. |
| UpdateTempo | Changes name, icon and tempo. Starter only for shared rhythms. |
| RemoveRhythm | Deletes a personal rhythm and its links. |
| CreateInvite | Makes the active invite of a shared rhythm (starter only). Optional named invitees from Start the next one. |
| ResolveInvite | What an invite leads to, logged in or out: inviter, rhythm, tempo, members, status, and `already_member`. |
| DisableInvite | Turns an invite off (starter only). |
| JoinRhythm | Joins through an active invite, with sharing choices and an optional link. |
| LeaveRhythm | Leaves a shared rhythm. Opens the tempo if the starter leaves. Ends the rhythm if the last member leaves. |
| TakeOverTempo | Makes the caller the starter of a rhythm whose tempo is open. Exactly one of two racing callers wins. |

### step (`momentum.step.v1.StepService`)

Owns steps, rest days and grading. It grades each step in every rhythm it
counts in (the rhythm it was taken in and every linked rhythm). It computes
today's gain with the shared formula, using yesterday's chain from DayClosed.
It filters other members' steps by their sharing choices.

| RPC | What it does |
| --- | --- |
| TakeStep | Records a step for today and returns it with one count per rhythm (size, keeps_rhythm, today's gain, day amount). Replaces a rest day on the same day. |
| UpdateStep | Changes a step's answers and regrades it under the tempo in force when it was taken. |
| RemoveStep | Deletes a step (Undo, Remove this step). |
| ListSteps | Steps in one rhythm over a date range, the caller's or another member's (filtered). |
| TakeRestDay | Plans today as a rest day. Refused if the day has a step or the weekly allowance is used. Returns the days left this week. |
| CancelRestDay | Undoes a tapped rest day. |

### momentum (`momentum.momentum.v1.MomentumService`)

Owns day scores, chains, streaks, squares, group momentum and recaps. It
builds everything from events. Every 15 minutes it closes each rhythm-day
whose local midnight has passed, applies the formula, and publishes
DayClosed. It has only read RPCs.

| RPC | What it does |
| --- | --- |
| GetMomentumMap | Overall score, and one tile per rhythm: the caller's score, 35 squares, streak, days off, steps today, rest-day state and allowance; for shared rhythms, the group rows too. |
| GetRhythmDetail | The caller's score in one rhythm, plus the step sheet's preview gains for Light, Steady and Strong. |
| GetGroupToday | A shared rhythm's group momentum, group streak, "3 of 5 kept", and each member's row with 14 squares. |
| GetRecap | The caller's recap of an ended shared rhythm. |

### cheer (`momentum.cheer.v1.CheerService`)

Owns hearts and nudges between current members of a shared rhythm. Enforces
one heart and one nudge per sender, receiver and day.

| RPC | What it does |
| --- | --- |
| SendHeart | Sends a heart. Publishes HeartSent. |
| RemoveHeart | Takes a heart back. |
| SendNudge | Sends a nudge. Publishes NudgeSent. A second nudge the same day returns ALREADY_EXISTS. |
| ListCheers | Hearts and nudges the caller sent or received in a rhythm on one day. |

### voice (`momentum.voice.v1.VoiceService`)

Owns voice notes, their text, and audio retention. The browser uploads audio
straight to object storage. voice queues a `TranscribeJob` on the
`VOICE_JOBS` stream (subject `voicejobs.transcribe`). The voice-worker runs
whisper.cpp, deletes the audio unless it is kept, and answers with a
`TranscribeResult` (subject `voicejobs.result`). These two messages are in
`voice/v1/jobs.proto` and are internal to voice.

| RPC | What it does |
| --- | --- |
| StartVoiceNote | Creates a note and returns a 5-minute upload URL. |
| CompleteVoiceNote | Marks the upload done (with duration and keep_audio) and queues transcription. |
| GetVoiceNote | The caller's note: status, text, and a playback URL if the audio exists. Polled until READY. |
| DeleteVoiceNote | Deletes a note, its text and its audio. |

### notify (`momentum.notify.v1.NotifyService`)

Owns push subscriptions and daily reminders. Sends pushes for nudges,
hearts and rhythm changes as events arrive. A once-a-minute scheduler sends
each reminder at its local time, only if that rhythm has no step and no
rest day yet that day.

| RPC | What it does |
| --- | --- |
| GetPushConfig | Returns the VAPID public key. |
| RegisterPushDevice | Saves this browser's push subscription. |
| UnregisterPushDevice | Removes a push subscription. |
| SetReminder | Sets or clears the daily nudge time for one rhythm. |
| ListReminders | The caller's reminders. |

### dev (`momentum.dev.v1.ClockService`, test only)

Moves "now" in dev for end-to-end tests (implementation plan, "Making the
hard parts testable"). Registered only when `MOMENTUM_DEV_CLOCK=1`. RPCs:
GetTime, SetTime, AdvanceTime. No spec workflow uses it.

## Events and their consumers

| Event | Published by, when | Consumers and why |
| --- | --- | --- |
| identity.UserCreated | identity, first sign-in | rhythm (member names), step, momentum, cheer (time zone for "today" and day close), notify (time zone for reminders, names in pushes) |
| identity.UserUpdated | identity, name or time zone change | same as UserCreated |
| identity.UserDeleted | identity, DeleteAccount | rhythm (memberships, links; "A former member"), step (steps, rest days), momentum (scores; recap rows), cheer (cheers), voice (notes, audio), notify (devices, reminders) |
| rhythm.RhythmCreated | rhythm, CreateRhythm | step (tempo, membership, link), momentum (tile, tempo for the formula and rest days), notify (rhythm name) |
| rhythm.TempoChanged | rhythm, UpdateTempo | step (grading of new steps), momentum (rest days, end date, small step), notify (rhythm name) |
| rhythm.RhythmRemoved | rhythm, RemoveRhythm | step (refuse steps, drop links), momentum (drop tile), notify (drop reminder) |
| rhythm.MemberJoined | rhythm, JoinRhythm | step (membership, link, sharing filter), momentum (member rows, group momentum), cheer (who may cheer whom), notify (tell the other members) |
| rhythm.MemberLeft | rhythm, LeaveRhythm | step (membership, drop link), momentum (current members), cheer (stop cheers), notify (drop reminder) |
| rhythm.TempoOpened | rhythm, starter leaves a rhythm that still has members | notify (tell members anyone can take over) |
| rhythm.TempoTakenOver | rhythm, TakeOverTempo | notify (tell members "<Name> took over the tempo") |
| rhythm.RhythmEnded | rhythm, morning after the end date, or last member leaves | step (refuse new steps), momentum (build recaps), notify (tell members the recap is ready) |
| step.StepTaken | step, TakeStep | momentum (provisional score, squares, recap totals), notify (skip today's reminder) |
| step.StepUpdated | step, UpdateStep | momentum (recalculate the day) |
| step.StepRemoved | step, RemoveStep | momentum (recalculate the day), notify (reminder due again if no step is left) |
| step.RestDayTaken | step, TakeRestDay | momentum (freeze the day), notify (no reminder that day) |
| step.RestDayCancelled | step, CancelRestDay, or TakeStep on a rest day | momentum (unfreeze the day), notify (reminder due again) |
| momentum.DayClosed | momentum, day close after local midnight | step (yesterday's chain for today's gain) |
| cheer.HeartSent | cheer, SendHeart | notify (push to the receiver) |
| cheer.NudgeSent | cheer, SendNudge | notify (one push to the receiver) |
| voice.VoiceNoteTranscribed | voice, text saved | step (text on the step card), momentum (quote for the owner's recap) |
| voice.VoiceNoteDeleted | voice, DeleteVoiceNote or account deletion | step (drop the text), momentum (never quote it) |

Scheduled rest days publish no event. step and momentum read them from the
tempo.

## Workflow traceability

Each row is a step or rule in the spec and the RPCs and events that serve
it. "Client" means the web app does it without an RPC.

### Workflow 1: Sign in with Google and pick a first rhythm

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Landing page, Terms and Privacy links | client | |
| Continue with Google: create the account or sign in | IdentityService.SignInWithGoogle | UserCreated (new account) |
| New account opens Pick your first rhythm; existing account opens the map | SignInWithGoogle (`is_new_user`) | |
| Pick one of six rhythms; suggested tempos | client (suggested tempos are web app data) | |
| Build my <rhythm> rhythm opens workflow 2 | client | |
| A new account from an invite skips Pick your first rhythm | SignInWithGoogle (`is_new_user`, echoed `invite_code`) | |
| Session lasts past 15 minutes | IdentityService.RefreshSession | |
| Sign in as a test user in dev | IdentityService.DevSignIn | UserCreated |

### Workflow 2: Build a rhythm and set its tempo

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Name, small step, Light/Steady/Strong amounts, rest days, five picks | RhythmService.CreateRhythm (Tempo) | RhythmCreated |
| Sizes must increase; the − and + buttons stop at the neighbor | Tempo validation (`tempo.sizes_increase`); client | |
| Rest days: None, Up to 1 or 2 a week, Scheduled weekdays; default Up to 1 | Tempo.rest_days (RestDays) | |
| Daily nudge time, or none | NotifyService.SetReminder | |
| Start this rhythm: tile appears with today's square empty | CreateRhythm; RhythmService.ListRhythms; MomentumService.GetMomentumMap | RhythmCreated (momentum adds the tile) |
| Change a personal rhythm's tempo at any time; past steps keep their sizes | RhythmService.UpdateTempo | TempoChanged |
| Remove a rhythm (spec scope: "edit, remove") | RhythmService.RemoveRhythm | RhythmRemoved |

### Workflow 3: Read the Momentum Map

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Names, icons, kind, order, link icon | RhythmService.ListRhythms | |
| Overall score: the average of all rhythms' momentum | MomentumService.GetMomentumMap (`overall_momentum`) | |
| Tile: momentum, squares (35; the week view uses the last 7), status line, button | GetMomentumMap (RhythmScore) | built from StepTaken, StepUpdated, StepRemoved, RestDayTaken, RestDayCancelled, DayClosed (internal) |
| Status states: streak, "3 days off. Tiny step?", "Back on track · day 1", "3 steps today", rest day | RhythmScore: `streak`, `days_off`, `steps_today`, `rest_day_today` | |
| A day with several steps shows the largest size | Square.kind | |
| Shared tiles first, full width, 14 squares per member, "3 of 5 kept" | GetMomentumMap (MapTile.group); member names from ListRhythms | |
| + takes a step (workflow 4); check opens today's steps (workflow 5) | client | |

### Workflow 4: Take a step

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Sheet header: icon, momentum ring, name, date, momentum | MomentumService.GetRhythmDetail; ListRhythms | |
| "3 days off" note | GetRhythmDetail (`days_off`) | |
| Light/Steady/Strong, each with the momentum it adds | GetRhythmDetail (StepPreview) | |
| Strong counter with amount; distance rhythms enter the amount | TakeStep (`amount`); StepPreview formula inputs | |
| How hard was it to start; picks | TakeStepRequest `start`, `picks` | |
| Voice note: record, turn into text, play back, record again, delete | VoiceService.StartVoiceNote, CompleteVoiceNote, GetVoiceNote (poll), DeleteVoiceNote | VoiceNoteTranscribed, VoiceNoteDeleted |
| Take a step · +8 momentum | StepService.TakeStep (counts with `momentum_gain`) | StepTaken |
| Momentum bump: old to new score, gain, headline, this week's squares | GetRhythmDetail (before) + TakeStep response (gain, size) | |
| Tomorrow's small step: bigger after Easy, smaller after Okay or Hard | RhythmService.UpdateTempo (personal rhythm; see open questions) | TempoChanged |
| "Nudge me tomorrow at 7:00 PM" | NotifyService.SetReminder, ListReminders | |
| Undo on the message | StepService.RemoveStep | StepRemoved |
| Closing the sheet before Take a step saves nothing | client (a started voice note is deleted with DeleteVoiceNote) | |
| A retry makes one step | `request_id` on TakeStep | |

### Workflow 5: Tap a rhythm that is already done today

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Today's steps list: size, amount, time, start, picks, voice text, play | StepService.ListSteps; VoiceService.GetVoiceNote (playback URL) | |
| Summary: largest size and the day's gain | GetRhythmDetail (`largest_size_today`, `today_gain`) | |
| Add another step | StepService.TakeStep | StepTaken |
| Edit this step, Save changes | StepService.UpdateStep | StepUpdated |
| Remove this step; the last one returns the tile to + | StepService.RemoveStep | StepRemoved |
| A day earns one gain; extra steps add volume only; the day counts once for the streak | momentum formula on day totals; StepCount.`momentum_gain`, `day_amount` | StepTaken, StepUpdated, StepRemoved |
| No rest day on Another step or Edit | client; TakeRestDay refuses a day with steps | |

### Workflow 6: Take a planned rest day

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Take a planned rest day instead | StepService.TakeRestDay | RestDayTaken |
| Moon, dashed square, "Rest day · momentum held" | GetMomentumMap (`rest_day_today`, SQUARE_KIND_REST) | |
| Undo | StepService.CancelRestDay | RestDayCancelled |
| Tap the moon to take a step instead | StepService.TakeStep (replaces the rest day) | RestDayCancelled, StepTaken |
| Only on a day with no steps | TakeRestDay (FAILED_PRECONDITION) | |
| Weekly allowance; option hidden when used up | TakeRestDay (`rest_days_left_this_week`); RhythmScore.`rest_days_left_this_week` | |
| Scheduled rest days happen with no tap | Tempo.rest_days (SCHEDULED); momentum day close | DayClosed (outcome REST) |
| In a shared rhythm, a rest day holds own momentum but does not keep the group | MomentumService.GetGroupToday (MemberToday `rest_day_today`, `kept_today`) | |

### Momentum and streak rules

| Spec rule | RPCs | Events |
| --- | --- | --- |
| Formula at the end of each local day; fade, chain multiplier, volume factor, cap 100 | momentum day close (formula in `day_score.proto` comments) | DayClosed |
| Missed day halves the chain; rest day freezes everything | day close | DayClosed (outcome MISSED or REST) |
| A day is the person's local day in the saved time zone | `local_date` on TakeStep, TakeRestDay; time zone from identity | UserCreated, UserUpdated |
| Streak with rest days skipped | RhythmScore.`streak` | |
| Gain shown after a step: today's gain so far, rounded, at least +1 | StepCount.`momentum_gain` (client rounds) | |
| Shared: same formula graded by the shared tempo; keep rule; "counts for Priya" | StepCount.`keeps_rhythm`; GetGroupToday (`kept_today`) | StepTaken |
| Shared tempo's rest days apply to every member | Tempo.rest_days of the shared rhythm | |
| Group momentum is the average of current members; group run of days | GetGroupToday (`group_momentum`, `group_streak`) | MemberJoined, MemberLeft |
| Tests move the clock | dev.ClockService | |

### Workflow 7: Share a rhythm

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Share from a rhythm page or New rhythm; Set the tempo as starter | RhythmService.CreateRhythm (kind SHARED, optional `link_personal_rhythm_id`) | RhythmCreated |
| Name, step sizes, keep rule, end (date or Keep going) | Tempo `keep_rule`, `ends_on` | |
| What friends see: picks default on, voice off | Tempo.`share_picks_default`; CreateRhythm `sharing` | |
| Create invite | RhythmService.CreateInvite | |
| Invite screen preview card, Send invite, Copy | GetRhythm (`invite`); client share sheet | |
| List of who started, who joined, who has an invite | GetRhythm (members, `invite.pending_user_ids`) | |
| Join screen: inviter, name, rule, sizes, what they share | RhythmService.ResolveInvite | |
| "Link to your Running rhythm" switch, on by default | ListRhythms (personal rhythms with the same unit); JoinRhythm `link_personal_rhythm_id` | |
| Join the rhythm | RhythmService.JoinRhythm | MemberJoined |
| Group momentum and Your momentum cards | GetGroupToday; GetRhythmDetail | |
| Tempo row with who set it; only the starter sees Change | GetRhythm (TempoOwner, members' roles) | |
| Today list: size and amount or "Not yet today", 14 squares, "3 of 5 kept" | MomentumService.GetGroupToday | |
| A member's step details (picks, voice text if shared) | StepService.ListSteps (`user_id`, filtered by sharing) | |
| Heart for someone who stepped; can be taken back | CheerService.SendHeart, RemoveHeart, ListCheers | HeartSent |
| Nudge someone who has not; "Nudged."; one per day | CheerService.SendNudge, ListCheers | NudgeSent (notify pushes) |
| Take a step: "One step · counts in 2 rhythms" | StepService.TakeStep (one count per rhythm) | StepTaken |
| Linked step visible to the group at once | TakeStep counts; momentum updates from StepTaken | StepTaken |
| Shared tile on the map | GetMomentumMap (MapTile.group); ListRhythms | |
| Each member's sharing choices apply only to them | Member.sharing; JoinRhythm `sharing` | MemberJoined |

### Workflow 8: Invite links and sign-in routing

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Is the invite active | RhythmService.ResolveInvite (`invite.status`) | |
| Logged-out invite screen: inviter, name, rule, who is in, days left, Sign in to join | ResolveInvite (no session needed) | |
| Is the visitor logged in | IdentityService.GetCurrentUser (or RefreshSession) | |
| Already a member: straight to the rhythm page | ResolveInvite (`already_member`) | |
| Invite code survives Google sign-in | SignInWithGoogle (`invite_code` in, echoed out) | |
| New account from an invite skips Pick your first rhythm | SignInWithGoogle (`is_new_user`) then JoinRhythm | UserCreated, MemberJoined |
| Turned-off invite message | ResolveInvite (INVITE_STATUS_TURNED_OFF, `inviter`); RhythmService.DisableInvite | |

### Workflow 9: Tempo ownership and takeover

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Starter changes the tempo; members see it at once | RhythmService.UpdateTempo | TempoChanged |
| Members see "Tempo · set by <name>" and no Change | GetRhythm (TempoOwner, members) | |
| Starter leaves, with a confirmation | RhythmService.LeaveRhythm | MemberLeft, TempoOpened |
| "Tempo · open", "Alex left the rhythm", Take over | GetRhythm (TempoOwner state OPEN, `previous_starter_user_id`) | TempoOpened (notify) |
| First member to tap Take over becomes the starter; "<Name> took over" | RhythmService.TakeOverTempo | TempoTakenOver |
| While open, settings stay; no steps or streaks change | UpdateTempo refused while open | |
| A tempo change never regrades past steps | TempoChanged `occurred_at` applies from that instant | TempoChanged |
| Last member leaves: the rhythm ends and the recap is saved | LeaveRhythm | MemberLeft, RhythmEnded |

### Workflow 10: A shared rhythm ends

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| After the last day, it stops taking steps; tile reads "Complete · see your recap" | rhythm's end scheduler; ListRhythms (`state` ENDED); TakeStep refused | RhythmEnded |
| Recap: badge, dates, name, "kept the rhythm together on 51 of 62 days" | MomentumService.GetRecap; GetRhythm (name) | RhythmEnded |
| Four totals: group amount, your amount, your steps, your largest step | GetRecap | |
| Light/Steady/Strong split bar | GetRecap (`your_sizes`) | |
| "Starting got easier", only with 5 or more answers | GetRecap (`start_trend`) | |
| One quote from the member's own voice notes, only to them | GetRecap (`your_quote`) | VoiceNoteTranscribed, VoiceNoteDeleted |
| Crew table | GetRecap (`crew`); GetRhythm (names) | |
| Share recap | client share sheet | |
| Start the next one: same settings, new name, same crew suggested | GetRhythm (tempo, members); CreateRhythm; CreateInvite (`invite_user_ids`) | RhythmCreated |
| A linked personal rhythm keeps going with every step | links kept on RhythmEnded | |
| Keep going has no recap until its members end it | LeaveRhythm by the last member | RhythmEnded (LAST_MEMBER_LEFT) |
| Recap stays on the rhythm's page | GetRecap | |
| Members are told the recap is ready | notify | RhythmEnded |

### Privacy and sharing rules

| Spec rule | RPCs | Events |
| --- | --- | --- |
| Squares, sizes, amounts always shared in a shared rhythm | GetGroupToday; ListSteps | |
| Start difficulty never shared | ListSteps clears `start` for other members | |
| Picks shared if the membership allows | ListSteps filters by Member.sharing | MemberJoined |
| Voice text shared only if turned on | ListSteps filters by Member.sharing; GetVoiceNote is owner-only | |
| Other rhythms never shared | ListSteps counts limited to rhythms the reader is in | |
| Only Google id, name, email, photo | SignInWithGoogle; User | |
| Deleting the account deletes steps, notes, memberships; recaps say "A former member" | IdentityService.DeleteAccount | UserDeleted |
| Audio kept only until transcribed, unless chosen | CompleteVoiceNote `keep_audio`; TranscribeJob | |

### Platform notes

| Spec note | RPCs | Events |
| --- | --- | --- |
| Web push for nudges and reminders | NotifyService.GetPushConfig, RegisterPushDevice, UnregisterPushDevice | HeartSent, NudgeSent, StepTaken, StepRemoved |
| Me tab: profile, time zone, sign out | GetCurrentUser, UpdateProfile, SignOut | UserUpdated |

## Code generation

`make gen` runs `buf generate` with local plugins, pinned so builds are
reproducible:

| Plugin | Version | Pinned in |
| --- | --- | --- |
| protoc-gen-go | v1.36.12 | `go.mod` tool directive, run with `go tool` |
| protoc-gen-connect-go | v1.21.1 | `go.mod` tool directive |
| protoc-gen-es | 2.17.0 | `tools/package.json` and `tools/package-lock.json` |

Go goes to `gen/go/` (`github.com/SpencerPergande/momentum/gen/go/momentum/<service>/v1`
and `.../<service>v1connect`). TypeScript goes to `web/src/gen/`, including
`google/type` and `buf/validate`, because `@bufbuild/protobuf` ships only
`google/protobuf`. The web app must depend on `@bufbuild/protobuf` 2.17.0.
`make gen-check` fails if regeneration changes anything. `make proto-lint`
runs `buf lint` and `buf format -d --exit-code`.

## Differences from the tech stack

The tech stack's service table lists fewer RPCs and events. These were added
because a spec workflow or rule needs them:

- identity: `DevSignIn` (implementation plan), `RefreshSession` (the
  15-minute JWT), `DeleteAccount` (privacy rules), event `UserUpdated` (time
  zone and name changes reach step, momentum, cheer, rhythm and notify).
- rhythm: `RemoveRhythm` + `RhythmRemoved` (scope: "remove"),
  `TempoTakenOver` (workflow 9: "everyone sees <Name> took over"). rhythm
  also consumes UserCreated and UserUpdated for member names.
- step: `RestDayCancelled` (CancelRestDay and "take a step instead" must
  reach momentum). step also consumes RhythmCreated, RhythmRemoved,
  RhythmEnded, DayClosed, VoiceNoteDeleted and identity's events.
- momentum: `MomentumChanged` is left out: nothing consumes it in V0.
- cheer: `ListCheers` (the page must show hearts that can be taken back,
  and "Nudged").
- voice: `VoiceNoteDeleted`; `jobs.proto` for the voice-worker messages.
- notify: `GetPushConfig` (VAPID key), `ListReminders` (switch state).
  notify also consumes step and rest-day events (reminders only when no
  step yet), TempoTakenOver, RhythmCreated, TempoChanged, RhythmRemoved,
  MemberLeft and identity's events.
- dev: `ClockService` (implementation plan), an eighth package.
- Files: `cheer/v1/cheer.proto` and `notify/v1/reminder.proto` hold
  resources, per the rule that resources get their own files.
- Codegen: local pinned plugins instead of buf remote plugins.
- `TakeStepResponse` returns `step` with `counts` inside Step, so ListSteps
  carries sizes too.
