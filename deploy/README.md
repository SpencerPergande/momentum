# Deploy

How Momentum runs on Kubernetes: the dev platform on OrbStack, the Kustomize
manifests shared by dev and prod, and the Tilt dev loop.

```text
deploy/
  platform/                 cluster services, installed with Helm (dev) / Flux HelmReleases (prod, later)
    namespaces.yaml         momentum, data, platform (+ Pod Security labels)
    traefik/                values.yaml (shared) + values-dev.yaml
    cloudnative-pg/         CloudNativePG operator: values.yaml + values-dev.yaml
    postgres/               the `momentum-pg` Cluster (Kustomize): base/ + overlays/dev/
                            (dev sets instances and the local-path StorageClass; prod adds its own overlay)
    nats/                   NATS + JetStream: values.yaml + values-dev.yaml
    seaweedfs/              S3 object store: values.yaml + values-dev.yaml + secret-dev.yaml
  base/<svc>/               one directory per service (web, identity, rhythm): Deployment, Service, Ingress
  overlays/dev/             OrbStack overlay (namespace, hosts, env, dev-only ingress)
  overlays/prod/            prod skeleton (namespace, host placeholder, MOMENTUM_ENV=prod)
hack/
  dev-platform.sh           install/upgrade/uninstall the dev platform (pinned versions live here);
                            also creates the NATS stream and KV bucket
  dev-secrets.sh            generate the dev-only Secrets (DB passwords, JWT keys)
  check-prod-overlay.sh     CI check: the rendered prod overlay has no dev switches
  ko-build.sh               build a Go command into an image with ko, load it into Docker
  render-manifests.sh       render every kustomization, optionally validate with kubeconform
Tiltfile                    the dev loop
```

## Dev: bring it up

Needs OrbStack with Kubernetes enabled (kube context `orbstack`), plus `kubectl`,
`helm`, `tilt`, `ko` and Go. Every script and the Tiltfile refuse to run against
any other context. `hack/dev-platform.sh` can be overridden on purpose with
`MOMENTUM_ALLOW_OTHER_CONTEXT=1 MOMENTUM_KUBE_CONTEXT=<context>`; the Tiltfile has
no override.

```sh
make dev-up          # = tilt up: installs the platform, builds the services with ko, deploys, watches
make dev-ci          # = tilt ci: same, exits 0 once everything is Ready (~1.5 min from empty)
make dev-platform    # only (re)install the platform; idempotent, ~10 s when nothing changed
```

Then open **http://momentum.k8s.orb.local/**. If that does not connect (see
"Known gaps"), use **http://momentum.localhost/**: browsers and curl resolve
`*.localhost` to 127.0.0.1, where OrbStack also serves Traefik's port 80.

Health checks are reachable through the ingress too:
`curl http://momentum.localhost/healthz` prints `ok`, `/readyz` prints `ready`.

While `tilt up` runs, saving any Go file under `services/web`, `pkg`, or `go.mod`/
`go.sum` rebuilds the image with ko (about 1-2 s with a warm Go cache) and Tilt
rolls the Deployment. Editing a `deploy/platform/<component>` file re-runs just
that component's Helm upgrade. The Tilt UI groups resources under `platform` and
`app`.

## Dev: take it down

```sh
make dev-down            # = tilt down: removes the app; the platform keeps running
make dev-platform-down   # uninstalls every chart and removes the namespaces
                         # (momentum, data, platform), INCLUDING all Postgres,
                         # NATS and object-store data. Asks y/N on a terminal;
                         # otherwise needs FORCE=1 (FORCE=1 also skips the prompt).
```

The CloudNativePG CRDs stay installed after `dev-platform-down` (the chart keeps
them on purpose); the next install reuses them.

## Components and versions

Chart versions are pinned in `hack/dev-platform.sh`; image tags are pinned in each
`values.yaml` (or the manifest).

| Component | Namespace | Chart (repo) | Chart version | Image(s) |
| --- | --- | --- | --- | --- |
| Traefik (ingress) | `platform` | `traefik` (traefik.github.io/charts) | 42.4.1 | `traefik:v3.7.19` |
| CloudNativePG operator | `platform` | `cloudnative-pg` (cloudnative-pg.github.io/charts) | 0.29.2 | `ghcr.io/cloudnative-pg/cloudnative-pg:1.30.2` |
| Postgres cluster `momentum-pg` | `data` | (CNPG `Cluster`, `deploy/platform/postgres/base`) | n/a | `ghcr.io/cloudnative-pg/postgresql:17.12-202611160820-standard-trixie` |
| NATS + JetStream | `data` | `nats` (nats-io.github.io/k8s/helm/charts) | 2.15.3 | `nats:2.15.3-alpine`, `natsio/nats-server-config-reloader:0.25.0`, `natsio/nats-box:0.20.2` |
| SeaweedFS (S3) | `data` | `seaweedfs` (seaweedfs.github.io/seaweedfs/helm) | 4.54.0 | `chrislusf/seaweedfs:4.54` |
| web, identity, rhythm | `momentum` | (Kustomize `deploy/base/<svc>`) | n/a | built by ko on `cgr.dev/chainguard/static` pinned by digest in `hack/ko-build.sh` |

Dev sizing: Postgres 1 instance, 5Gi; NATS 1 server, 2Gi JetStream file store;
SeaweedFS 5Gi. All volumes use OrbStack's `local-path` StorageClass.

### Where things are

| What | In-cluster address | Credentials |
| --- | --- | --- |
| Postgres (read-write) | `momentum-pg-rw.data.svc:5432` | Secret `data/momentum-pg-app` (CNPG-generated, db `app`) |
| NATS | `nats://nats.data.svc:4222` | none in dev |
| S3 | `http://seaweedfs-all-in-one.data.svc:8333` | Secret `data/object-store-credentials` (dev-only keys) |
| Buckets | `voice-audio`, `pg-backups` | created by the chart's post-install/upgrade hook |

Handy checks:

```sh
kubectl --context orbstack get cluster -n data                       # "Cluster in healthy state"
kubectl --context orbstack -n data exec deploy/nats-box -- nats account info   # JetStream section
kubectl --context orbstack -n data exec deploy/seaweedfs-all-in-one -- sh -c 'echo s3.bucket.list | weed shell'
```

## Object store: why SeaweedFS, not MinIO

The tech stack named MinIO. As of November 2026 that is no longer a good choice:

- MinIO stopped publishing free community container images and binaries in
  October 2025 ("source only"), put the community edition into maintenance mode in
  December 2025, and the `minio/minio` GitHub repository is now **archived**
  (checked with `gh api repos/minio/minio`: `archived: true`). There is no
  maintained, freely available upstream image to pin; the paid product is AIStor.
- Third-party rebuilds (e.g. Chainguard's) exist but would track a dead codebase.

Alternatives considered:

| Option | Verdict |
| --- | --- |
| **SeaweedFS** | **Chosen.** Apache-2.0, very active (weekly releases), official Helm chart with an all-in-one mode (one pod: master + volume + filer + S3), built-in bucket creation and S3 identities. Good S3 API coverage for what we need (put/get/list, presigned URLs, lifecycle/TTL). |
| Garage | Lightweight and solid, but AGPL-3.0 and its Helm chart is not published to a chart repository (you install from the git tree), and bucket/key setup needs extra `garage` CLI steps. |
| RustFS | Apache-2.0 MinIO-compatible newcomer; only reached 1.0 recently, so too young for us today. Worth re-checking later. |
| Ceph RGW (Rook) | Production-grade but far too heavy for one dev node or a small RKE2 cluster. |

Services must treat the store as generic S3: endpoint, region, access key and
secret from the environment (`S3_ENDPOINT`, `S3_REGION`, `AWS_ACCESS_KEY_ID`,
`AWS_SECRET_ACCESS_KEY` in `object-store-credentials`), path-style addressing.
Then swapping the backend later only changes `deploy/platform`.

Verified in dev: unsigned requests get `AccessDenied`; signed requests with the dev
keys can list both buckets and put/get/delete objects.

## Per-service databases and secrets

One CNPG `Cluster` (`momentum-pg`) hosts one database per service, each owned by
its own login role, so a service can only touch its own data. The installed
operator (1.30) has the `Database` and `DatabaseRole` CRDs, so both are declarative
(no bootstrap SQL, no `managed.roles`). Per service, in
`deploy/platform/postgres/base/databases/<svc>.yaml`: a `DatabaseRole` and a
`Database` (owner = the role, `retain` reclaim policies, so deleting the manifest
never drops data).

Secrets are not committed. `hack/dev-secrets.sh` (run by `hack/dev-platform.sh
secrets`, and by the `postgres` component first) creates them once and reuses
them on later runs:

| Secret | Namespace | Keys | Used by |
| --- | --- | --- | --- |
| `identity-pg-role`, `rhythm-pg-role` | `data` | `username`, `password` (basic-auth) | the CNPG `DatabaseRole` |
| `identity-db`, `rhythm-db` | `momentum` | `DATABASE_URL` | the service's `DATABASE_URL` env |
| `momentum-jwt-private` | `momentum` | `MOMENTUM_JWT_PRIVATE_KEY` (Ed25519 PEM) | identity only |
| `momentum-jwt-public` | `momentum` | `MOMENTUM_JWT_PUBLIC_KEY` (PEM) | identity and rhythm |

`DATABASE_URL` is `postgres://<svc>:<password>@momentum-pg-rw.data.svc:5432/<svc>?sslmode=require`.
The JWT private key is a separate Secret so that only identity's Deployment
references it. Prod: SOPS-encrypted Secrets with the same names and keys.
Deleting the `momentum-jwt-*` Secrets and re-running the script rotates the key
(all sessions end).

## Events and the dev clock (NATS)

`hack/dev-platform.sh nats` creates, only when missing: the JetStream stream
`MOMENTUM_EVENTS` (subjects `momentum.>`, file storage, 1 replica, 7-day age
limit) and the KV bucket `dev-clock`. Check with
`kubectl --context orbstack -n data exec deploy/nats-box -- nats stream ls` and
`... nats kv ls`.

## Environment per service

| Variable | web | identity | rhythm | Where |
| --- | --- | --- | --- | --- |
| `MOMENTUM_ADDR` | `:8080` | `:8080` | `:8080` | base |
| `NATS_URL` | | `nats://nats.data.svc:4222` | same | base |
| `DATABASE_URL`, `MOMENTUM_JWT_PUBLIC_KEY` | | Secrets | Secrets | base |
| `MOMENTUM_JWT_PRIVATE_KEY` | | Secret | | base |
| `MOMENTUM_ENV` | dev / prod | dev / prod | dev / prod | overlays |
| `MOMENTUM_DEV_CLOCK=1` | dev | dev | dev | dev overlay |
| `MOMENTUM_DEV_AUTH=1` | | dev | | dev overlay |
| `MOMENTUM_COOKIE_SECURE` | | `false` dev, `true` prod | | overlays |

The prod overlay sets no `MOMENTUM_DEV_*` variable and has no `/momentum.dev.`
route. `hack/check-prod-overlay.sh` (CI, and `make dev-render`) fails if that
changes, or if a Deployment lacks `MOMENTUM_ENV=prod`.

## Routing

Connect calls are POSTs to `/momentum.<name>.v1.<Service>/<Method>`. Ingress
`Prefix` paths match whole path segments, so a bare `/momentum.identity.v1.`
prefix would match nothing; each Ingress lists the full proto service names
instead: identity `IdentityService`, rhythm `RhythmService`, and (dev overlay
only, `dev-ingress.yaml`) `momentum.dev.v1.DevAuthService` and
`momentum.dev.v1.ClockService`, both to identity. When a package gains a
service (for example rhythm's `StepService` is in `momentum.step.v1`, a
separate package and service), add a path to that Ingress. `/` stays on web.

## Trusted client IP (ResolveInvite rate limit)

- **Dev:** nothing to configure. The Traefik entry point has no
  `forwardedHeaders.trustedIPs`, so Traefik drops any client-sent
  `X-Forwarded-For` and sets it to the real peer. On OrbStack that peer can be
  the Docker/LB gateway address, so every dev request may share one IP; fine for
  dev, but the rate limit then acts per machine. (Not verified against the
  running cluster in this change.)
- **Prod (Cloudflare Tunnel -> Traefik):** `cloudflared` is the peer Traefik
  sees. Cloudflare puts the client address in `CF-Connecting-IP` and appends it
  to `X-Forwarded-For`. Needed:
  1. Add the `cloudflared` pod network to the entry point's
     `forwardedHeaders.trustedIPs` (RKE2: a `HelmChartConfig` for the bundled
     Traefik), so Traefik keeps the header cloudflared passes instead of
     replacing it.
  2. Nothing else may reach Traefik directly (NetworkPolicy or no public
     LoadBalancer), or a client could set the header itself.
  3. rhythm must read the same header: `CF-Connecting-IP` is the reliable one
     (one address, set by Cloudflare, not by the client); `X-Forwarded-For` is a
     list whose first entry is the client. Decide in `pkg/server` and keep this
     doc in step. Alternative: a Traefik rate-limit middleware on
     `/momentum.rhythm.v1.RhythmService/ResolveInvite`.

## Adding a service

Example: `identity`, a Connect RPC service.

1. `cp -r deploy/base/web deploy/base/identity` and rename `web` to `identity`
   everywhere (names, `app.kubernetes.io/name` label and selector, container,
   image `momentum/identity`). Set `app.kubernetes.io/component: api`.
2. In its `ingress.yaml`, replace the `/` path with one `Prefix` path per proto
   service, for example `/momentum.identity.v1.IdentityService` (see "Routing").
   The longest prefix wins, so these beat web's catch-all `/`.
3. Keep the Service annotation
   `traefik.ingress.kubernetes.io/service.serversscheme: h2c` so Traefik talks
   HTTP/2 to the pod (Connect streaming and gRPC need it; `pkg/server` serves h2c).
4. Add `- ../../base/identity` to the `resources` of both overlays, plus a
   `MOMENTUM_ENV` patch for its Deployment in each. The host patch targets every
   Ingress, so it needs no change.
5. In the `Tiltfile`: add the name to `OPTIONAL_SERVICES` and its Ingress objects
   to `SERVICE_OBJECTS`. A service whose `services/<name>/cmd/server` directory
   is missing is skipped with a log line, so `tilt up` works before its code
   exists. A database service also needs `databases/<svc>.yaml` and a loop entry
   in `hack/dev-secrets.sh`.
6. `make dev-render` and `tilt ci` must pass.

## Design notes

- **Same manifests for dev and prod.** Our manifests use only core Kubernetes
  objects and plain `networking.k8s.io/v1` Ingress (class `traefik`), which RKE2's
  bundled Traefik serves. Prod adds `deploy/overlays/prod` for host, replicas and
  image digests; it does not install our Traefik chart.
- **Images without a registry.** OrbStack's Kubernetes uses the same Docker engine
  as the host. `hack/ko-build.sh` builds with `KO_DOCKER_REPO=ko.local` (load into
  the local daemon), then tags the result with Tilt's `$EXPECTED_REF`. Tilt detects
  the `orbstack` cluster and skips the push. Tags are `tilt-<hash>`, never
  `:latest` (Kubernetes would try to pull `:latest`), and the manifests use
  `imagePullPolicy: IfNotPresent`.
- **No live_update file sync.** ko images are distroless (no shell, no `tar`), and
  the pod runs with a read-only root filesystem, so Tilt cannot sync files into the
  container. A full ko rebuild takes 1-2 s and Tilt's rollout takes a few more, so
  we rebuild instead of syncing. A `preStop` sleep (native, no shell needed) plus
  `maxUnavailable: 0` keep the app reachable during each rollout (checked: 0 errors
  across a `kubectl rollout restart` under a ~7 req/s curl loop).
- **Pod Security.** `momentum` enforces `restricted`; `data` and `platform`
  enforce `baseline` and warn on `restricted`. The only remaining warning is
  `nats-box` (a debug pod whose entrypoint needs root), which you will see in
  the NATS install output.
- **Idempotency.** `hack/dev-platform.sh` is `kubectl apply` plus
  `helm upgrade --install --wait` with pinned versions, using `--repo` so it never
  edits your Helm repo list. If a previous run was interrupted and left a release
  `pending-*`, it rolls that release back first.

## CI

`.github/workflows/ci.yaml` runs on pull requests and pushes to `main`:

- **go**: `make check` (lint and unit tests) and `make itest` (Go version from `go.mod`, module
  and build cache via `actions/setup-go`).
- **proto**: `buf lint` and `buf breaking --against '.git#branch=main'`, skipped
  until a root `buf.yaml` (v2, `modules: - path: proto`) exists (and `breaking`
  skipped until `origin/main` has that file).
- **manifests**: `hack/check-prod-overlay.sh` (no `MOMENTUM_DEV_*`, no `/momentum.dev.`
  route, `MOMENTUM_ENV=prod` on every Deployment), and `hack/render-manifests.sh --validate` renders every
  `deploy/overlays/*` and `deploy/platform/*` kustomization and validates them,
  plus the plain platform manifests, with kubeconform against Kubernetes 1.36
  (CRDs from the datree CRDs-catalog).

Third-party actions are pinned to full commit SHAs, permissions are `contents: read`,
and a new push to a PR cancels its previous run.

## Prod hardening TODO

- `data` and `platform` namespaces enforce only the `baseline` Pod Security level
  (`momentum` enforces `restricted`).
- No NetworkPolicies yet; every pod can reach every other pod.
- The committed SeaweedFS dev secret (`seaweedfs/secret-dev.yaml`) must never be
  reused for prod; prod credentials come from SOPS-encrypted Secrets.

## Known gaps

- **`momentum.k8s.orb.local` could not be verified from the agent's shell.** DNS
  resolves (OrbStack answers `192.168.138.3`), but every connection from that
  process to OrbStack's bridge network (`192.168.138.0/23`, even plain Docker
  container IPs) failed with "no route to host". The most likely cause is
  macOS's Local Network privacy setting for that terminal app, not the cluster.
  The same Traefik answers on `localhost:80`, and
  `curl -H 'Host: momentum.k8s.orb.local' http://localhost/` returns the page, so
  the Ingress rule is correct. If the `.orb.local` URL does not load in your
  browser, use `http://momentum.localhost/`.
- Health endpoints are public through the ingress. That is useful in dev; in prod
  we may want to block `/healthz` and `/readyz` at the edge. Prod should not route
  `/healthz` and `/readyz` publicly (probes use the pod port directly).
- No TLS in dev (Traefik's `websecure` port is open but has no certificate).
  Prod TLS comes with RKE2/cert-manager.
- No Postgres backups yet (the `pg-backups` bucket is ready for the Barman Cloud
  plugin).
- Observability (metrics, dashboards) is not set up; the charts' Prometheus
  integrations are turned off.
- The prod overlay is a skeleton (placeholder host, no TLS, replicas, image digests
  or Secrets); Flux HelmReleases do not exist yet; `values.yaml` files are written
  so Flux can reuse them.
- Still open from `docs/contracts.md` "Needs infra" (phase 4b, voice): the
  `VOICE_JOBS` work-queue stream (`voicejobs.>`), and SeaweedFS presigned POST
  uploads with a `content-length-range` policy on `voice-audio` plus CORS for the
  app's origin.
