# Red Hat Trusted Profile Analyzer Helm Chart

Red Hat Trusted Profile Analyzer is a product that provides a single pane of glass for aggregating, managing, and analyzing the composition and security documentation of custom, 3rd party, and open source software without slowing down development or increasing operational complexity.  

Designed for development and security teams to gain visibility and insights into the risk profiles of the codebases comprising their application portfolio, ensuring security threats and vulnerabilities are minimized and caught promptly.  

This Helm chart requires some Amazon Web Services resources to be provided by the user.

For detailed instructions on how to deploy this Helm chart, please check [Red Hat Trusted Profile Analyzer documentation](https://docs.redhat.com/en/documentation/red_hat_trusted_profile_analyzer/3.0/html/deployment_guide/index).

## Database initialization (`initialization.mode`)

The `create-database` and `create-importers` hook jobs can reach PostgreSQL in
two ways:

| `initialization.mode` | create-database | create-importers |
| --- | --- | --- |
| `trustd` (default) | `trustd db provision` | `trustd db importers --file`, reading a hook Secret |
| `psql` | `psql -f /etc/init-data/init.sql`, from a ConfigMap | `psql -c "<generated INSERTs>"` |

`trustd` removes the need for a PostgreSQL client in the image, but requires an
operand image that carries the `db provision` and `db importers` subcommands —
older builds only have `db create|migrate|refresh|data`, and the jobs fail with
"unrecognized subcommand" against those. Both modes run the same image
(`.Values.image`, or a per-job `image` override); the mode only changes the
command.

`psql` was the default until the product image dropped the PostgreSQL client.
It is still rendered on request, but only works with an image that supplies
`psql`; with the image this chart pins, the jobs fail at runtime with
"psql: command not found".

Two behaviours are specific to `trustd`:

- The importer configurations travel in a Secret (`create-importers`,
  `helm.sh/hook-delete-policy: ...,hook-succeeded`) rather than as a `psql`
  argument, since the subcommand reads them from a file.
- It cannot provision an application role that authenticates with RDS IAM:
  `trustd db provision` always sets a password and never grants `rds_iam`.
  Rendering fails if `.Values.database` uses IAM auth; `iamAuth: false` on
  that block opts the application connection out. The *bootstrap* connection
  (`.Values.createDatabase`) may still use IAM auth — trustd mints the token
  itself, so no `rds-auth-token` init container is added in that mode.

Regardless of the mode, `create-importers` runs as a `pre-install,pre-upgrade`
hook (weight 40, after `migrate-database`) so the importers exist before the
application starts.

## OIDC permission mappings (`authenticator.type`)

The generated authenticator configuration maps identity-provider scopes and
groups onto trustd permissions. With the default Keycloak configuration both
the `frontend` and the `cli` client share one set of `*:document` scope
mappings, so the two can never drift apart.

With `authenticator.type: cognito`, browser users receive read permissions,
and users in the `manager` group also receive write permissions. For CLI
access to correlation options, exploits and exploit intelligence, or
weaknesses, add the `correlationOption`, `exploit`, and `weakness` scopes to
the `trustify` Cognito resource server and allow the applicable scopes on the
CLI app client. The client can then request `trustify/correlationOption`,
`trustify/exploit`, or `trustify/weakness` when obtaining an access token.

Permissions are opaque strings to trustd: an operand that does not implement
one yet simply ignores it, so these mappings may name permissions newer than
the operand image the chart is deployed with.

## TLS configurator (`modules.tlsConfigurator`)

The TLS configurator is an OpenShift-only module. It watches the cluster-wide
TLS security profile (the `config.openshift.io` `APIServer` CR named `cluster`)
and, when that profile changes at runtime, stamps a new
`rhtpa.io/tls-config-hash` annotation on the pod template of each target
Deployment so Kubernetes rolls it and the pods re-read the new TLS settings.
Nothing else in the chart does this — Kubernetes does not restart pods when a
cluster configuration object changes.

| Platform | Setting | Why |
| --- | --- | --- |
| OpenShift (any version) | optional, recommended | Turn it on so that a runtime change of the cluster-wide TLS profile rolls the RHTPA workloads; with it off they keep serving the old settings until something else restarts them. The chart does not force the choice. |
| Plain Kubernetes | **`enabled: false` (required)** | `config.openshift.io/v1` does not exist, so the reconciler would fail every attempt and retry forever. The chart refuses to install with the module enabled. |

From OpenShift 5.1 the cluster-wide default profile is **Modern**
(`minTLSVersion: VersionTLS13`), so a cluster that sets no
`.spec.tlsSecurityProfile` of its own is on TLS 1.3 whether or not this module
runs. The reconciler knows this and resolves an unset profile against the
cluster version — Modern from 5.1, Intermediate below — rather than assuming
Intermediate everywhere.

### Enable it (OpenShift)

```yaml
modules:
  tlsConfigurator:
    enabled: true
    # Deployments in the release namespace to roll when the TLS profile changes.
    targetDeployments:
      - server
    # Optional: always offer the hybrid post-quantum X25519MLKEM768 key
    # exchange, and include that choice in the rollout hash.
    pqc:
      enabled: true
    # Optional: make the workloads' own HTTPS listener honor the cluster
    # profile, instead of only being restarted when it changes.
    operandTls:
      enabled: true
    # Optional: periodic drift correction.
    resyncPeriod: 5m
```

`operandTls.enabled` is the difference between restarting the workloads and
*reconfiguring* them. With it off — the default — the RHTPA server keeps
serving with the TLS profile compiled into `trustd` (Mozilla modern: TLS 1.3
only) no matter what the cluster profile says; a profile change rolls the pods
and they come back identical. With it on, the reconciler writes the resolved
profile into a ConfigMap that the server reads as
`HTTP_SERVER_TLS_MIN_VERSION`, `HTTP_SERVER_TLS_CIPHERS`,
`HTTP_SERVER_TLS_CIPHERSUITES` and `HTTP_SERVER_TLS_GROUPS`, so the listener
tracks the cluster. Note that this can *relax* the listener as well as tighten
it: a cluster on the `Old` profile will take the server down to TLS 1.0. That
is what honoring a cluster profile means, and `pqc.enabled` does **not**
override it — the minimum protocol version is the cluster administrator's
decision. A cluster that wants the floor at TLS 1.3 says so with the `Modern`
profile, which is also the platform default from OpenShift 5.1 on.
See `docs/tls-configurator/DEPLOYMENT.md` for the details.

**TLS 1.3 with post-quantum key exchange is supported on OpenShift 4.22 and
above.** The dependency is `TLSProfileSpec.groups`, the field that lets a TLS
security profile name key-exchange groups; it was added to the
`config.openshift.io` API in 4.22 and sits behind the `TLSGroupPreferences`
feature gate. Nothing in the chart enforces this — see
`docs/tls-configurator/DEPLOYMENT.md` for how to check both on a cluster.

`pqc.enabled` is not the only source of post-quantum settings. The cluster's
own TLS profile carries key-exchange groups (`TLSProfileSpec.groups`), and the
built-in `Old`, `Intermediate` and `Modern` profiles all list `X25519MLKEM768`
first — the configurator honors those whether or not `pqc.enabled` is set.
Turning it on guarantees the hybrid group is offered even on a profile that
omits it. Hybrid key exchange is only defined for TLS 1.3, so on a profile that
also permits older versions the group applies to the TLS 1.3 handshakes and is
simply unused by the rest.

Installed through the operator, the configurator runs the operator's own image —
`watches.yaml` expands `$RELATED_IMAGE_TLS_CONFIGURATOR` into
`modules.tlsConfigurator.image.fullName`, so there is no separate image to
point at. `values.yaml` therefore pins no default of its own; a standalone
`helm install` with the module enabled has to set
`modules.tlsConfigurator.image.fullName` to an RHTPA operator image, and
rendering fails with a message if it does not.

### Disable it (plain Kubernetes)

`enabled: false` is the chart default, so a plain Kubernetes install needs no
action. If it has been switched on somewhere in your values, turn it back off:

```yaml
modules:
  tlsConfigurator:
    enabled: false
```

### Install-time guards

`templates/init/tls-configure/000-validate.yaml` renders no resources; it only
validates the combination of platform and setting, and fails the install with an
explanatory message when they do not match. Every guard has an escape hatch:

- **Enabled on a cluster with no OpenShift API.** Detection keys off
  `route.openshift.io/v1`. If detection is wrong for your cluster, force it with
  `openshift.enabled: true`.
- **`operandTls` off on a cluster that requires adherence.** When the
  `APIServer` CR sets `tlsAdherence: StrictAllComponents`, every component has
  to honor the cluster TLS profile — and the RHTPA server only does that when
  `operandTls.enabled` is true; otherwise it serves `trustd`'s compiled-in
  profile. Checked only where the server terminates TLS itself. To install
  non-adherent anyway, acknowledge the choice with
  `modules.tlsConfigurator.operandTls.allowDisabled: true`. The reconciler then
  logs a warning on every pass.

The adherence check reads the `APIServer` CR with Helm's `lookup`, which
returns nothing during `helm template` and `--dry-run`. In those modes the
cluster state is unknown and the check is skipped — rendering never fails on
something it cannot read.

There used to be a third guard here: installing on OpenShift >= 4.22 with the
module disabled failed unless `modules.tlsConfigurator.allowDisabled: true`
acknowledged it. That guard is gone, the module is optional at every OpenShift
version, and the key has been removed. A values file or CR that still sets it
is accepted and ignored, so nothing needs changing on upgrade.

### Why the platform matters

It is not only that `config.openshift.io/v1` is absent off OpenShift. On
OpenShift, `openshift.useServiceCa` (default `true`) makes the chart request a
service-CA certificate and set `HTTP_SERVER_TLS_ENABLED=true`, so the server is
a real TLS server and is in scope for the cluster-wide profile. On plain
Kubernetes that resolves to `false`, the server listens on plain HTTP, and TLS
terminates at your ingress controller — there is no `tls.Config` in the RHTPA
pods for a profile to apply to. Protocol versions and ciphers are configured on
the ingress controller there (for ingress-nginx, `ssl-protocols` /
`ssl-ciphers` in its ConfigMap), and changing those rolls the controller rather
than the RHTPA pods.

More detail:

- [`docs/tls-configurator/DEPLOYMENT.md`](../../docs/tls-configurator/DEPLOYMENT.md)
  — per-platform configuration, verification and troubleshooting.
- [`docs/tls-configurator/TLS_ADHERENCE.md`](../../docs/tls-configurator/TLS_ADHERENCE.md)
  — `tlsAdherence`, the rollout hash, and the upstream packages used.
- [`devel/README.md`](../../devel/README.md) — runnable CRC walkthrough.
