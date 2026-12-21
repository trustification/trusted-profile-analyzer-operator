# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

This is a **Kubernetes Helm Operator** that manages the deployment and lifecycle of Red Hat Trusted Profile Analyzer (RHTPA) on OpenShift. It's built using the Operator SDK with the Helm plugin framework.

**Key Facts:**
- Uses the Helm Operator pattern (operator-framework/helm-operator-plugins)
- Manages a single Custom Resource: `TrustedProfileAnalyzer` (group: rhtpa.io/v1)
- Written in Go 1.27
- Deploys via Helm charts located in `helm-charts/redhat-trusted-profile-analyzer/`
- The operator reconciles the CRD by applying Helm chart templates

## Architecture

### Operator Structure

The operator uses a **watch-based reconciliation** pattern:

1. **Main Entry Point** (`main.go`): Sets up the controller manager and loads watches from `watches.yaml`
2. **Watches Configuration** (`watches.yaml`): Defines which CRDs to watch and which Helm charts to apply
3. **Helm Chart** (`helm-charts/redhat-trusted-profile-analyzer/`): Contains templates for all RHTPA components
4. **CRD Definition** (`config/crd/bases/rhtpa.io_trustedprofileanalyzers.yaml`): Defines the TrustedProfileAnalyzer resource

### Key Components Managed by Helm Chart

The Helm chart deploys multiple modules (configurable via `.spec.modules`):
- **Server**: Main RHTPA server deployment
- **Importer**: Imports security data (SBOMs, CSAFs, CVEs, OSV)
- **Database Jobs**: Create/migrate database
- **Importer Jobs**: Create importers for various data sources (Red Hat SBOMs, CSAF, CVE, OSV, Quay)

The operator reconciles the CRD by rendering the Helm chart with values from the CR's `.spec` field.

## Development Commands

### Building and Testing

```bash
# Format code
make fmt

# Lint code
make vet

# Run tests
make test

# Generate manifests (CRDs, RBAC)
make manifests

# Generate DeepCopy code
make generate
```

### Container Image Management

```bash
# Build operator image (default uses podman)
make podman-build

# Push operator image
make podman-push

# Override image tag
make podman-build IMG=quay.io/yourusername/rhtpa-rhel10-operator:latest
```

### Bundle Management (OLM)

```bash
# Generate OLM bundle
make bundle VERSION=1.1.1

# Build bundle image
make bundle-build

# Push bundle image
make bundle-push
```

### Local Development with CRC

See `devel/README.md` for detailed CRC setup. Quick overview:

```bash
# Start CRC cluster
crc start --cpus 8 --memory 32768 --disk-size 80

# Deploy infrastructure (PostgreSQL, Keycloak, OpenTelemetry)
# First, clone https://github.com/trustification/trustify-helm-charts/
NAMESPACE=trustify
APP_DOMAIN=-$NAMESPACE.$(oc -n openshift-ingress-operator get ingresscontrollers.operator.openshift.io default -o jsonpath='{.status.domain}')
helm upgrade --install --dependency-update -n $NAMESPACE infrastructure charts/trustify-infrastructure \
  --values devel/values-ocp-no-aws-crc.yaml \
  --set-string keycloak.ingress.hostname=sso$APP_DOMAIN \
  --set-string appDomain=$APP_DOMAIN

# Deploy operator bundle
operator-sdk run bundle -n trustify <bundle-image>

# Create TrustedProfileAnalyzer instance
kubectl apply -f devel/trusted-profile-analyzer-demo.yaml
```

### Deployment

```bash
# Install CRDs
make install

# Uninstall CRDs
make uninstall

# Deploy operator to cluster
make deploy

# Undeploy operator
make undeploy

# Run operator locally against configured cluster
make run
```

## Configuration

### Important Files

- **`watches.yaml`**: Maps the TrustedProfileAnalyzer CRD to the Helm chart path
  - `MaxConcurrentReconciles: 4` - controls parallelism
  - `WatchDependentResources: false` - operator doesn't watch chart-created resources

- **`Makefile`**:
  - `VERSION`: Operator version (default: 1.1.1)
  - `IMAGE_TAG_BASE`: Container registry path
  - `BUILDER`: Container tool (podman or docker)
  - `OPERATOR_SDK_VERSION`: v1.42.0

- **`helm-charts/redhat-trusted-profile-analyzer/values.yaml`**: Default Helm values
  - Must set `appDomain` for deployments
  - Module-based architecture with `modules.server`, `modules.importer`, etc.

### Values schema and vendored upstream schemas

`values.schema.yaml` is the hand-maintained source; `values.schema.json` is what
Helm actually reads and enforces. Keep both in sync.

The chart's values schema needs definitions owned by other projects: the
trustify importer and auth configs, and four Kubernetes core types (`Volume`,
`VolumeMount`, `Quantity`, `EnvVarSource`). It used to `$ref` them over the
network, which made `helm template`/`install` fail outright in an air-gapped
cluster.

They are now referenced by **`urn:`** — `urn:trustify:importer`,
`urn:trustify:auth`, `urn:k8s:v1.29.0:Volume`, etc. — and resolved from copies
embedded in the operator binary. Nothing is inlined into the chart schemas.

- Vendored copies, their URNs, source URLs and digests:
  `pkg/valuesschema/schemas/` (outside the chart, so they are not packaged;
  `SOURCES.json` is the manifest, read both by the script and at runtime).
- `pkg/valuesschema` embeds them and installs `chartutil.URNResolver` from
  `main.go` at startup, before any chart is rendered. Digests are verified on
  load, so a hand-edited copy fails fast instead of quietly changing what the
  chart accepts.
- Refresh with `make vendor-schemas` (`hack/vendor-values-schemas.py --fetch`);
  `make verify-schemas` asserts the copies are intact and that no remote `$ref`
  has crept back in. `verify-schemas` runs as part of `make test`/`test-ci`.
- To bump a version, edit `upstream` in
  `pkg/valuesschema/schemas/SOURCES.json` and run `make vendor-schemas`.

**Why `urn:` and not something else.** Helm >= 3.20 (this repo vendors 3.21)
registers a loader for the `urn:` scheme backed by the exported
`chartutil.URNResolver`, and an **unresolved** URN is not an error — Helm logs a
warning and substitutes a permissive schema. So the operator gets complete
offline validation, while a standalone `helm install` with no operator still
renders offline, just without validating those subtrees. Neither a remote nor a
relative `$ref` can do that: remote fails closed without network, and Helm
resolves a relative `$ref` against the filesystem root rather than the chart
directory, which a packaged chart has no files on anyway.

Two constraints worth knowing before editing:

- **URNs must not carry a JSON-pointer fragment.** The permissive fallback for
  an unregistered URN is a bare `true` schema, and `#/$defs/X` cannot resolve
  against it — so a fragment turns graceful degradation back into a hard
  failure. The Kubernetes schemas are therefore vendored as self-contained
  documents (definition + transitive closure) rather than pointers into
  `_definitions.json`. `TestChartSchemasHaveNoRemoteRefs` enforces both this
  and the no-remote-`$ref` rule.
- **This raises the floor to Helm 3.20** for anyone installing the chart
  standalone. 3.19 and earlier have no `urn:` loader and will error. The
  operator path is unaffected.

### Custom Resource Spec

The TrustedProfileAnalyzer CR spec uses `x-kubernetes-preserve-unknown-fields: true`, meaning it accepts arbitrary fields that are passed through to the Helm chart. Key fields:

- `appDomain`: Required, sets ingress domain
- `modules.server.enabled`: Enable/disable server component
- `modules.importer.enabled`: Enable/disable importer component
- `modules.createDatabase.enabled`: Run database creation job
- `modules.migrateDatabase.enabled`: Run database migration job
- `modules.createImporters.enabled`: Create importer jobs
- `oidc.clients.frontend`: OIDC frontend configuration
- `database`: Database connection settings
- `storage`: Storage configuration
- `metrics.enabled`: Enable metrics collection
- `tracing.enabled`: Enable distributed tracing

## Cloud Credential Operator (CCO) Integration

The operator supports OpenShift Cloud Credential Operator integration for automatic cloud credential provisioning. CCO eliminates the need to manually create and manage S3 access keys by delegating credential lifecycle to the platform.

### Enabling CCO

Set `cloudProvider` in the CR spec. This is the master toggle — when absent, no CCO resources are created and credentials must be supplied manually via `storage.accessKey`/`storage.secretKey`.

```yaml
spec:
  cloudProvider: aws        # "aws" or "gcp"
  ccoMode: mint             # optional: "default", "mint", "passthrough", or "manual"
  cloudCredentials:
    aws:
      statementEntries:
        - effect: Allow
          action: ["s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:ListBucket"]
          resource: "*"
```

When `cloudProvider` is set:
- A `CredentialsRequest` resource named `<release-namespace>-<release-name>-cloud-creds` is created in the `openshift-cloud-credential-operator` namespace. That namespace is shared by every release on the cluster, so the name carries the release namespace for the same reason the tls-configurator ClusterRole does — two same-named CRs in different namespaces would otherwise render the identical object and the second install would fail. Helper: `trustification.cco.credentialsRequestName` in `_cco.tpl`.
- CCO provisions a Secret named `<release-name>-cloud-creds` in the deployment namespace. This one is namespaced, so it keeps the plain name, and it is what `_storage.tpl`/`_cco.tpl` reference (`trustification.cco.secretName`). The two names are deliberately different — do not collapse them back into one helper.
- `storage.accessKey` and `storage.secretKey` become **optional** (auto-populated from the CCO secret)

### Disabling CCO

Remove or leave `cloudProvider` unset in the CR spec. When unset:
- No `CredentialsRequest` is created
- No CCO volumes or environment variables are injected into pods
- S3 credentials must be provided explicitly via `storage.accessKey` and `storage.secretKey`

### CCO Modes

| Mode | `ccoMode` value | Description |
|------|----------------|-------------|
| **Default** | `default` | CCO auto-determines provisioning method. |
| **Mint** | `mint` | CCO creates new IAM credentials with least-privilege permissions from `statementEntries`. |
| **Passthrough** | `passthrough` | CCO copies cluster admin credentials to the target namespace. |
| **Manual** | `manual` | Credentials pre-provisioned via `ccoctl` tool (STS/WIF). Requires `stsIAMRoleARN` for AWS. |

### Manual Mode (STS)

Manual mode uses short-lived token-based authentication instead of static access keys. It requires additional configuration:

```yaml
spec:
  cloudProvider: aws
  ccoMode: manual
  cloudCredentials:
    aws:
      statementEntries:
        - effect: Allow
          action: ["s3:*"]
          resource: "*"
      stsIAMRoleARN: "arn:aws:iam::123456789012:role/trustify-s3-role"
```

When manual mode is active, the operator automatically:
- Mounts a projected ServiceAccount token at `/var/run/secrets/openshift/serviceaccount`
- Mounts the CCO credentials secret at `/var/run/secrets/cloud`
- Sets `AWS_SHARED_CREDENTIALS_FILE`, `AWS_WEB_IDENTITY_TOKEN_FILE`, and `AWS_ROLE_ARN` environment variables
- Omits `TRUSTD_S3_ACCESS_KEY` / `TRUSTD_S3_SECRET_KEY` (the AWS SDK uses STS instead)

### RDS IAM Authentication via CCO

The operator supports using CCO-provisioned credentials for RDS IAM authentication, eliminating the need for static database passwords. This is controlled by `ccoRds.enabled` and requires `cloudProvider` to be set.

```yaml
spec:
  cloudProvider: aws
  ccoRds:
    enabled: true
    region: us-east-1
  cloudCredentials:
    aws:
      statementEntries:
        - effect: Allow
          action: ["s3:*", "rds-db:connect"]
          resource: "*"
  database:
    host: mydb.cluster-xyz.us-east-1.rds.amazonaws.com
    name: trustify
    username: trustify_user
    # password is NOT required when ccoRds.enabled is true
```

When `ccoRds.enabled` is true:
- `TRUSTD_DB_IAM_AUTH=true` is set on all trustd pods
- `TRUSTD_DB_IAM_REGION` is set from `ccoRds.region`
- `database.password` becomes optional (omitted from env vars)
- SSL mode is forced to `require` (RDS IAM auth mandates TLS)
- For **mint/passthrough/default** modes: `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` are populated from the CCO secret
- For **manual** (STS) mode: the existing STS volumes/env vars are sufficient — no extra credentials needed

When `ccoRds.enabled` is false or absent, behavior is unchanged — `database.password` is required and SSL mode uses the configured value.

**Init jobs:** `migrate-database` runs `trustd db migrate`, which speaks RDS IAM auth natively. Under the default `initialization.mode: trustd` the `create-database` and `create-importers` jobs behave the same way, and none of the token machinery below applies. Under `initialization.mode: psql` (see *Database initialization mode* below) those two jobs shell out to `psql`, which cannot mint an IAM token, so when the connection they make uses IAM auth the chart prepends an `rds-auth-token` init container that mints the token onto a shared in-memory volume; the job is then wrapped in `bash` so it can read that file into `PGPASSWORD`. That init container runs the operator image itself (it carries the `cmd/rds-auth-token` helper).

**Where the helper image comes from (optional, configurable):** the chart resolves it from `ccoRds.tokenImage` first, falling back to `ccoRds.defaultTokenImage`, which the operator injects from the `RELATED_IMAGE_RDS_AUTH_TOKEN` environment variable via `overrideValues` in `watches.yaml`. Rendering fails only when a connection actually needs a token and both are empty.

That environment variable is added by the optional `config/rds-auth-token` kustomize component, enabled from the `# [RDS_AUTH_TOKEN]` block in `config/default/kustomization.yaml`:

| To… | Do this |
|-----|---------|
| Disable it | Comment out the `[RDS_AUTH_TOKEN]` block in `config/default/kustomization.yaml`, then `make bundle`. The env var and the `rds-auth-token` `relatedImages` entry disappear; clusters that need the helper set `ccoRds.tokenImage` in the CR. |
| Pin a different image cluster-wide | Edit the value in `config/rds-auth-token/manager_rds_auth_token_patch.yaml` and comment out the `replacements` block in that component (it otherwise forces the manager image), or set `spec.config.env` on the OLM Subscription. |
| Pin a different image per instance | Set `ccoRds.tokenImage` in the CR — a user value always wins over the operator-injected one. |

Because the override always wins over the CR, the operator writes to `defaultTokenImage` and never to `tokenImage`; leaving the user key free is what makes the per-instance override possible.

**The whole mechanism is opt-in.** A connection that does not use IAM auth renders exactly as it always did: `psql` exec'd directly with the SQL as an argument, no init container, no shell wrapper, no token volume, `PGPASSWORD` from the configured password. Deployments that are not on AWS, or not using `ccoRds`, are unaffected.

**Per-connection opt-out:** IAM auth is selected per database connection, not globally, and `iamAuth` is the switch. Any database block (`database`, `createDatabase`, `modules.createImporters.database`) may set `iamAuth: false` to keep password authentication while `ccoRds.enabled` is true, or `iamAuth: true` to opt a single connection in. This matters for `create-database`, whose bootstrap connection is typically the RDS master user on password auth, while the application role it creates is granted `rds_iam`.

### Key Files

| File | Purpose |
|------|---------|
| `helm-charts/.../templates/credentialrequest.yaml` | CredentialsRequest template (conditional on `cloudProvider`) |
| `helm-charts/.../templates/helpers/_cco.tpl` | Helper templates for manual mode volumes/mounts/env vars, RDS IAM auth, and the `rds-auth-token` init container |
| `cmd/rds-auth-token/main.go` | Helper binary shipped in the operator image; mints an RDS IAM token to a file |
| `helm-charts/.../templates/helpers/_storage.tpl` | S3 env vars — branches on CCO vs manual credentials |
| `helm-charts/.../templates/helpers/_postgres.tpl` | Database env vars — branches on ccoRds for password/SSL |
| `config/rbac/clusterrole.yaml` | ClusterRole granting access to `credentialsrequests` API |
| `config/rbac/clusterrolebinding_cco.yaml` | Binds the CCO ClusterRole to the operator ServiceAccount |
| `test/fixtures/aws_cco_*.yaml` | Example CRs for each CCO mode |
| `test/fixtures/aws_cco_rds_cr.yaml` | Example CR for RDS IAM auth (mint mode) |
| `test/fixtures/aws_cco_manual_rds_cr.yaml` | Example CR for RDS IAM auth (manual/STS mode) |
| `test/e2e/cco_helm_rendering_test.go` | E2E tests for CCO template rendering |

### RBAC

The operator requires a ClusterRole with permissions on `cloudcredential.openshift.io/credentialsrequests` (create, delete, get, list, patch, update, watch). This is configured in `config/rbac/clusterrole.yaml` and bound via `config/rbac/clusterrolebinding_cco.yaml`.

## Database initialization mode (`initialization.mode`)

Ported from upstream `trustify-helm-charts` commit `b7cc03d` ("make trustd
initialization opt-in"). `initialization.mode` picks how the two init hook jobs
reach PostgreSQL:

| mode | `create-database` | `create-importers` |
| --- | --- | --- |
| `trustd` (**default** since the 3.2.0 refresh) | `trustd db provision` | `trustd db importers --file`, JSON in a hook Secret |
| `psql` | `psql -f /etc/init-data/init.sql`, script in a ConfigMap | `psql -c` with the generated `INSERT`s |

The mode is read through `trustification.initialization.mode`
(`templates/helpers/_initialization.tpl`), which `fail`s on anything else — the
`enum` in both values schemas is the second layer, and not the one that counts
on a render path that skips schema validation.

Things worth knowing before touching this:

- **The default is `trustd`, and `psql` no longer works with the pinned
  image.** It was the other way round when the mode was introduced, because
  `trustd db provision` / `db importers` were newer than the trustd in the
  `appVersion` this chart pinned. `values.yaml` flipped to `trustd` in the
  3.2.0 refresh (`6986490`): the product image now ships both subcommands and
  no longer ships a `psql` client at all. Either mismatch — `psql` mode on an
  image without the client, `trustd` mode on an image without the subcommands
  — fails at job runtime, not at render time, so the chart cannot catch it.
  The literal fallback in `trustification.initialization.mode` is still
  `psql`, for a release that removes the key outright; `values.yaml` sets the
  mode explicitly, so that fallback is not what an install gets.
- **The image helper is deliberately not upstream's.** Upstream's
  `trustification.initialization.image` falls back to
  `docker.io/library/postgres:17.2` in `psql` mode, because its `values.yaml`
  pinned that image on the two jobs. This chart never did — both jobs run the
  product image — so the downstream helper just delegates to
  `trustification.common.defaultImage`. Do not re-import the community-image
  fallback: it would break disconnected installs. (It would also be the only
  way `psql` mode could still run out of the box, which is not a reason to
  bring it back.)
- **`trustd` mode cannot provision an RDS IAM application role.** The
  subcommand always sets a password and never grants `rds_iam`; only the
  `init.sql` path writes that grant. `create-database` therefore `fail`s when
  `.Values.database` resolves to IAM auth under `trustd`. The *bootstrap*
  connection may still use IAM (`createDatabase.iamAuth: true`) — trustd mints
  the token itself, so that path gets `trustification.cco.rds.envVars` plus the
  manual-mode CCO volumes, exactly like `migrate-database`, and **no**
  `rds-auth-token` init container.
- **Connection-pool env vars are set on the values, not appended.**
  `trustification.postgres.envVars` already emits `TRUSTD_DB_MIN_CONN` by
  itself under IAM auth, so `create-importers` overrides
  `minimumConnections`/`maximumConnections` in the database dict rather than
  appending a second pair of env vars (upstream appends, because its helper has
  no IAM branch).
- **`create-importers` moved from `post-install` to `pre-install` in both
  modes**, so the importers exist before the application starts. Hook weight 40
  still orders it after `migrate-database` (weight 20).

Not ported from that commit: the Kind CI workflow, `hack/` scripts and the
`tests.enabled` smoke-test hooks — they are upstream chart-testing
infrastructure, and this chart already has `templates/tests/`. The chart
version bump was skipped too; this chart's version tracks the product.

Rendering tests: `test/e2e/initialization_helm_rendering_test.go`.

## TLS Configurator & Post-Quantum Cryptography (PQC)

### How the TLS Configurator is wired in

Detailed documentation lives in `docs/tls-configurator/`:

- `DEPLOYMENT.md` — per-platform configuration (OpenShift, plain
  Kubernetes), verification and troubleshooting. `devel/README.md`
  has the runnable CRC version.
- `TLS_ADHERENCE.md` — how the component implements Red Hat's *TLS Profile
  Compliance — Implementation Reference*.
- `FINAL_PROJECT_STATUS.md` — component inventory (predates the adherence
  work).

The chart ships an optional `tlsConfigurator` module (disabled by default).

**The configurator now lives in this repo and ships in the operator image.** It
was previously an external component built from the sibling
`tls-openshift-configurator` repo and published as its own image. Its source is
now:

```
cmd/tls-configurator/        CLI entry point, flag parsing, action dispatch
pkg/tlsconfigurator/
  client/                    IngressController, APIServer, ClusterVersion, Deployment clients
  config/                    Config building / kubeconfig handling
  controller/                One-shot TLS controller orchestration
  crypto/                    OpenShift TLSSecurityProfile -> crypto/tls.Config (+ PQC)
  reconcile/                 Long-running runtime reconciler (watch -> roll workloads)
test/tlsconfigurator/        Ginkgo/Gomega integration suite
```

Both `Dockerfile` and `Dockerfile.rhtpa-operator.rh` build a second binary
alongside `manager` and install it at `/usr/local/bin/tls-configurator`. The
image `ENTRYPOINT` remains `/manager`, so the configurator Deployment selects it
with an explicit `command:`. `make build-tls-configurator` builds it standalone.

- Toggle: `modules.tlsConfigurator.enabled` (`values.yaml`, default `false`)
- Image: `modules.tlsConfigurator.image.fullName` — the **operator's own image**.
  `watches.yaml` sets `overrideValues` to expand
  `$RELATED_IMAGE_TLS_CONFIGURATOR` into this key, so the configurator always
  runs the exact digest of the operator that rendered the chart.
  `RELATED_IMAGE_TLS_CONFIGURATOR` is set on the manager container
  (`config/manager/manager.yaml`, and the generated CSV) and mirrored into the
  CSV `relatedImages` under the name `tls-configurator` so disconnected installs
  pull it. **When the operator image digest changes, all three must move
  together**: the manager `image:`, the env var, and the `relatedImages` entry.
  `values.yaml` deliberately leaves `image.fullName` empty rather than pinning a
  fourth copy of that digest — the chart `required`s it in the Deployment
  template, so a standalone `helm install` with the module enabled fails with a
  message telling it to set an operator image.
- Rendered resources live under
  `helm-charts/redhat-trusted-profile-analyzer/templates/init/tls-configure/`:
  ServiceAccount (`010`), ClusterRole (`015`), namespaced Role (`016`),
  RoleBinding (`017`), ClusterRoleBinding (`018`), and a **Deployment** (`020`).
- **Naming.** The namespaced objects are plainly `tls-configurator`, like the
  rest of the chart. The two *cluster-scoped* ones (ClusterRole,
  ClusterRoleBinding) must not be: a fixed cluster-scoped name is claimed by
  whichever release installs first, and Helm then refuses every later release
  on that cluster with "exists and cannot be imported into the current
  release". They are named
  `{{ .Release.Namespace }}-{{ .Release.Name }}-tls-configurator` via
  `trustification.tlsConfigurator.clusterScopedName`
  (`templates/helpers/_tlsconfigurator.tpl`). Any cluster-scoped resource
  added here needs the same treatment.

Sharing an image does **not** mean sharing a pod: the configurator still runs as
its own Deployment with its own ServiceAccount and cluster RBAC.

**Architecture change (runtime reconciliation).** The module used to be a Helm
`pre-install,pre-upgrade` hook **Job** that ran `--action=update` once. It is now
a long-running **Deployment** that runs `--action=reconcile`: it reconciles once
on startup (covering the old install-time behaviour) and then watches the
cluster-wide TLS profile so a change **at runtime** rolls the affected
workloads. The RBAC resources are therefore plain (non-hook) objects that live
for the lifetime of the release, in `.Release.Namespace`.

The Deployment invokes:

```
--action=reconcile
--enable-pqc={{ .Values.modules.tlsConfigurator.pqc.enabled }}
--target-namespace={{ .Release.Namespace }}
--target-deployments={{ join "," .Values.modules.tlsConfigurator.targetDeployments }}
--resync-period={{ .Values.modules.tlsConfigurator.resyncPeriod }}
```

### Upstream packages (do not reimplement these)

Profile resolution and `tls.Config` construction are delegated to the packages
Red Hat documents for this, not hand-rolled:

- `github.com/openshift/controller-runtime-common/pkg/tls` —
  `GetTLSProfileSpec`, `NewTLSConfigFromProfile`, `SetNextProtos`,
  `APIServerName`.
- `github.com/openshift/library-go/pkg/crypto` — `ShouldHonorClusterTLSProfile`.
  (It also offers TLS version and cipher-name conversion; the thin wrappers
  around those were removed as dead code, because
  `NewTLSConfigFromProfile` converts upstream and the operand path hands
  OpenSSL the profile's own spellings untranslated.)

`pkg/tlsconfigurator/crypto` is a thin adapter over those two. It must not
regrow local cipher-name tables or per-profile cipher lists: the built-in
profiles live in `configv1.TLSProfiles` and already carry `Groups`, including
`X25519MLKEM768`. `BuildTLSConfig` returns an `unsupported []string` rather
than erroring on ciphers Go cannot offer — a cluster profile may legitimately
name OpenSSL-only suites, and failing there would stop reconciliation.

### The cluster default profile is version-dependent (OpenShift 5.1)

The one place the upstream resolver is deliberately *not* trusted. An
`APIServer.spec.tlsSecurityProfile` that is unset does not mean the same thing
on every release: it is `Intermediate` (TLS 1.2) up to OpenShift 5.0 and
`Modern` (TLS 1.3 only) from **5.1**. `GetTLSProfileSpec` hard-codes
`Intermediate` — correct when it was written, wrong on 5.1.

So the configurator reads `ClusterVersion` and substitutes the right default:

- `crypto.ClusterDefaultProfileType(major, minor)` — the rule, `Modern` from
  5.1 (`ModernDefaultOpenShiftMajorVersion`/`MinorVersion`).
- `crypto.ResolveProfileSpecWithDefault` — substitutes it, but **only** when
  the cluster expressed no opinion (nil profile, or `Type: ""`). A profile the
  administrator chose is honored as written; an unknown *type* is left to the
  upstream fallback, since the platform default is no better a guess for a
  profile type added after this build.
- `client.OpenShiftVersion.DefaultTLSProfileType` /
  `VersionChecker.DefaultTLSProfileType` — the glue;
  `APIServerClient.GetClusterTLSSettingsWithDefault` is what callers use.
  `ClusterTLSSettings.DefaultProfileType` records which default was applied so
  logs can name it.

The reconciler resolves it **every pass**, not once at startup: an in-place
upgrade across 5.1 changes the effective profile of a cluster whose `APIServer`
CR never changed, which is exactly the silent drift the resync exists for. A
cluster version that cannot be read is logged and falls back to `Intermediate`
— it must not abort the pass, since the version only matters to clusters that
set no profile at all.

Getting this wrong is not cosmetic. With `operandTls` on, resolving an unset
profile to `Intermediate` on a 5.1 cluster would publish
`HTTP_SERVER_TLS_MIN_VERSION=1.2` and take the server's listener *down* from
the TLS 1.3 the cluster actually runs.

### `tlsAdherence`

`APIServer.spec.tlsAdherence` (feature gate `TLSAdherence`) says whether
components *must* honor the cluster profile. The configurator honors it in
every mode — it has no competing TLS settings of its own — but the policy is
part of the rollout hash, so tightening it to `StrictAllComponents` rolls the
workloads even when the profile is unchanged. It is logged once per distinct
value and reported by `--action=get-adherence`, `get-cluster`,
`show-tlsconfig` and `validate`.

**`StrictAllComponents` is enforced, not just logged.** The configurator
adhering is not the same as RHTPA adhering: with `operandTls` off the server's
own listener keeps serving trustd's compiled-in profile, so a strict cluster
would be quietly non-adherent. `000-validate.yaml` therefore `lookup`s the
`APIServer` CR and refuses to render when adherence is `StrictAllComponents`,
the server is TLS-serving (`useServiceCa`), and publishing is off — with
`modules.tlsConfigurator.operandTls.allowDisabled: true` as the explicit
acknowledgement. `lookup` is empty under `helm template`/`--dry-run` so the
check is skipped there; do not make it fail closed. A policy tightened *after* install
is caught by the operator's next re-render, and the reconciler logs a warning
on every observation in the meantime.

### Runtime update flow (TLS change → workload rollout)

1. The reconciler watches the cluster `APIServer` CR (`cluster`) — both
   `.spec.tlsSecurityProfile` and `.spec.tlsAdherence`, the authoritative
   cluster-wide TLS config.
2. On any change it computes a hash of the **resolved** `TLSProfileSpec` plus
   the adherence policy and the PQC flag, and compares it to each target
   Deployment's `rhtpa.io/tls-config-hash` pod-template annotation. Hashing the
   resolved spec means equivalent spellings (unset vs. explicit
   `Intermediate`, a `Custom` profile that restates a built-in) do not churn
   the workloads.
3. Deployments whose hash differs are patched, changing the pod template and
   triggering a **rolling restart** so pods re-read the new TLS settings. This
   reuses the same idea as the chart's existing `configHash/auth` annotation on
   the server Deployment. Kubernetes does not restart pods on ConfigMap/Secret
   change by itself, so this explicit hash bump is required.
4. `rhtpa.io/tls-config-hash` is intentionally **not** in the Helm templates so
   the operator's periodic re-render does not fight the reconciler.
5. The hash only describes the *cluster profile*, so it cannot notice the
   operand ConfigMap being deleted or hand-edited underneath — a pod that
   started in that window serves the wrong settings under a hash that is
   already current, and re-patching the same value is a no-op the API server
   never turns into a restart. Whenever `ApplyProfileConfigMap` reports that it
   had to write (`changed`), the reconciler therefore stamps a second
   annotation, `rhtpa.io/tls-restarted-at`, to force the rollout. It is written
   *only* on that repair path, so a steady cluster never acquires one and
   resync ticks do not churn the workloads.

`targetDeployments` (default `[server]`) must match the rendered Deployment
names of the TLS-serving workloads (the server Deployment renders as `server`).

### Reaching the operand's own listener (`operandTls`)

A rollout only matters if the pod reads something new when it restarts, and by
default it does not: `trustd` cannot reach the cluster `APIServer` CR and uses
the profile compiled into it (`TlsSecurityProfile::Modern`) whatever the
cluster says. `modules.tlsConfigurator.operandTls.enabled` (**default
`false`**, like everything else in this module) closes that loop.

- The reconciler renders the resolved `TLSProfileSpec` into trustd's own
  vocabulary — `pkg/tlsconfigurator/crypto/operand.go`, `OperandEnv` — and
  writes it to a ConfigMap (`operandTls.configMapName`, default
  `tls-configurator-profile`) in the release namespace.
- The server Deployment reads it through an **optional** `envFrom`
  (`trustification.application.httpServer.envFrom` in `_http.tpl`). Optional
  because the ConfigMap is written at runtime and may not exist when the pods
  first start.
- **The ConfigMap is owned by the reconciler, not templated by the chart** —
  same reasoning as the hash annotation: the operator re-renders the chart
  periodically and would overwrite it. Do not add a template for it.
- `operandTls.configMapName` is **validated as an RFC 1123 DNS subdomain** and
  quoted at every use. It is user-supplied — through the operator it comes
  straight from the CR `.spec`, which any tenant who can create a
  `TrustedProfileAnalyzer` controls — and it is interpolated into the
  reconciler's `args`, the server's `envFrom` and the reconciler's Role
  `resourceNames`. Unvalidated, a value carrying a quote and a newline closes
  the scalar it sits in and appends arbitrary YAML to the rendered manifests.
  Two independent layers: a `pattern`/`maxLength` in both values schemas, and
  a `fail` in `trustification.tlsConfigurator.operandConfigMapName` — the
  template guard is the one that counts, since the operator's render path does
  not necessarily apply `values.schema.json`. Quote new call sites too: bare
  `no`/`y`/`on` are legal ConfigMap names that go-yaml resolves as booleans.
- That ownership is **enforced, not assumed**. `operandTls.configMapName` is
  user-settable and the publish replaces `Data` wholesale, so an existing
  ConfigMap without `app.kubernetes.io/managed-by: tls-configurator` is left
  alone and the pass fails with an error naming the collision. Otherwise a
  typo pointed at another component's ConfigMap would silently erase it.
- The reconciler Deployment is **`strategy: Recreate`**, not the default
  RollingUpdate. It does no leader election, and each pass writes the
  ConfigMap and the workload hashes from a profile snapshot it read moments
  earlier — so two overlapping instances can interleave and leave the stale
  snapshot winning. `maxSurge` rounds up to 1 even at `replicas: 1`, so
  RollingUpdate guarantees that overlap on every upgrade. Keep it a singleton.
- `envFrom`, never `env`: a name set in `env` wins, so the keys the chart sets
  directly (`HTTP_SERVER_TLS_ENABLED`, the certificate paths) stay
  authoritative and the reconciler cannot take the listener down.
- The published env is part of the rollout hash (`TLSConfigHash`'s
  `operandEnv` field). This is what makes *enabling* publishing roll the
  workloads, which the cluster profile alone would not — a nil map hashes to
  the pre-existing payload, so the default path does not churn.
- Publishing happens **before** the rollout; a failure aborts the pass without
  stamping any hash.
- Group names are an allowlist (`openSSLGroups`), not a pass-through: OpenSSL
  rejects an entire group list containing one unknown name, and trustd treats
  that as a fatal startup error. Unknown entries are dropped and logged —
  what survives is a *subset* of what the cluster permits, so narrowing is
  safe. **Dropping every group is not**, since the variable would then be
  omitted and OpenSSL's defaults are wider than any profile. In that one case
  `operandGroups` substitutes `X25519MLKEM768:X25519` (`pqcGroupNames`) and
  reports it in `dropped`. A profile naming *no* groups is untouched — it
  expresses no opinion, so the defaults are correct.
- Empty lists are omitted rather than written empty. An empty
  `HTTP_SERVER_TLS_CIPHERSUITES` disables every TLS 1.3 suite in OpenSSL and
  bricks a TLS 1.3-only listener.
- **Omission falls back to OpenSSL's defaults, which can be wider than the
  profile.** The two cipher variables are deliberately *not* symmetric here:
  - Profile names ciphers but none usable below TLS 1.3, while the minimum
    still permits TLS 1.2: omitting `HTTP_SERVER_TLS_CIPHERS` would hand
    TLS 1.2 OpenSSL's default list, accepting suites the profile never
    allowed. An empty list cannot be published instead (OpenSSL rejects a
    cipher list that selects nothing, so trustd would not start), so
    `OperandEnv` **raises the minimum version to 1.3** and reports it in
    `dropped`. With no permitted pre-1.3 cipher, nothing below 1.3 could have
    completed a handshake anyway.
  - Profile names no TLS 1.3 suites: left to OpenSSL's defaults on purpose.
    `TLSProfileSpec.Ciphers` states that "TLS 1.3 cipher suites are not
    configurable and are always enabled when TLS 1.3 is negotiated", so this
    is the specified behaviour, not a gap. Do not "close" it — forcing an
    empty ciphersuite list would disable TLS 1.3 on a profile that permits it.
  - Profile names no ciphers at all: no opinion expressed, defaults stand and
    the minimum version is left alone.
- **`EnablePQC` does not raise the minimum version** — see *Enabling
  Post-Quantum Cryptography* below. `operandMinVersion` publishes the
  profile's floor as-is, so the only thing that can raise it is the
  no-usable-pre-1.3-cipher case above, which is about expressing the profile
  faithfully rather than about hardening.
- **An unrecognised `minTLSVersion` falls back to 1.3, not 1.2.** The field is
  required and enum-validated by the CRD, so a value `minVersionNames` does not
  carry can only come from an OpenShift API newer than this build — i.e. a
  version *above* anything it can spell. Falling back downwards would publish a
  weaker floor than the cluster policy states. 1.3 is the closest enforceable
  approximation; it is reported in `dropped`.
- RBAC: Role `016` gains `configmaps` only when this is on, pinned to the one
  name via `resourceNames` (plus an unpinned `create`, which the authorizer
  cannot match a name on).

This can **loosen** the listener: the server is TLS 1.3-only out of the box, so
a cluster on `Old`/`Intermediate` will bring it down to TLS 1.0/1.2. That is
the point of honoring a cluster profile, and it is why this is a separate
opt-in from `enabled` rather than implied by it — and why a cluster on
`tlsAdherence: StrictAllComponents` is made to *choose* (the guard above)
rather than having publishing switched on for it.

**Trustify-side support.** The env vars are read by
`common/infrastructure/src/app/http.rs` in the sibling `trustify` repo.
`HTTP_SERVER_TLS_GROUPS` → `SslContextBuilder::set_groups_list` was added for
this and applies to every profile, since key-exchange groups are orthogonal to
cipher suites — hybrid PQC is a *group*, not a cipher. Hybrid PQC needs OpenSSL
≥ 3.5; the RHEL 10 based images carry 3.5.x, and its default group list already
leads with `X25519MLKEM768`, so PQC key exchange happens even unconfigured —
just unenforced.

### When the module must be on, and when it must be off

The module is OpenShift-only. Only the plain-Kubernetes row is enforced:

| Platform | `modules.tlsConfigurator.enabled` | Enforced by |
| --- | --- | --- |
| OpenShift (any version) | optional | nothing — `reconcile` has no version gate, so it runs on any release, and the chart does not force the choice |
| plain Kubernetes | **required `false`** (the default) | install fails if enabled |

**The 4.22 requirement is gone.** The chart used to refuse to install on
OpenShift >= 4.22 with the module disabled, on the grounds that nothing else
would roll the workloads when the cluster-wide profile changed. From OpenShift
5.1 the platform default profile is Modern (TLS 1.3 only), so a cluster that
configures nothing is already where that guard was pushing it, and an install
without the module is a supportable choice rather than a misconfiguration. Do
not reintroduce it. `modules.tlsConfigurator.allowDisabled` is **gone** from
`values.yaml` and both schemas along with it. Removing it breaks nothing: the
`tlsConfigurator` subschema is an `allOf` over definitions that carry no
`additionalProperties: false`, so a CR or Subscription still setting the key
validates and is ignored. (`operandTls.allowDisabled` is a different key and is
still live.)

A second row applies to `operandTls` rather than the module as a whole:

| Cluster | `modules.tlsConfigurator.operandTls.enabled` | Enforced by |
| --- | --- | --- |
| `tlsAdherence: StrictAllComponents`, TLS-serving server | **required `true`** | install fails unless `operandTls.allowDisabled: true` |
| anything else | optional (default `false`) | nothing |

The deeper reason for the plain-Kubernetes row is not just the missing
`config.openshift.io/v1` API. `trustification.openshift.useServiceCa` resolves
to `false` off OpenShift, so the chart never sets `HTTP_SERVER_TLS_ENABLED` and
the server listens on **plain HTTP** — TLS terminates at the ingress
controller. There is no `tls.Config` in the RHTPA pods for a cluster profile to
apply to, which is the reference's "plaintext behind a TLS-terminating router:
out of scope". User-facing per-platform configuration (including where TLS
*is* configured on plain Kubernetes) is in
`docs/tls-configurator/DEPLOYMENT.md` and `devel/README.md`.

Enforcement lives in
`helm-charts/redhat-trusted-profile-analyzer/templates/init/tls-configure/000-validate.yaml`.
It renders no resources and is deliberately **not** gated on
`.enabled` — it has to run in the disabled case too. Details:

- Platform detection reuses the chart's existing
  `trustification.openshift.detect` helper (`route.openshift.io/v1` +
  `openshift.enabled`). Escape hatch for wrong detection:
  `openshift.enabled: true`.
- The adherence check uses `lookup` on the `APIServer` CR, which returns
  nothing under `helm template` / `--dry-run`, so it is **skipped** there
  rather than failing on an unreadable policy. Do not "fix" that by failing
  closed — it would break every dry run and the operator's own rendering
  paths.
- The chart reads no cluster *version* any more. The only version-dependent
  behaviour left is the 5.1 default profile, and that is resolved by the
  reconciler at runtime (see below), where `ClusterVersion` is actually
  readable.

User-facing versions of this live in the chart `README.md` and in
`values.yaml` comments; `values.schema.json` is the schema Helm actually
enforces, so a key has to be added there too (the `.yaml` schema is the
source but is not what Helm reads).

### Enabling Post-Quantum Cryptography

PQC in TLS 1.3 is delivered through the hybrid **key-exchange group**
`X25519MLKEM768` (X25519 + ML-KEM-768, NIST FIPS 203) — **not** through the
cipher suites, which stay the same. Hybrid PQC key exchange requires TLS 1.3.

PQC support (a `--enable-pqc` flag, `CurvePreferences=[X25519MLKEM768,
X25519]`, a `validate` action) and the runtime `reconcile` mode are built
into the configurator. Because it now ships in the operator image, there is no
separate image to rebuild or republish — an operator build carries it.

**Groups come from the cluster profile.** `TLSProfileSpec.Groups []TLSGroup`
exists in the `openshift/api` this repo depends on, and the built-in `Old`,
`Intermediate` and `Modern` profiles all list `TLSGroupX25519MLKEM768` first.
Because the config is now built by `NewTLSConfigFromProfile`, those groups land
in `CurvePreferences` automatically — a cluster on `Modern` is post-quantum
without `--enable-pqc`.

**Supported from OpenShift 4.22 and above.** TLS 1.3 with post-quantum key
exchange is supported on OpenShift 4.22+. The dependency is
`TLSProfileSpec.Groups`, the field that lets a TLS security profile name
key-exchange groups: it was added to the config API in 4.22 and sits behind
the `TLSGroupPreferences` feature gate, so a cluster below 4.22 cannot express
a group preference at all, and a 4.22+ cluster with the gate off has the field
rejected by the API server.

Nothing in the code enforces this — it is a statement of supported
configuration, documented in `docs/tls-configurator/DEPLOYMENT.md` and the
chart `README.md`. The one place the gate is consulted at runtime is
`controller.SupportsTLSGroups`, on the `--action=update` path only; the
reconcile path does not check it, and an older cluster is not refused or
warned. Deliberate: the reconciler still works there, since the groups it
publishes to the operand are resolved from this build's own
`configv1.TLSProfiles` rather than from the cluster API.

**Router-level PQC is implemented, gated on `TLSGroupPreferences`.**
`--action=update --enable-pqc` with a `Custom` profile writes
`Groups: [X25519MLKEM768, X25519]` onto the IngressController profile. The
field is behind the `TLSGroupPreferences` feature gate and the API server
rejects it when the gate is off, so `controller.SupportsTLSGroups` reads the
`FeatureGate` CR first and the field is skipped (with a log line) on clusters
without it.

**`--enable-pqc` does not force TLS 1.3.** It used to, on the reasoning that
hybrid key exchange is only defined there. It no longer does, in
`crypto.EnablePQC`, in `OperandEnv` and in the `update` action alike: which
protocol versions are acceptable is the cluster administrator's decision, and
a cluster on `Old`, `Intermediate` or a `Custom` profile with a lower floor
has said that pre-1.3 clients must still connect. Raising the floor underneath
it locks out exactly the clients that profile exists to admit. The hybrid group
is offered regardless and is simply not selected below TLS 1.3, so the profile
gets the strongest key exchange it permits. A cluster that wants the floor at
TLS 1.3 sets the `Modern` profile — the platform default from OpenShift 5.1.
`EnablePQC` therefore also stopped clearing `Config.CipherSuites`: that field
governs the pre-1.3 handshakes, which are now reachable.

To enable from the operator side:

1. Set `modules.tlsConfigurator.enabled: true`. The image is the operator's own;
   no value needs pointing at a separate registry.
2. Set `modules.tlsConfigurator.pqc.enabled: true`.
3. Confirm `modules.tlsConfigurator.targetDeployments` lists the TLS-serving
   Deployments to roll on change.

### RBAC

The reconciler needs: `watch` on `config.openshift.io/apiservers`, `get,list` on
`clusterversions` and on `featuregates`, `get,list,watch,update,patch` on
`operator.openshift.io/ingresscontrollers` (ClusterRole `015`), and
`get,list,watch,update,patch` on `apps/deployments` in the release namespace
(Role `016`). These are provided by the chart. Reading `.spec.tlsAdherence`
needs nothing extra — it rides on the same `APIServer` get as the profile.

Because this is a Helm operator, it can only *grant* permissions it holds
itself (RBAC escalation prevention). `config/rbac/role_cluster_rbac_manager.yaml`
(`rhtpa-rbac-manager`) was therefore widened to also hold `apiservers` (watch),
`featuregates`, `ingresscontrollers`, `apps/deployments`, and namespaced
`roles`/`rolebindings` so the operator can create the reconciler's RBAC and
Deployment.

**Follow-up / known issue:** `config/rbac/role_cluster_tlsconfigurator.yaml` +
`role_binding_tlsconfigurator.yaml` + the `tls-configurator` entry in
`config/rbac/service_account.yaml` are static bundle copies from the old hook-Job
design. They now duplicate (by name) the ClusterRole/ClusterRoleBinding/SA the
Helm chart creates, and the static binding still targets
`openshift-ingress-operator` while the reconciler SA now lives in the release
namespace. Decide whether to remove the static copies (let the chart own them) or
keep them as the bundle grant — this is a packaging call left open on purpose.

## Linting

The project uses golangci-lint with configuration in `.golangci.yml`. Enabled linters include:
- Standard Go tools: `gofmt`, `goimports`, `govet`, `staticcheck`
- Code quality: `dupl`, `errcheck`, `goconst`, `gocyclo`, `ineffassign`, `unused`
- Best practices: `revive`, `gosimple`

Run linting: `golangci-lint run` (not wrapped in Makefile)

## Release Process

1. Update `VERSION` in Makefile
2. Build and push operator image: `make podman-build podman-push`
3. Update bundle: `make bundle`
4. Build and push bundle: `make bundle-build bundle-push`
5. The bundle contains OLM metadata with channels: `stable-v3`
6. Default channel: `stable-v3`

## Testing Strategy

The operator is tested via:
1. Unit tests: `make test` (requires envtest)
2. Integration testing with actual clusters (CRC or OpenShift)
3. The Helm chart itself should be tested separately

## Common Issues and Notes

- **Image Registry**: By default uses `registry.redhat.io/rhtpa/`. For development, override with your own registry or use ImageDigestMirrorSet on OpenShift (see `devel/README.md`)
- **Dependencies**: The operator requires infrastructure components (PostgreSQL, Keycloak) deployed separately via the trustify-infrastructure Helm chart
- **Reconcile Period**: Default is 1 minute, configurable per watch in `watches.yaml`
- **Resource Requirements**: Server and Importer default to 1 CPU / 8Gi memory each
