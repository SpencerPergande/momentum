#!/usr/bin/env bash
# Create the dev-only Secrets the services need. Nothing secret is committed.
#
#   hack/dev-secrets.sh
#
# Per service (identity, rhythm, step, momentum), generated once and then kept:
#   data/<svc>-pg-role       basic-auth (username, password): the Postgres role
#                            password, read by the CNPG DatabaseRole
#   momentum/<svc>-db        DATABASE_URL for the service's Deployment
# Shared JWT keys (Ed25519, PEM):
#   momentum/momentum-jwt-private   MOMENTUM_JWT_PRIVATE_KEY (identity only)
#   momentum/momentum-jwt-public    MOMENTUM_JWT_PUBLIC_KEY  (identity, rhythm)
#
# Idempotent: existing passwords and the existing private key are reused, so a
# re-run changes nothing. Needs the namespaces (hack/dev-platform.sh namespaces)
# and openssl. Same kube context guard as hack/dev-platform.sh.
set -euo pipefail

CONTEXT="${MOMENTUM_KUBE_CONTEXT:-orbstack}"
if [[ "$CONTEXT" != "orbstack" && "${MOMENTUM_ALLOW_OTHER_CONTEXT:-}" != "1" ]]; then
  echo "refusing to run against kube context '$CONTEXT' (dev secrets are for orbstack only)" >&2
  exit 1
fi

kc() { kubectl --context "$CONTEXT" "$@"; }
log() { printf '==> %s\n' "$*"; }

# apply_secret NAMESPACE NAME TYPE KEY=VALUE...   (values may contain newlines)
apply_secret() {
  local ns=$1 name=$2 type=$3
  shift 3
  local args=() kv
  for kv in "$@"; do args+=("--from-literal=${kv}"); done
  kc -n "$ns" create secret generic "$name" --type="$type" "${args[@]}" \
    --dry-run=client -o yaml |
    kc apply -f - >/dev/null
}

for svc in identity rhythm step momentum; do
  pw=$(kc -n data get secret "$svc-pg-role" -o jsonpath='{.data.password}' 2>/dev/null | base64 -d || true)
  [[ -n "$pw" ]] || pw=$(openssl rand -hex 24)
  log "secrets for $svc"
  apply_secret data "$svc-pg-role" kubernetes.io/basic-auth "username=$svc" "password=$pw"
  # sslmode=require: CNPG serves TLS with its own CA; the traffic stays in the cluster.
  apply_secret momentum "$svc-db" Opaque \
    "DATABASE_URL=postgres://$svc:$pw@momentum-pg-rw.data.svc:5432/$svc?sslmode=require"
done

log "JWT keys"
priv=$(kc -n momentum get secret momentum-jwt-private -o jsonpath='{.data.MOMENTUM_JWT_PRIVATE_KEY}' 2>/dev/null | base64 -d || true)
[[ -n "$priv" ]] || priv=$(openssl genpkey -algorithm ed25519)
pub=$(printf '%s\n' "$priv" | openssl pkey -pubout)
apply_secret momentum momentum-jwt-private Opaque "MOMENTUM_JWT_PRIVATE_KEY=$priv"
apply_secret momentum momentum-jwt-public Opaque "MOMENTUM_JWT_PUBLIC_KEY=$pub"
log "dev secrets ready"
