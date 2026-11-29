#!/usr/bin/env bash
# Install or upgrade the Momentum dev platform on OrbStack's Kubernetes.
#
#   hack/dev-platform.sh                 # everything, in dependency order
#   hack/dev-platform.sh traefik nats    # only the named components
#   hack/dev-platform.sh --down          # uninstall everything (destroys data!);
#                                        # asks y/N on a TTY, else needs FORCE=1
#
# Components: namespaces traefik cnpg secrets postgres nats seaweedfs
#
# Idempotent: every step is `kubectl apply` or `helm upgrade --install` with a
# pinned chart version, so running it again is a no-op apart from Helm
# recording a new revision.
#
# Safety: it only ever talks to the kube context in MOMENTUM_KUBE_CONTEXT
# (default "orbstack") and refuses any other.
set -euo pipefail

CONTEXT="${MOMENTUM_KUBE_CONTEXT:-orbstack}"
if [[ "$CONTEXT" != "orbstack" && "${MOMENTUM_ALLOW_OTHER_CONTEXT:-}" != "1" ]]; then
  echo "refusing to run against kube context '$CONTEXT' (dev platform is for orbstack only)" >&2
  exit 1
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PLATFORM="$ROOT/deploy/platform"

# ---------------------------------------------------------------------------
# Pinned chart versions. Image tags are pinned in each values.yaml.
# Keep in sync with the table in deploy/README.md.
# ---------------------------------------------------------------------------
TRAEFIK_REPO=https://traefik.github.io/charts
TRAEFIK_CHART_VERSION=42.4.1
CNPG_REPO=https://cloudnative-pg.github.io/charts
CNPG_CHART_VERSION=0.29.2
NATS_REPO=https://nats-io.github.io/k8s/helm/charts
NATS_CHART_VERSION=2.15.3
SEAWEEDFS_REPO=https://seaweedfs.github.io/seaweedfs/helm
SEAWEEDFS_CHART_VERSION=4.54.0

TIMEOUT="${MOMENTUM_PLATFORM_TIMEOUT:-10m}"

kc() { kubectl --context "$CONTEXT" "$@"; }
hc() { helm --kube-context "$CONTEXT" "$@"; }
log() { printf '==> %s\n' "$*"; }

# A run interrupted mid-upgrade (Ctrl-C, Tilt restart) can leave a release in a
# pending-* state that blocks every later upgrade. Roll it back so the next
# upgrade can proceed.
unstick_release() {
  local release=$1 ns=$2 status
  status=$(hc list -n "$ns" --pending --filter "^${release}\$" -o yaml 2>/dev/null | sed -n 's/^ *status: //p' | head -1) || true
  case "$status" in
    pending-install)
      log "release $release stuck in $status; uninstalling so it can be reinstalled"
      hc uninstall "$release" -n "$ns" --wait --timeout "$TIMEOUT"
      ;;
    pending-upgrade|pending-rollback)
      log "release $release stuck in $status; rolling back to the last good revision"
      hc rollback "$release" -n "$ns" --wait --timeout "$TIMEOUT"
      ;;
  esac
}

# helm_install RELEASE NAMESPACE REPO CHART VERSION VALUES_DIR
# Uses --repo so no `helm repo add` (no changes to the user's Helm config).
helm_install() {
  local release=$1 ns=$2 repo=$3 chart=$4 version=$5 dir=$6
  unstick_release "$release" "$ns"
  log "helm upgrade --install $release ($chart $version) in $ns"
  hc upgrade --install "$release" "$chart" \
    --repo "$repo" --version "$version" \
    --namespace "$ns" \
    --values "$dir/values.yaml" \
    --values "$dir/values-dev.yaml" \
    --wait --wait-for-jobs --timeout "$TIMEOUT"
}

do_namespaces() {
  log "namespaces"
  kc apply -f "$PLATFORM/namespaces.yaml"
}

do_traefik() {
  helm_install traefik platform "$TRAEFIK_REPO" traefik "$TRAEFIK_CHART_VERSION" "$PLATFORM/traefik"
}

do_cnpg() {
  helm_install cnpg platform "$CNPG_REPO" cloudnative-pg "$CNPG_CHART_VERSION" "$PLATFORM/cloudnative-pg"
}

# Dev-only generated Secrets (role passwords, DATABASE_URLs, JWT keys); see hack/dev-secrets.sh.
do_secrets() {
  "$ROOT/hack/dev-secrets.sh"
}

do_postgres() {
  log "postgres Cluster momentum-pg"
  # The DatabaseRole resources read their password Secrets, so create those first.
  do_secrets
  # The operator's webhook must be serving before the Cluster can be admitted.
  kc -n platform rollout status deployment/cnpg-cloudnative-pg --timeout=5m
  kc apply -k "$PLATFORM/postgres/overlays/dev"
  # The Cluster has no status condition until the operator first reconciles it.
  for _ in $(seq 1 60); do
    if kc -n data get cluster momentum-pg -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null | grep -q .; then
      break
    fi
    sleep 2
  done
  kc -n data wait cluster/momentum-pg --for=condition=Ready --timeout=10m
}

do_nats() {
  helm_install nats data "$NATS_REPO" nats "$NATS_CHART_VERSION" "$PLATFORM/nats"
  nats_bootstrap
}

# Dev JetStream objects, created through the nats-box pod. Idempotent: each is
# only added when `info` says it does not exist yet.
#   stream MOMENTUM_EVENTS  subjects momentum.> (docs/services.md "Events")
#   KV bucket dev-clock     the fake clock (MOMENTUM_DEV_CLOCK=1)
# (VOICE_JOBS, subjects voicejobs.>, is added in phase 4b with the voice service.)
nats_bootstrap() {
  log "NATS stream MOMENTUM_EVENTS and KV bucket dev-clock"
  kc -n data rollout status deployment/nats-box --timeout=2m
  local box=(kc -n data exec deploy/nats-box --)
  "${box[@]}" nats stream info MOMENTUM_EVENTS >/dev/null 2>&1 ||
    "${box[@]}" nats stream add MOMENTUM_EVENTS --subjects 'momentum.>' \
      --storage file --retention limits --discard old --max-age 168h \
      --replicas 1 --defaults >/dev/null
  "${box[@]}" nats kv info dev-clock >/dev/null 2>&1 ||
    "${box[@]}" nats kv add dev-clock --replicas 1 >/dev/null
}

do_seaweedfs() {
  log "object store credentials (dev)"
  kc apply -f "$PLATFORM/seaweedfs/secret-dev.yaml"
  helm_install seaweedfs data "$SEAWEEDFS_REPO" seaweedfs "$SEAWEEDFS_CHART_VERSION" "$PLATFORM/seaweedfs"
}

do_down() {
  if [[ "${FORCE:-}" != "1" ]]; then
    if [[ -t 0 ]]; then
      echo "This removes the 'momentum' namespace (the app), the 'data' and 'platform'" >&2
      echo "namespaces, and ALL Postgres, NATS and object-store data in context $CONTEXT." >&2
      read -r -p "Type y to continue [y/N] " answer
      [[ "$answer" == "y" || "$answer" == "Y" ]] || { echo "aborted" >&2; exit 1; }
    else
      echo "refusing to remove the dev platform and all its data without FORCE=1" >&2
      exit 1
    fi
  fi
  log "uninstalling dev platform from context $CONTEXT"
  kc delete -k "$PLATFORM/postgres/overlays/dev" --ignore-not-found --wait=true || true
  for r in seaweedfs:data nats:data cnpg:platform traefik:platform; do
    local release=${r%%:*} ns=${r##*:}
    if hc status "$release" -n "$ns" >/dev/null 2>&1; then
      hc uninstall "$release" -n "$ns" --wait --timeout "$TIMEOUT"
    fi
  done
  # Persistent volumes (Postgres, NATS, SeaweedFS) go with the namespaces.
  kc delete -f "$PLATFORM/namespaces.yaml" --ignore-not-found --wait=true
}

ALL=(namespaces traefik cnpg secrets postgres nats seaweedfs)

if [[ "${1:-}" == "--down" ]]; then
  do_down
  exit 0
fi

components=("$@")
if [[ ${#components[@]} -eq 0 ]]; then
  components=("${ALL[@]}")
fi

for c in "${components[@]}"; do
  case "$c" in
    namespaces|traefik|cnpg|secrets|postgres|nats|seaweedfs) "do_$c" ;;
    *) echo "unknown component: $c (want one of: ${ALL[*]})" >&2; exit 2 ;;
  esac
done
log "dev platform ready (${components[*]})"
