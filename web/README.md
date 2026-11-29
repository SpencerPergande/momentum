# Momentum web app

React 19, Vite, TypeScript and Connect-ES v2. It talks to the services on the same origin, with cookies (`credentials: "include"`). TanStack Query holds server data. A small router in `src/router.tsx` handles the paths. The CSS is plain, with tokens for light and dark mode in `src/styles.css`.

## Commands

You need Node 22 or later. Run these from the repository root.

| Command | What it does |
| --- | --- |
| `make web-install` | Installs the pinned dependencies with `npm ci`. |
| `make web-dev` | Starts Vite on http://localhost:5173. It sends every `/momentum.*` RPC to `http://momentum.localhost`, the dev cluster (`make dev-up`). Set `MOMENTUM_API` to use another address. |
| `make web-build` | Builds the app into `services/web/internal/static/dist`. |
| `make web-test` | Runs the component tests (Vitest and Testing Library). |
| `make web-check` | Runs lint, typecheck and tests. CI runs this. |

## How the Go service embeds the app

`services/web/internal/static` embeds `dist/` with `go:embed`. Only `dist/.gitkeep` is committed. The build output is in `.gitignore`.

- On a fresh clone, `go build ./...` works without Node. `dist/` has no `index.html`, so `static.Dist()` serves the one-page placeholder in `static/placeholder/`.
- Run `make web-build` before you build the image when you want the real app. Vite empties `dist/` and writes the build there. It also copies `public/.gitkeep` back, so the embed pattern always matches a file.

## Generated code

`src/gen/` comes from `make gen` (protoc-gen-es 2.17.0, pinned in `tools/package.json`). Do not edit it. `@bufbuild/protobuf` here is pinned to the same version.

## Sessions and Dev sign-in

- On an `Unauthenticated` error, the transport calls `IdentityService/RefreshSession` once. If that works, it sends the call again. Calls that fail at the same time share one refresh.
- Continue with Google shows on the screen, but it is turned off until the OAuth client exists.
- Dev sign-in calls `momentum.dev.v1.DevAuthService/DevSignIn`. The form shows in a Vite dev server, in a build made with `VITE_DEV_AUTH=1`, or when the server has `DevAuthService`. The app checks for the service with an empty request: input validation refuses it with `InvalidArgument`, and a server without the service gives a different error.

## Routes

| Path | Screen |
| --- | --- |
| `/` | Landing page with sign-in when signed out. The map (the list of rhythms) when signed in. |
| `/first` | Pick your first rhythm. |
| `/new?t=<template>` | Set the tempo, filled in from a suggested tempo (`prayer`, `running`, `chores`, `reading`, `journal`, `custom`). |
| `/i/<code>` (or `/join/<code>`) | Invite link. It calls `ResolveInvite`. |
