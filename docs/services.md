# Service conventions

Every Go service in `services/` follows these rules, so that the services, the web app, and the deploy manifests fit together. `docs/contracts.md` defines the API. This file defines how each service runs.

## Layout

- The entry point is `services/<name>/cmd/server/main.go`.
- The service code goes in `services/<name>/internal/`.
- SQL migrations go in `services/<name>/migrations/`, numbered `0001_<what>.sql`. The service runs them at startup.
- ko builds the image from `./services/<name>/cmd/server`.

## Network

- Each service listens on port 8080. It serves Connect RPC over HTTP/1.1 and h2c, plus `/healthz` and `/readyz` from `pkg/server`.
- The Kubernetes Service for each one is named `<name>`, in the `momentum` namespace, on port 80.
- The ingress routes `/momentum.<name>.v1.*` to the `<name>` service, and `/` to `web`. In dev only, it also routes `/momentum.dev.v1.*` to `identity`.
- The browser calls everything on one origin, so no service needs CORS.

## Environment variables

| Variable | Who reads it | Meaning |
|---|---|---|
| `MOMENTUM_ENV` | all | `dev` or `prod`. If the value is `prod` and any `MOMENTUM_DEV_*` variable is set, the service refuses to start. |
| `DATABASE_URL` | services with a database | Postgres URL for the service's own database. Each service has its own database and role. |
| `NATS_URL` | all except web | The NATS server, for example `nats://nats.data.svc:4222`. |
| `MOMENTUM_JWT_PRIVATE_KEY` | identity | An Ed25519 private key in PEM format, which signs access tokens. |
| `MOMENTUM_JWT_PUBLIC_KEY` | all except web | The matching public key in PEM format, which verifies access tokens. |
| `MOMENTUM_COOKIE_SECURE` | identity | `true` in prod. `false` in dev, because dev runs on plain HTTP. |
| `MOMENTUM_DEV_AUTH` | identity | `1` registers `DevAuthService`. Dev only. |
| `MOMENTUM_DEV_CLOCK` | all | `1` uses the fake time from the NATS KV bucket `dev-clock`, and identity registers `ClockService`. Dev only. |

## Sessions

- The access token is a 15-minute EdDSA JWT in the cookie `momentum_access`. The cookie is `HttpOnly`, `SameSite=Lax`, and `Path=/`.
- The refresh token is random and opaque, in the cookie `momentum_refresh`, with `Path=/momentum.identity.v1.IdentityService/`. identity stores only its SHA-256 hash.
- The JWT `sub` claim is the user ID. The `tz` claim is the user's IANA time zone.
- `pkg/auth` gives a Connect interceptor that checks the cookie. It puts the user in the context, and it lets the RPCs that `docs/contracts.md` marks "Anyone" run without a session.

## Events

- A service writes each event to its own `outbox` table in the same transaction as the change. `pkg/outbox` publishes the rows to the JetStream stream `MOMENTUM_EVENTS`, with the subject `momentum.<service>.v1.<Event>`.
- Consumers use durable consumers named `<consumer-service>-<event>`. A handler must be idempotent (safe to run twice), keyed on the event ID.
- `pkg/events` holds the publish and subscribe helpers.
- Each event type has its own durable consumer, so events of different types can arrive in any order. If a handler needs data that has not arrived yet (for example a `StepTaken` before the `RhythmCreated` of its rhythm), it returns an error, and JetStream delivers the event again later.

## Momentum days

These rules apply to step and momentum. Both services use `pkg/momentumcalc` for every momentum number, so that the gain that TakeStep shows is the gain that the day closes with.

- Each service keeps every user's current time zone from `UserCreated` and `UserUpdated`. The local day of a user is the date in that zone, read from the service clock (`pkg/clock`, which follows the dev clock in dev).
- A person's first day in a rhythm is the local date of `RhythmCreated.occurred_at` (or `MemberJoined.occurred_at`) in their time zone. Days before it do not count.
- Each service keeps the tempo history of each rhythm from `RhythmCreated` and `TempoChanged`, as a `momentumcalc.History`. A version starts at the event's `occurred_at`. The tempo just before a day closes decides that day's scheduled rest days (`History.On`).
- A step's size and keep result use the tempo at the moment the step is taken (`History.At(taken_at)`). A tempo change never regrades a step.
- The volume of a day uses the tempo of the day's latest step: the total amount and that tempo's small step with a unit, or the largest size without one.
- To compute a state, a service fills a `momentumcalc.Record` and calls `Through` or `Today`. It does not write the formula again.
- momentum closes the day D of a user in a rhythm when the service clock is at least 2 minutes past the end of D in the user's zone (`Date.End`). Before each close run, momentum makes sure that its step-event consumers have no pending messages, so that a late `StepTaken` is never left out. A closed day never changes.
- momentum runs the close check every minute, and in dev also on each dev clock change.
