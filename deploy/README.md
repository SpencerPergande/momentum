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
  base/<svc>/               one directory per service: Deployment, Service, Ingress
  overlays/dev/             OrbStack overlay (namespace, host, labels)
hack/
  dev-platform.sh           install/upgrade/uninstall the dev platform (pinned versions live here)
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
make dev-up          # = tilt up: installs the platform, builds web with ko, deploys, watches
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
| web | `momentum` | (Kustomize `deploy/base/web`) | n/a | built by ko on `cgr.dev/chainguard/static` pinned by digest in `hack/ko-build.sh` |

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

## Per-service databases (phase 2)

One CNPG `Cluster` (`momentum-pg`) hosts one database per service, each owned by
its own role, so a service can only touch its own data. CloudNativePG 1.30 manages
both declaratively. For a service `identity`:

1. A Secret with the role's password (`kubernetes.io/basic-auth`, keys `username`
   and `password`), in `data`. Dev: a checked-in dev Secret like
   `seaweedfs/secret-dev.yaml`; prod: SOPS-encrypted via Flux.
2. A `DatabaseRole` (`postgresql.cnpg.io/v1`, `spec.cluster.name: momentum-pg`,
   `spec.name: identity`, `login: true`, `passwordSecret.name: <that secret>`).
   (On older operators the same thing is `Cluster.spec.managed.roles`.)
3. A `Database` (`spec.cluster.name: momentum-pg`, `spec.name: identity`,
   `spec.owner: identity`, `databaseReclaimPolicy: retain`).
4. The service's Deployment (namespace `momentum`) gets `DATABASE_URL` /
   `PG*` env from a copy of the credentials in `momentum` (Secrets cannot be read
   across namespaces), pointing at `momentum-pg-rw.data.svc:5432/identity`.

Put these under `deploy/platform/postgres/base/` (`databases/<svc>.yaml`) so they ship
with the cluster. Backups to the `pg-backups` bucket (Barman Cloud plugin) are a
later step.

## Adding a service

Example: `identity`, a Connect RPC service.

1. `cp -r deploy/base/web deploy/base/identity` and rename `web` to `identity`
   everywhere (names, `app.kubernetes.io/name` label and selector, container,
   image `momentum/identity`). Set `app.kubernetes.io/component: api`.
2. In its `ingress.yaml`, replace the `/` path with one `Prefix` path per proto
   service, for example `/momentum.identity.v1.IdentityService`. Ingress `Prefix`
   matching works on whole path segments, so use the full service name; a bare
   `/momentum.identity.v1.` prefix would not match. The longest prefix wins, so
   these beat web's catch-all `/`.
3. Keep the Service annotation
   `traefik.ingress.kubernetes.io/service.serversscheme: h2c` so Traefik talks
   HTTP/2 to the pod (Connect streaming and gRPC need it; `pkg/server` serves h2c).
4. Add `- ../../base/identity` to `deploy/overlays/dev/kustomization.yaml`. The
   host patch there targets the `web` Ingress by name; add the same host patch
   for `identity` (or turn it into a patch that targets every Ingress once there
   are several).
5. In the `Tiltfile`: `go_service('identity', './services/identity/cmd/server', ['services/identity'])`
   and a `k8s_resource('identity', objects=['identity:ingress'], labels=['app'], resource_deps=[...])`
   (add `'postgres'`/`'nats'` to `resource_deps` if it needs them).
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
- **manifests**: `hack/render-manifests.sh --validate` renders every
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
- The prod overlay and Flux HelmReleases do not exist yet; `values.yaml` files are
  written so Flux can reuse them.
