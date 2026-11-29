#!/usr/bin/env bash
# Render every Kustomize entry point we deploy, so broken manifests fail fast.
#
#   hack/render-manifests.sh             # render only (needs kubectl)
#   hack/render-manifests.sh --validate  # render + validate with kubeconform (needs Go + network)
#
# Rendered output lands in $RENDER_DIR (default: a temp dir).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
KUBECONFORM_VERSION=v0.8.0
# Validate against the API of the oldest cluster we run (RKE2 v1.36 / OrbStack v1.36).
KUBERNETES_VERSION=1.36.0

validate=false
[[ "${1:-}" == "--validate" ]] && validate=true

out="${RENDER_DIR:-$(mktemp -d)}"
mkdir -p "$out"

# Every overlay, plus the Kustomize-managed platform pieces.
targets=()
for d in "$ROOT"/deploy/overlays/*/ "$ROOT"/deploy/platform/*/ "$ROOT"/deploy/platform/*/overlays/*/; do
  [[ -f "$d/kustomization.yaml" ]] && targets+=("${d%/}")
done
if [[ ${#targets[@]} -eq 0 ]]; then
  echo "no kustomizations found" >&2
  exit 1
fi

files=()
for t in "${targets[@]}"; do
  rel="${t#"$ROOT"/}"
  f="$out/$(echo "$rel" | tr '/' '_').yaml"
  echo "==> kubectl kustomize $rel"
  kubectl kustomize "$t" > "$f"
  files+=("$f")
done
# Plain manifests applied directly by hack/dev-platform.sh.
for m in deploy/platform/namespaces.yaml deploy/platform/seaweedfs/secret-dev.yaml; do
  f="$out/$(echo "$m" | tr '/' '_')"
  cp "$ROOT/$m" "$f"
  files+=("$f")
done

if $validate; then
  echo "==> kubeconform $KUBECONFORM_VERSION (Kubernetes $KUBERNETES_VERSION)"
  go run "github.com/yannh/kubeconform/cmd/kubeconform@${KUBECONFORM_VERSION}" \
    -strict -summary \
    -kubernetes-version "$KUBERNETES_VERSION" \
    -schema-location default \
    -schema-location 'https://raw.githubusercontent.com/datreeio/CRDs-catalog/main/{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}.json' \
    "${files[@]}"
fi
echo "rendered ${#files[@]} files into $out"
