# Momentum

Some things are good for us but hard to start. Momentum keeps us moving in the
right direction. Build your first rhythm and start taking steps today.

Momentum is a phone-first web app for building a daily rhythm out of small
steps, alone or with friends.

## Documents

- [V0 spec](https://claude.ai/artifact/1rMtQBkgqDs4H3pLkvTuR3): workflows, vocabulary, momentum formula
- [Tech stack](https://claude.ai/artifact/35AokfuvYx7X6hwifiJURm): services, contracts, environments, compute
- [Implementation plan](https://claude.ai/artifact/TBwUCFPSJkNhQVU3Q2EiXJ): phases, subagents, test plan
- [Design canvas](https://claude.ai/artifact/PrGtTTRokJ9YKLxKtpxYQ2): every screen

## Layout

```text
buf.yaml     buf workspace (lint STANDARD, breaking FILE), deps in buf.lock
buf.gen.yaml code generation (make gen)
proto/       API contracts: momentum/<service>/v1, see docs/contracts.md
gen/go/      generated Go code (committed)
tools/       pinned protoc-gen-es for make gen
pkg/         shared Go packages: clock, config, server, contracts (validation tests)
services/    one folder per service (web for now)
web/         React app, from phase 2 (web/src/gen: generated TypeScript, committed)
deploy/      Kustomize base and overlays (dev on OrbStack, prod on RKE2)
docs/        contracts.md: services, RPCs, events, workflow traceability
```

Contracts: `make gen` regenerates code (needs buf, Go and Node),
`make gen-check` fails on stale generated code, `make proto-lint` runs
`buf lint` and `buf format`.

## Working on it

```sh
make check   # gofmt, go vet, staticcheck, unit tests
make itest   # integration tests (needs Docker)
make help    # every target
```

The whole repository is one Go module, `github.com/SpencerPergande/momentum`.
