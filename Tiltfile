# -*- mode: Python -*-
# Momentum dev loop on OrbStack's Kubernetes.
#
#   tilt up    # platform + app, rebuilds web on every Go change
#   tilt ci    # same, exits 0 once everything is Ready (used to verify the setup)
#   tilt down  # removes the app (the platform stays; see deploy/README.md)
#
# See deploy/README.md for details.

# --- Safety: only ever touch OrbStack's cluster. -------------------------------
allow_k8s_contexts('orbstack')
if k8s_context() != 'orbstack':
    fail("Momentum's Tiltfile only runs against kube context 'orbstack' (current: %s). Run: kubectl config use-context orbstack" % k8s_context())

update_settings(max_parallel_updates=3, k8s_upsert_timeout_secs=120)

# --- Platform (Helm charts + Postgres cluster), installed by hack/dev-platform.sh.
# Each component reruns when its values change. Charts and image tags are pinned
# in hack/dev-platform.sh and deploy/platform/<component>/values.yaml.
PLATFORM_SCRIPT = 'hack/dev-platform.sh'

def platform(name, component, deps, resource_deps=[]):
    local_resource(
        name,
        cmd='%s %s' % (PLATFORM_SCRIPT, component),
        deps=[PLATFORM_SCRIPT] + deps,
        resource_deps=resource_deps,
        labels=['platform'],
    )

platform('namespaces', 'namespaces', ['deploy/platform/namespaces.yaml'])
platform('traefik', 'traefik', ['deploy/platform/traefik'], ['namespaces'])
platform('cnpg-operator', 'cnpg', ['deploy/platform/cloudnative-pg'], ['namespaces'])
# Generated dev Secrets (DB passwords, DATABASE_URLs, JWT keys), kept across runs.
platform('secrets', 'secrets', [], ['namespaces'])
platform('postgres', 'postgres', ['deploy/platform/postgres'], ['cnpg-operator', 'secrets'])
# Also creates the MOMENTUM_EVENTS stream and the dev-clock KV bucket.
platform('nats', 'nats', ['deploy/platform/nats'], ['namespaces'])
platform('object-store', 'seaweedfs', ['deploy/platform/seaweedfs'], ['namespaces'])

# --- App services -------------------------------------------------------------
# Images are built with ko (distroless, no shell) and loaded straight into the
# Docker daemon that OrbStack's Kubernetes uses, so nothing is pushed anywhere.
# Because the image has no shell or tar, Tilt cannot sync files into the running
# container; instead any Go change rebuilds the image (a few seconds with Go's
# build cache) and Tilt rolls the Deployment.
GO_DEPS = ['go.mod', 'go.sum', 'pkg', 'hack/ko-build.sh']
GO_IGNORE = ['**/*_test.go', '**/testdata']

def go_service(name, pkg, extra_deps=[]):
    custom_build(
        'momentum/%s' % name,
        'hack/ko-build.sh %s $EXPECTED_REF' % pkg,
        deps=GO_DEPS + extra_deps,
        ignore=GO_IGNORE,
    )

# The React app is built into services/web/internal/static/dist, which the web
# image embeds. A change under web/ rebuilds the app, and the new dist files
# then trigger the web image build below.
local_resource(
    'web-app',
    'make web-build',
    deps=['web/src', 'web/index.html', 'web/package.json', 'web/package-lock.json', 'web/vite.config.ts'],
    labels=['app'],
)

go_service('web', './services/web/cmd/server', ['services/web'])

# identity and rhythm are optional until their code exists: with no
# services/<name>/cmd/server the service is left out of the cluster (its
# Deployment, Service and Ingress are filtered from the rendered manifests).
OPTIONAL_SERVICES = ['identity', 'rhythm', 'step', 'momentum']
present = []
app_yaml = kustomize('deploy/overlays/dev')
for svc in OPTIONAL_SERVICES:
    if os.path.exists('services/%s/cmd/server' % svc):
        go_service(svc, './services/%s/cmd/server' % svc, ['services/%s' % svc])
        present.append(svc)
    else:
        print('Skipping %s: services/%s/cmd/server does not exist yet' % (svc, svc))
        _, app_yaml = filter_yaml(app_yaml, labels={'app.kubernetes.io/name': svc})
        if svc == 'identity':
            # The dev-only Ingress for DevAuthService and ClockService.
            _, app_yaml = filter_yaml(app_yaml, name='^identity-dev$', kind='Ingress')

k8s_yaml(app_yaml)

k8s_resource(
    'web',
    objects=['web:ingress'],
    resource_deps=['namespaces', 'traefik', 'web-app'],
    labels=['app'],
    links=[
        link('http://momentum.k8s.orb.local/', 'Momentum (momentum.k8s.orb.local)'),
        link('http://momentum.localhost/', 'Momentum (localhost fallback)'),
    ],
)

SERVICE_OBJECTS = {
    'identity': ['identity:ingress', 'identity-dev:ingress'],
    'rhythm': ['rhythm:ingress'],
    'step': ['step:ingress'],
    'momentum': ['momentum:ingress'],
}
for svc in present:
    k8s_resource(
        svc,
        objects=SERVICE_OBJECTS[svc],
        resource_deps=['namespaces', 'traefik', 'secrets', 'postgres', 'nats'],
        labels=['app'],
    )
