#!/usr/bin/env bash
# Fail if the rendered prod overlay could expose dev-only behaviour.
#
#   hack/check-prod-overlay.sh [overlay-dir]   # default: deploy/overlays/prod
#
# Rules (docs/contracts.md "Needs infra"):
#   1. no MOMENTUM_DEV_* variable anywhere
#   2. no route for /momentum.dev.
#   3. every Deployment sets MOMENTUM_ENV=prod
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
overlay="${1:-$ROOT/deploy/overlays/prod}"
rendered="$(kubectl kustomize "$overlay")"
fail=0

if hits=$(grep -n 'MOMENTUM_DEV_' <<<"$rendered"); then
  echo "prod overlay sets a MOMENTUM_DEV_* variable:" >&2
  echo "$hits" >&2
  fail=1
fi

if hits=$(grep -n '/momentum\.dev\.' <<<"$rendered"); then
  echo "prod overlay routes /momentum.dev.:" >&2
  echo "$hits" >&2
  fail=1
fi

deployments=$(grep -c '^kind: Deployment$' <<<"$rendered" || true)
prod_env=$(grep -A1 '^ *- name: MOMENTUM_ENV$' <<<"$rendered" | grep -c '^ *value: prod$' || true)
any_env=$(grep -c '^ *- name: MOMENTUM_ENV$' <<<"$rendered" || true)
if [[ "$deployments" -eq 0 || "$prod_env" -ne "$deployments" || "$any_env" -ne "$deployments" ]]; then
  echo "expected MOMENTUM_ENV=prod exactly once on each of $deployments Deployments (found $prod_env prod, $any_env total)" >&2
  fail=1
fi

if [[ "$fail" -ne 0 ]]; then
  exit 1
fi
echo "prod overlay ok: $deployments Deployments with MOMENTUM_ENV=prod, no MOMENTUM_DEV_*, no /momentum.dev. route"
