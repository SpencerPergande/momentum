# Momentum API contracts (V0)

Every interface between the web app and the services, and between services,
is protobuf in `proto/`. There are seven services, each with Connect RPCs
and NATS JetStream events, plus a dev-only package with two test services.
This page lists each service, its RPCs and events, who consumes each event,
who may call each RPC, and which RPCs and events serve each workflow in the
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
- IDs are UUID strings. Invite codes are random URL-safe strings of at
  least 8 characters (48 bits).
- A local day is `google.type.Date`, in the account's time zone. An instant
  is `google.protobuf.Timestamp`. A reminder time is `google.type.TimeOfDay`.
  A rest weekday is `google.type.DayOfWeek`.
- Every `google.type.Date` input carries the same CEL rule, id `date.valid`:
  year 2000 to 9999, month 1 to 12, and a day that exists in that month
  (leap years included). protovalidate has no shared rules for message
  fields, so the rule is repeated on each field; `pkg/contracts` tests it.
- Time zones are IANA names. identity checks them with `time.LoadLocation`
  and answers INVALID_ARGUMENT for an unknown name.
- Strict midnight: a step counts for the local calendar day it is taken
  on. TakeStep, TakeRestDay, UpdateStep and RemoveStep act only on the
  caller's current local day.
- Weeks are ISO weeks, Monday to Sunday, in the person's local days.
- Inputs are checked with protovalidate annotations, enforced by one shared
  interceptor. Rules that need server state (today's date, membership, the
  rhythm's kind) are checked by the service and documented on the field.
- List RPCs take `page_size` and `page_token` and return `next_page_token`.
  GetMomentumMap is not paged: a person is in at most 50 active rhythms.
- Removed fields are reserved by number and name. Field numbers are never
  reused.
- Inside `momentum.momentum.v1` and `momentum.dev.v1`, other Momentum
  packages are written with a leading dot (`.momentum.step.v1.StepSize`),
  because protobuf would otherwise look inside `momentum.momentum`.

**Events.** Each event is a protobuf message. It is published to the subject
`momentum.<service>.v1.<Event>` on the `MOMENTUM_EVENTS` stream, with the
message's full name in a header. Every event has `event_id` (UUID, also the
`Nats-Msg-Id`) and `occurred_at`. Consumers are durable and skip event IDs
they have already handled. Services that write state publish through an
outbox in the same transaction. Events carry no picks and no voice text,
except `VoiceNoteTranscribed`, which carries the text.

**Sessions.** identity sets a 15-minute access JWT cookie and a 30-day
refresh token cookie. A shared Go interceptor checks the JWT on every RPC
not marked "anyone" in the authorization table.

**The formula.** One Go package, `pkg/momentumcalc` (written in phase
3), holds the momentum formula: gain, chain multiplier, volume factor,
fade, chain halving and rest days. step uses it to compute today's gain in
the TakeStep response, deriving the chain from its own steps and rest days.
momentum uses it for scores and day close. The formula is never written
twice, and step never waits for day close.

**The group day.** Each member's step counts on that member's own local
day. A shared rhythm's group day for a date D closes when the last current
member's local midnight after D passes. `kept_today_count`, `group_streak`
and the end of a shared rhythm all use this rule.

## Services at a glance

| Service | RPCs | Publishes | Consumes |
| --- | --- | --- | --- |
| identity | SignInWithGoogle, RefreshSession, GetCurrentUser, UpdateProfile, SignOut, DeleteAccount | UserCreated, UserUpdated, UserDeleted | none |
| rhythm | CreateRhythm, GetRhythm, ListRhythms, UpdateTempo, RemoveRhythm, CreateInvite, ResolveInvite, DisableInvite, JoinRhythm, LeaveRhythm, TakeOverTempo, EndRhythm | RhythmCreated, TempoChanged, RhythmRemoved, MemberJoined, MemberLeft, RhythmEnded | UserCreated, UserUpdated, UserDeleted |
| step | TakeStep, UpdateStep, RemoveStep, ListSteps, TakeRestDay, CancelRestDay | StepTaken, StepUpdated, StepRemoved, RestDayTaken, RestDayCancelled | UserCreated, UserUpdated, UserDeleted, RhythmCreated, TempoChanged, RhythmRemoved, MemberJoined, MemberLeft, RhythmEnded, VoiceNoteTranscribed, VoiceNoteDeleted |
| momentum | GetMomentumMap, GetRhythmDetail, GetGroupToday, GetRecap | DayClosed | UserCreated, UserUpdated, UserDeleted, RhythmCreated, TempoChanged, RhythmRemoved, MemberJoined, MemberLeft, RhythmEnded, StepTaken, StepUpdated, StepRemoved, RestDayTaken, RestDayCancelled, VoiceNoteTranscribed, VoiceNoteDeleted |
| cheer | SendHeart, RemoveHeart, SendNudge, ListCheers | HeartSent, NudgeSent | UserCreated, UserUpdated, UserDeleted, MemberJoined, MemberLeft, RhythmEnded |
| voice | StartVoiceNote, CompleteVoiceNote, GetVoiceNote, DeleteVoiceNote | VoiceNoteTranscribed, VoiceNoteDeleted | UserDeleted (and TranscribeResult from voice-worker) |
| notify | GetPushConfig, RegisterPushDevice, UnregisterPushDevice, SetReminder, ListReminders | none | UserCreated, UserUpdated, UserDeleted, RhythmCreated, TempoChanged, RhythmRemoved, MemberJoined, MemberLeft, RhythmEnded, StepTaken, StepRemoved, RestDayTaken, RestDayCancelled, HeartSent, NudgeSent |
| dev (test only) | DevAuthService: DevSignIn. ClockService: GetTime, SetTime, AdvanceTime | none | none |

## Services

### identity (`momentum.identity.v1.IdentityService`)

Signs people in with Google. Owns users, sessions and time zones. It also
hosts the two dev services when their flags are set.

| RPC | What it does |
| --- | --- |
| SignInWithGoogle | Verifies a Google ID token, finds or creates the user, sets cookies. Returns `is_new_user` and echoes `invite_code`. |
| RefreshSession | Trades the refresh cookie for a new access JWT. |
| GetCurrentUser | Returns the signed-in user. |
| UpdateProfile | Changes name or time zone. |
| SignOut | Revokes the refresh token and clears cookies. |
| DeleteAccount | Deletes the account. Publishes UserDeleted. |

### rhythm (`momentum.rhythm.v1.RhythmService`)

Owns rhythms, tempos, memberships, links, invites and tempo ownership. Keeps
members' names and photos from identity's events. A person can be in at
most 50 active rhythms.

| RPC | What it does |
| --- | --- |
| CreateRhythm | Builds a personal or shared rhythm with its tempo. For shared, the caller becomes the starter (MemberJoined with role STARTER follows RhythmCreated), and a personal rhythm can be linked. A shared rhythm needs a keep rule. |
| GetRhythm | One rhythm with tempo, tempo owner, members (current and former) and the caller's own links. Current members also get the active invite. |
| ListRhythms | The caller's rhythms, shared first, active and ended. |
| UpdateTempo | Changes name, icon and tempo. Starter only for shared rhythms; refused while the tempo is open. |
| RemoveRhythm | Deletes a personal rhythm and its links. |
| CreateInvite | Makes the active invite of a shared rhythm (starter only). |
| ResolveInvite | Public. Returns the slim `InvitePreview` (no IDs): status, starter's display name and, for an active invite, the rhythm's name, icon, unit, step sizes, keep rule, end date, days left, picks default and members' names and photos. Also `already_member` (and the rhythm ID only then). Rate limited. |
| DisableInvite | Turns an invite off (starter only). |
| JoinRhythm | Joins through an active invite, with sharing choices and an optional link. |
| LeaveRhythm | Leaves a shared rhythm. If the starter leaves, the tempo opens. If the last member leaves, the rhythm ends. |
| TakeOverTempo | Makes the caller the starter of a rhythm whose tempo is open. Exactly one of two racing callers wins. |
| EndRhythm | Tempo holder ends a Keep going rhythm: sets `ends_on` to the group's current day, so it ends when that day closes. |

UserDeleted runs the LeaveRhythm logic for every shared rhythm the person
was in: MemberLeft, the tempo opens if they were the starter, and
RhythmEnded if they were the last member.

### step (`momentum.step.v1.StepService`)

Owns steps, rest days and grading. It grades each step in every rhythm it
counts in (the rhythm it was taken in and every linked rhythm), and
computes today's gain with `pkg/momentumcalc` from its own data. It filters
other members' steps by their sharing choices and never shows them the
owner's personal rhythm IDs: another reader sees `Step.rhythm_id` as the
shared rhythm and only that rhythm's count.

| RPC | What it does |
| --- | --- |
| TakeStep | Records a step for today and returns it with one count per rhythm (size, keeps_rhythm, today's gain, day amount). Replaces a rest day on the same day. |
| UpdateStep | Changes the answers of one of today's steps and regrades it under the tempo in force when it was taken. |
| RemoveStep | Deletes one of today's steps (Undo, Remove this step). |
| ListSteps | Steps in one rhythm over a date range, the caller's or another member's (filtered). |
| TakeRestDay | Plans today as a rest day. Refused if the day has a step or this ISO week's allowance is used. Returns the days left this week. |
| CancelRestDay | Undoes a tapped rest day. |

A voice note ID on a step is attached as text only when
VoiceNoteTranscribed arrives with the same `user_id` as the step, so a step
never shows someone else's note.

After RemoveRhythm, a step taken in the removed personal rhythm that also
counted in a shared rhythm stays, and its owner sees `rhythm_id` as that
shared rhythm. A step with no rhythm left is deleted.

### momentum (`momentum.momentum.v1.MomentumService`)

Owns day scores, chains, streaks, squares, group momentum and recaps. It
builds everything from events. Every 15 minutes (and at once when the dev
clock moves) it closes each rhythm-day whose local midnight has passed,
applies the formula, and publishes DayClosed. It has only read RPCs.

| RPC | What it does |
| --- | --- |
| GetMomentumMap | Overall score, and one tile per rhythm: the caller's score, 35 squares, streak, days off, steps today, rest-day state and allowance; for shared rhythms, the group rows too. |
| GetRhythmDetail | The caller's score in one rhythm, plus the step sheet's preview gains for Light, Steady and Strong. |
| GetGroupToday | A shared rhythm's group momentum, group streak, "3 of 5 kept", the group day and whether it has closed, and each member's row with 14 squares. |
| GetRecap | The caller's recap of an ended shared rhythm. |

### cheer (`momentum.cheer.v1.CheerService`)

Owns hearts and nudges between current members of an active shared rhythm.
Enforces one heart and one nudge per sender, receiver and day. It learns
every membership, the starter's included, from MemberJoined and MemberLeft,
and stops cheers on RhythmEnded.

| RPC | What it does |
| --- | --- |
| SendHeart | Sends a heart. Publishes HeartSent. |
| RemoveHeart | Takes a heart back. |
| SendNudge | Sends a nudge. Publishes NudgeSent. A second nudge the same day returns ALREADY_EXISTS. |
| ListCheers | Hearts and nudges the caller sent or received in a rhythm on one day. |

### voice (`momentum.voice.v1.VoiceService`)

Owns voice notes, their text, and audio retention. The browser uploads
audio straight to object storage with an S3 presigned POST: the policy
fixes the key and content type, allows 1 byte to 4 MB, and expires after 5
minutes. The app stops recording at 2 minutes, and the worker refuses audio
over 125 seconds. voice queues a `TranscribeJob` on the `VOICE_JOBS` stream
(subject `voicejobs.transcribe`). The voice-worker runs whisper.cpp,
deletes the audio unless it is kept, and answers with a `TranscribeResult`
(subject `voicejobs.result`). These two messages are in `voice/v1/jobs.proto`
and are internal to voice. Audio is never shared: only its owner can play
it. Other members get only the text, through ListSteps, when the owner
shares voice notes.

| RPC | What it does |
| --- | --- |
| StartVoiceNote | Creates a note and returns the presigned POST (URL, form fields, size and duration limits). |
| CompleteVoiceNote | Marks the upload done (with duration and keep_audio) and queues transcription. |
| GetVoiceNote | The caller's own note: status, text, and a playback URL if the audio exists. Polled until READY. |
| DeleteVoiceNote | Deletes a note, its text and its audio. |

### notify (`momentum.notify.v1.NotifyService`)

Owns push subscriptions and daily reminders. Sends a push for each nudge
and heart, and when a shared rhythm's recap is ready. A once-a-minute
scheduler sends each reminder at its local time, only if that rhythm has
no step and no rest day yet that day. It keeps memberships from rhythm's
events only to check SetReminder and to drop reminders; it sends no push
for joins or tempo changes, because the spec shows those only in the app.

| RPC | What it does |
| --- | --- |
| GetPushConfig | Returns the VAPID public key. |
| RegisterPushDevice | Saves this browser's push subscription. |
| UnregisterPushDevice | Removes a push subscription. |
| SetReminder | Sets or clears the daily nudge time for one rhythm. |
| ListReminders | The caller's reminders. |

### dev (`momentum.dev.v1`, test only)

Two services for end-to-end tests (implementation plan, "Making the hard
parts testable"). No spec workflow uses them.

- `DevAuthService.DevSignIn` signs in as a named test user. identity
  registers it only when `MOMENTUM_DEV_AUTH=1`.
- `ClockService` (GetTime, SetTime, AdvanceTime) moves "now". identity
  registers it only when `MOMENTUM_DEV_CLOCK=1`, and is the only writer of
  one NATS KV key, bucket `dev-clock`, key `now`. With the flag, every
  service's `pkg/clock` watches that key, so one fake time reaches all seven
  services. Schedulers (day close, rhythm end, reminders) also run at once
  on each change.
- With `MOMENTUM_ENV=prod`, every service refuses to start if any
  `MOMENTUM_DEV_*` flag is set. The prod ingress does not route
  `/momentum.dev.*` (see Needs infra).

## Authorization

"Anyone" means no session is needed. "Signed in" means any valid session.
"Member" means a current member of the rhythm; "former member" means
someone who was a member and left, or whose rhythm ended. "Starter" means
the current tempo holder. "Owner" means the person the resource belongs to.
Everything else returns PERMISSION_DENIED (or NOT_FOUND where the resource
must not be revealed).

| RPC | Who may call |
| --- | --- |
| IdentityService.SignInWithGoogle | Anyone |
| IdentityService.RefreshSession | Anyone with a refresh-token cookie |
| IdentityService.GetCurrentUser | Signed in |
| IdentityService.UpdateProfile | Signed in (own profile) |
| IdentityService.SignOut | Anyone (clears cookies; revokes the token if present) |
| IdentityService.DeleteAccount | Signed in (own account) |
| RhythmService.CreateRhythm | Signed in; `link_personal_rhythm_id` must be the caller's own personal rhythm |
| RhythmService.GetRhythm | Owner of a personal rhythm; member or former member of a shared rhythm (former members get no invite and no others' sharing choices) |
| RhythmService.ListRhythms | Signed in (own rhythms only) |
| RhythmService.UpdateTempo | Owner of a personal rhythm; starter of a shared rhythm |
| RhythmService.RemoveRhythm | Owner of the personal rhythm |
| RhythmService.CreateInvite | Starter |
| RhythmService.ResolveInvite | Anyone (rate limited per client IP: 10 a minute, 100 a day) |
| RhythmService.DisableInvite | Starter |
| RhythmService.JoinRhythm | Signed in, with an active invite code; the link must be the caller's own personal rhythm with the same unit |
| RhythmService.LeaveRhythm | Member |
| RhythmService.TakeOverTempo | Member, while the tempo is open |
| RhythmService.EndRhythm | Starter (tempo holder) only, Keep going rhythms only |
| StepService.TakeStep | Owner of the personal rhythm, or member of the active shared rhythm |
| StepService.UpdateStep | Owner of the step (today's steps only) |
| StepService.RemoveStep | Owner of the step (today's steps only) |
| StepService.ListSteps, own steps (`user_id` empty or the caller) | Owner of the personal rhythm; member or former member of the shared rhythm |
| StepService.ListSteps, another member (`user_id` set) | Member or former member of the shared rhythm `rhythm_id`, which the other person is or was in; results filtered by that person's sharing choices, no start difficulty, only the shared rhythm's count |
| StepService.TakeRestDay | Owner of the personal rhythm, or member of the shared rhythm |
| StepService.CancelRestDay | Owner of the rest day |
| MomentumService.GetMomentumMap | Signed in (own rhythms only) |
| MomentumService.GetRhythmDetail | Owner of the personal rhythm, or member of the shared rhythm |
| MomentumService.GetGroupToday | Member or former member of the shared rhythm |
| MomentumService.GetRecap | Member or former member of the ended shared rhythm (`your_quote` only from the caller's own notes) |
| CheerService.SendHeart, SendNudge | Member, to another current member of the same active rhythm |
| CheerService.RemoveHeart | Sender of the heart |
| CheerService.ListCheers | Member (only cheers the caller sent or received) |
| VoiceService.StartVoiceNote | Signed in |
| VoiceService.CompleteVoiceNote, GetVoiceNote, DeleteVoiceNote | Owner of the note |
| NotifyService.GetPushConfig | Anyone |
| NotifyService.RegisterPushDevice, UnregisterPushDevice | Signed in (own devices) |
| NotifyService.SetReminder | Owner of the personal rhythm, or member of the shared rhythm |
| NotifyService.ListReminders | Signed in (own reminders) |
| dev.DevAuthService.DevSignIn | Anyone, dev only (`MOMENTUM_DEV_AUTH=1`) |
| dev.ClockService.* | Anyone, dev only (`MOMENTUM_DEV_CLOCK=1`) |

## Events and their consumers

| Event | Published by, when | Consumers and why |
| --- | --- | --- |
| identity.UserCreated | identity, first sign-in | rhythm (member names), step, momentum, cheer (time zone for "today" and day close), notify (time zone for reminders, names in pushes) |
| identity.UserUpdated | identity, name or time zone change | same as UserCreated |
| identity.UserDeleted | identity, DeleteAccount | rhythm (runs the leave logic for each shared rhythm; memberships, links; "A former member"), step (steps, rest days), momentum (scores; recap rows), cheer (cheers), voice (notes, audio), notify (devices, reminders) |
| rhythm.RhythmCreated | rhythm, CreateRhythm | step (tempo, link), momentum (tile, tempo for the formula and rest days), notify (rhythm name, owner of a personal rhythm) |
| rhythm.TempoChanged | rhythm, UpdateTempo or EndRhythm | step (grading of new steps), momentum (rest days, end date, small step), notify (rhythm name) |
| rhythm.RhythmRemoved | rhythm, RemoveRhythm | step (refuse steps, drop links), momentum (drop tile), notify (drop reminder) |
| rhythm.MemberJoined | rhythm, JoinRhythm, and for the starter right after RhythmCreated | step (membership, link, sharing filter), momentum (member rows, group momentum), cheer (who may cheer whom), notify (membership for SetReminder; no push) |
| rhythm.MemberLeft | rhythm, LeaveRhythm or account deletion | step (membership, drop link), momentum (current members), cheer (stop cheers), notify (drop reminder) |
| rhythm.RhythmEnded | rhythm, when the last day closes for every member (end date or EndRhythm), or when the last member leaves | step (refuse new steps), momentum (build recaps), cheer (stop cheers), notify (push "your recap is ready") |
| step.StepTaken | step, TakeStep | momentum (provisional score, squares, recap totals), notify (skip today's reminder) |
| step.StepUpdated | step, UpdateStep | momentum (recalculate today) |
| step.StepRemoved | step, RemoveStep | momentum (recalculate today), notify (reminder due again if no step is left) |
| step.RestDayTaken | step, TakeRestDay | momentum (freeze the day), notify (no reminder that day) |
| step.RestDayCancelled | step, CancelRestDay, or TakeStep on a rest day | momentum (unfreeze the day), notify (reminder due again) |
| momentum.DayClosed | momentum, day close after local midnight | no service; end-to-end tests wait for it after moving the clock, and the day-close lag alert watches it |
| cheer.HeartSent | cheer, SendHeart | notify (push to the receiver) |
| cheer.NudgeSent | cheer, SendNudge | notify (one push to the receiver) |
| voice.VoiceNoteTranscribed | voice, text saved | step (text on the step card, only if `user_id` matches the step's owner), momentum (quote for the owner's recap) |
| voice.VoiceNoteDeleted | voice, DeleteVoiceNote or account deletion | step (drop the text), momentum (never quote it) |

Scheduled rest days publish no event. step and momentum read them from the
tempo. The open tempo after a starter leaves publishes no event of its own:
MemberLeft carries `was_starter`, and the app reads the tempo owner from
GetRhythm.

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
| Sign in as a test user in dev | dev.DevAuthService.DevSignIn | UserCreated |

### Workflow 2: Build a rhythm and set its tempo

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Name, small step, Light/Steady/Strong amounts, rest days, five picks | RhythmService.CreateRhythm (Tempo) | RhythmCreated |
| Sizes must increase; the − and + buttons stop at the neighbor | Tempo validation (`tempo.sizes_increase`); client | |
| Rest days: None, Up to 1 or 2 a week, Scheduled weekdays; default Up to 1 | Tempo.rest_days (RestDays); weeks are ISO weeks | |
| Daily nudge time, or none | NotifyService.SetReminder | |
| Start this rhythm: tile appears with today's square empty | CreateRhythm; RhythmService.ListRhythms; MomentumService.GetMomentumMap | RhythmCreated (momentum adds the tile) |
| Change a personal rhythm's tempo at any time; past steps keep their sizes | RhythmService.UpdateTempo | TempoChanged |
| Remove a rhythm (spec scope: "edit, remove") | RhythmService.RemoveRhythm | RhythmRemoved |

### Workflow 3: Read the Momentum Map

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Names, icons, kind, order, link icon | RhythmService.ListRhythms | |
| Overall score: the average of all rhythms' momentum | MomentumService.GetMomentumMap (`overall_momentum`) | |
| Tile: momentum, squares (last 5 weeks, or this ISO week from Monday), status line, button | GetMomentumMap (RhythmScore) | built from StepTaken, StepUpdated, StepRemoved, RestDayTaken, RestDayCancelled |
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
| Voice note: record, turn into text, play back, record again, delete | VoiceService.StartVoiceNote (presigned POST), CompleteVoiceNote, GetVoiceNote (poll, owner playback), DeleteVoiceNote | VoiceNoteTranscribed, VoiceNoteDeleted |
| Take a step · +8 momentum | StepService.TakeStep (counts with `momentum_gain` from `pkg/momentumcalc`) | StepTaken |
| The step counts on today's local date (strict midnight) | TakeStep refuses any other `local_date` | |
| Momentum bump: old to new score, gain, headline, this week's squares | GetRhythmDetail (before) + TakeStep response (gain, size) | |
| Tomorrow's small step: bigger after Easy, smaller after Okay or Hard | RhythmService.UpdateTempo (personal rhythm; see open question 1) | TempoChanged |
| "Nudge me tomorrow at 7:00 PM" | NotifyService.SetReminder, ListReminders | |
| Undo on the message | StepService.RemoveStep | StepRemoved |
| Closing the sheet before Take a step saves nothing | client (a started voice note is deleted with DeleteVoiceNote) | |
| A retry makes one step | `request_id` on TakeStep | |

### Workflow 5: Tap a rhythm that is already done today

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Today's steps list: size, amount, time, start, picks, voice text, play | StepService.ListSteps; VoiceService.GetVoiceNote (owner playback URL) | |
| Summary: largest size and the day's gain | GetRhythmDetail (`largest_size_today`, `today_gain`) | |
| Add another step | StepService.TakeStep | StepTaken |
| Edit this step, Save changes | StepService.UpdateStep (today's steps) | StepUpdated |
| Remove this step; the last one returns the tile to + | StepService.RemoveStep (today's steps) | StepRemoved |
| A day earns one gain; extra steps add volume only; the day counts once for the streak | `pkg/momentumcalc` on day totals; StepCount.`momentum_gain`, `day_amount` | StepTaken, StepUpdated, StepRemoved |
| No rest day on Another step or Edit | client; TakeRestDay refuses a day with steps | |

### Workflow 6: Take a planned rest day

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Take a planned rest day instead | StepService.TakeRestDay | RestDayTaken |
| Moon, dashed square, "Rest day · momentum held" | GetMomentumMap (`rest_day_today`, SQUARE_KIND_REST) | |
| Undo | StepService.CancelRestDay | RestDayCancelled |
| Tap the moon to take a step instead | StepService.TakeStep (replaces the rest day) | RestDayCancelled, StepTaken |
| Only on a day with no steps | TakeRestDay (FAILED_PRECONDITION) | |
| Weekly allowance (ISO week, Monday start); option hidden when used up | TakeRestDay (`rest_days_left_this_week`); RhythmScore.`rest_days_left_this_week` | |
| Scheduled rest days happen with no tap | Tempo.rest_days (SCHEDULED); momentum day close | DayClosed (outcome REST) |
| In a shared rhythm, a rest day holds own momentum but does not keep the group | MomentumService.GetGroupToday (MemberToday `rest_day_today`, `kept_today`) | |

### Momentum and streak rules

| Spec rule | RPCs | Events |
| --- | --- | --- |
| Formula at the end of each local day; fade, chain multiplier, volume factor, cap 100 | `pkg/momentumcalc`, used by momentum's day close (formula in `day_score.proto` comments) | DayClosed |
| Missed day halves the chain; rest day freezes everything | day close | DayClosed (outcome MISSED or REST) |
| A day is the person's local day in the saved time zone; strict midnight | `local_date` on TakeStep, TakeRestDay; time zone from identity | UserCreated, UserUpdated |
| Streak with rest days skipped | RhythmScore.`streak` | |
| Gain shown after a step: today's gain so far, rounded, at least +1 | StepCount.`momentum_gain` (client rounds) | |
| Shared: same formula graded by the shared tempo; keep rule; "counts for Priya" | StepCount.`keeps_rhythm`; GetGroupToday (`kept_today`) | StepTaken |
| Shared tempo's rest days apply to every member | Tempo.rest_days of the shared rhythm | |
| Group momentum is the average of current members; group run of days, each member on their own local day | GetGroupToday (`group_momentum`, `group_streak`, `group_day`, `group_day_closed`) | MemberJoined, MemberLeft |
| Tests move the clock | dev.ClockService | |

### Workflow 7: Share a rhythm

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Share from a rhythm page or New rhythm; Set the tempo as starter | RhythmService.CreateRhythm (kind SHARED, optional `link_personal_rhythm_id`) | RhythmCreated, MemberJoined (starter) |
| Name, step sizes, keep rule (required), end (date or Keep going) | Tempo `keep_rule`, `ends_on` | |
| What friends see: picks default on, voice text off | Tempo.`share_picks_default`; CreateRhythm `sharing` | |
| Create invite | RhythmService.CreateInvite | |
| Invite screen preview card, Send invite, Copy | GetRhythm (`invite`); client share sheet | |
| List of who started and who joined | GetRhythm (members) | |
| List of who has an invite but has not joined | not supported (open question 2) | |
| Join screen: inviter, name, rule, sizes, what they share | RhythmService.ResolveInvite (InvitePreview) | |
| "Link to your Running rhythm" switch, on by default | ResolveInvite (`unit`); ListRhythms (personal rhythms with the same unit); JoinRhythm `link_personal_rhythm_id` | |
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
| Is the invite active | RhythmService.ResolveInvite (`preview.status`) | |
| Logged-out invite screen: inviter, name, rule, who is in, days left, Sign in to join | ResolveInvite (no session; names and photos only, no IDs) | |
| Is the visitor logged in | IdentityService.GetCurrentUser (or RefreshSession) | |
| Already a member: straight to the rhythm page | ResolveInvite (`already_member`, `member_rhythm_id`) | |
| Invite code survives Google sign-in | SignInWithGoogle (`invite_code` in, echoed out) | |
| New account from an invite skips Pick your first rhythm | SignInWithGoogle (`is_new_user`) then JoinRhythm | UserCreated, MemberJoined |
| Turned-off invite message: "Ask <starter> for a new link" | ResolveInvite (status TURNED_OFF and `starter_name` only); RhythmService.DisableInvite | |

### Workflow 9: Tempo ownership and takeover

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| Starter changes the tempo; members see it at once | RhythmService.UpdateTempo | TempoChanged |
| Members see "Tempo · set by <name>" and no Change | GetRhythm (TempoOwner, members) | |
| Starter leaves, with a confirmation | RhythmService.LeaveRhythm | MemberLeft (`was_starter`) |
| "Tempo · open", "Alex left the rhythm", Take over | GetRhythm (TempoOwner state OPEN, `previous_starter_user_id`) | |
| First member to tap Take over becomes the starter; "<Name> took over" | RhythmService.TakeOverTempo; others see it in GetRhythm (TempoOwner state TAKEN_OVER) | |
| While open, settings stay; no steps or streaks change | UpdateTempo and EndRhythm refused while open | |
| A tempo change never regrades past steps | TempoChanged `occurred_at` applies from that instant | TempoChanged |
| Last member leaves: the rhythm ends and the recap is saved | LeaveRhythm | MemberLeft, RhythmEnded |
| A deleted account leaves its rhythms the same way | IdentityService.DeleteAccount | UserDeleted, then MemberLeft, RhythmEnded |

### Workflow 10: A shared rhythm ends

| Spec step or rule | RPCs | Events |
| --- | --- | --- |
| After the last day ends (the last member's local midnight), it stops taking steps; tile reads "Complete · see your recap" | rhythm's end check; ListRhythms (`state` ENDED); TakeStep refused | RhythmEnded |
| Recap: badge, dates, name, "kept the rhythm together on 51 of 62 days" | MomentumService.GetRecap; GetRhythm (name) | RhythmEnded |
| Four totals: group amount, your amount, your steps, your largest step | GetRecap | |
| Light/Steady/Strong split bar | GetRecap (`your_sizes`) | |
| "Starting got easier", only with 5 or more answers | GetRecap (`start_trend`) | |
| One quote from the member's own voice notes, only to them | GetRecap (`your_quote`) | VoiceNoteTranscribed, VoiceNoteDeleted |
| Crew table | GetRecap (`crew`); GetRhythm (names) | |
| Share recap | client share sheet | |
| Start the next one: same settings, new name, same crew suggested | GetRhythm (tempo, members); CreateRhythm; CreateInvite; client share sheet (crew suggestion is the share text; open question 2) | RhythmCreated |
| A linked personal rhythm keeps going with every step | links kept on RhythmEnded | |
| Keep going: the starter ends it | RhythmService.EndRhythm | TempoChanged, then RhythmEnded (ENDED_BY_STARTER) |
| Keep going also ends when the last member leaves | LeaveRhythm by the last member | RhythmEnded (LAST_MEMBER_LEFT) |
| Recap stays on the rhythm's page | GetRecap (former members allowed) | |
| Members are told the recap is ready | notify | RhythmEnded |

### Privacy and sharing rules

| Spec rule | RPCs | Events |
| --- | --- | --- |
| Squares, sizes, amounts always shared in a shared rhythm | GetGroupToday; ListSteps | |
| Start difficulty never shared | ListSteps clears `start` for other members | |
| Picks shared if the membership allows | ListSteps filters by Member.sharing | MemberJoined |
| Voice notes shared only if turned on (text only) | ListSteps filters by Member.sharing; GetVoiceNote is owner-only | |
| Other rhythms never shared, linked or not | ListSteps shows others only the shared rhythm's ID and count; GetRhythm shows only the caller's own links | |
| Visitors with an invite link see the minimum | ResolveInvite returns InvitePreview with no IDs | |
| Only Google id, name, email, photo | SignInWithGoogle; User | |
| Deleting the account deletes steps, notes, memberships; recaps say "A former member" | IdentityService.DeleteAccount | UserDeleted |
| Audio kept only until transcribed, unless chosen | CompleteVoiceNote `keep_audio`; TranscribeJob | |

### Platform notes

| Spec note | RPCs | Events |
| --- | --- | --- |
| Web push for nudges and reminders | NotifyService.GetPushConfig, RegisterPushDevice, UnregisterPushDevice | HeartSent, NudgeSent, StepTaken, StepRemoved |
| Me tab: profile, time zone, sign out | GetCurrentUser, UpdateProfile, SignOut | UserUpdated |

## Decided

Answers from the owner, 2026-11-28. The contracts follow them.

1. **A shared rhythm's day.** Each member's own local day. A step counts
   on the member's local day. The group's day (`kept_today_count`,
   `group_streak`, and the "morning after" end of a shared rhythm) closes
   when the last member's local midnight passes.
2. **Steps just after midnight.** Strict midnight: a step counts for the
   local calendar day it is taken on, with no grace period. Steps for past
   days are not supported. The spec offers Edit and Remove only from
   Today's steps, so UpdateStep and RemoveStep also act only on today's
   steps.
3. **Week start.** Monday (ISO week), for rest-day allowances and the
   "this week" view.
4. **Ending Keep going rhythms.** The starter (current tempo holder) can
   end it with EndRhythm, which leads to RhythmEnded, the recap and Start
   the next one. It also ends when the last member leaves.

Decided by the lead in phase 3 (2026-11-29). The owner can change these
in the phase 3 review.

5. **Momentum shown before today's first step.** RhythmScore.`momentum` is
   0.9 × yesterday's closed momentum until the first step of the day, and
   yesterday's value on a rest day. A step never lowers the number shown.
6. **When a day closes.** momentum closes a day 2 minutes after the user's
   local midnight, once all of its event consumers have caught up.
7. **"About ten days sooner."** Daily Strong steps reach 100 on day 21.
   Daily Steady steps only come closer and closer to 100, so the spec's
   comparison is with the month that brings Steady to about 94.

## Open questions for the owner

Each has a proposed default. The contracts implement the default; say if
you want a change.

1. **Tomorrow's small step in a shared rhythm.** Only the starter can
   change a shared tempo. Proposed default: in a shared rhythm the choice
   changes the member's linked personal rhythm if there is one, and is
   hidden otherwise. In a personal rhythm it calls UpdateTempo.
2. **"Who has an invite but has not joined" and "the same crew suggested".**
   An invite link goes out through the phone's share sheet, so the app
   cannot know who received it. Proposed default: the invite list shows
   the starter and joined members only, and Start the next one fills the
   share text with the previous crew's names. `invite_user_ids` was
   dropped, so no invitee event is needed.
3. **Changing sharing choices after joining.** No RPC does this. Proposed
   default: not in V0; a member leaves and joins again to change them.
4. **Several steps on one day in a rhythm with no unit.** Proposed
   default: the day's largest size sets the volume factor (Light 0.85,
   Steady 1, Strong 1.2).
5. **Word step sizes such as "part of one" or "a paragraph".** Tempo
   stores only amounts. Proposed default: add three optional label strings
   to Tempo (`light_label`, `steady_label`, `strong_label`) before phase 2;
   until then the web app shows its preset words.
6. **Rest day in a linked rhythm.** Proposed default: a rest day belongs to
   one rhythm only and is not copied to linked rhythms.
7. **Voice notes shared with members.** Proposed default: text only. Audio
   is never shared, even when kept, because a member playback path would
   need voice to track memberships and sharing.
8. **Removing a member, and a member limit.** The spec's own open questions.
   Proposed default: no removal by the starter in V0; at most 5 members per
   shared rhythm (JoinRhythm returns RESOURCE_EXHAUSTED beyond that), which
   fits the tile.

## Needs infra

Changes outside `proto/` that these contracts assume. The infra agent owns
them.

- The prod ingress must not route `/momentum.dev.*`. Only the dev overlay
  routes it, to identity.
- The prod overlay sets `MOMENTUM_ENV=prod` on every service. A CI check
  fails if the prod overlay sets any `MOMENTUM_DEV_*` variable.
- The dev overlay sets `MOMENTUM_DEV_AUTH=1` and `MOMENTUM_DEV_CLOCK=1`,
  and dev NATS has the KV bucket `dev-clock`.
- ResolveInvite's rate limit needs the real client IP: Traefik must pass a
  trusted `X-Forwarded-For` to rhythm (or apply a Traefik rate-limit
  middleware on `/momentum.rhythm.v1.RhythmService/ResolveInvite`).
- The `VOICE_JOBS` work-queue stream takes subjects `voicejobs.>`.
- SeaweedFS must accept S3 presigned POST uploads with a
  `content-length-range` policy on bucket `voice-audio`, and its CORS
  must allow POST from the app's origin.

## Differences from the tech stack

The tech stack's service table lists other RPCs and events. These changes
follow from spec workflows and the review:

- identity: `RefreshSession` (the 15-minute JWT), `DeleteAccount` (privacy
  rules), event `UserUpdated` (time zone and name changes). `DevSignIn`
  moved to `momentum.dev.v1.DevAuthService`.
- rhythm: `RemoveRhythm` + `RhythmRemoved` (scope: "remove"), `EndRhythm`
  (owner's decision). `TempoOpened` dropped: no service consumes it now
  that notify sends no push for it; MemberLeft carries `was_starter`.
  MemberJoined is also published for the starter.
- step: `RestDayCancelled` (CancelRestDay and "take a step instead" must
  reach momentum). step no longer consumes DayClosed: it computes the
  chain from its own data with `pkg/momentumcalc`.
- momentum: `MomentumChanged` dropped: nothing consumes it. DayClosed has
  no service consumer in V0.
- cheer: `ListCheers` (hearts that can be taken back, "Nudged"). cheer
  consumes MemberJoined, MemberLeft and RhythmEnded, not only MemberLeft.
- voice: `VoiceNoteDeleted`; `jobs.proto` for the voice-worker messages;
  presigned POST instead of an upload URL.
- notify: `GetPushConfig` (VAPID key), `ListReminders` (switch state).
  notify sends no push for MemberJoined, TempoOpened or tempo takeover.
- dev: `ClockService` and `DevAuthService` (implementation plan).
- Files: `cheer/v1/cheer.proto`, `notify/v1/reminder.proto` and
  `dev/v1/dev_auth_service.proto` hold resources or services of their own.
- Codegen: local pinned plugins instead of buf remote plugins.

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
