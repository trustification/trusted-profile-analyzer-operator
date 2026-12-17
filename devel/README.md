# crc
```console 
  crc start --cpus 8 --memory 32768 --disk-size 80
  oc login -u kubeadmin https://api.crc.testing:6443
  oc new-project trustify
  oc get secret -n openshift-ingress router-certs-default -o go-template='{{index .data "tls.crt"}}' | base64 -d > tls.crt
  oc create configmap crc-trust-anchor --from-file=tls.crt -n trustify
  rm tls.crt
```

# Credentials must come from a Secret

The chart schema rejects an inline literal for every credential in the CR:

- `database.password`
- `createDatabase.password`, `migrateDatabase.password`
- `oidc.clients.*.clientSecret`
- `exploitIntelligence.oidc.clientSecret`

Each takes only a `valueFrom.secretKeyRef`:

```yaml
  password:
    valueFrom:
      secretKeyRef:
        name: rhtpa-database-credentials
        key: password
```

The reason is OLM role aggregation. The owned CRD is aggregated into the built-in
`admin`/`edit`/`view` ClusterRoles, so `kubectl get trustedprofileanalyzer -n <ns>`
returns the whole spec to anyone holding plain `view` on the namespace — including
users who cannot read Secrets there. A literal in the spec leaks the database account
and the Keycloak client credentials to them; the `secretKeyRef` indirection keeps the
value behind Secret RBAC. The reference is name-only and always resolves in the CR's
own namespace.

The sample CRs in this directory expect:

```console
  oc create secret generic rhtpa-database-credentials \
    --from-literal=password=trustify1234 -n trustify
```

`storage.accessKey` / `storage.secretKey` are *not* covered by this restriction yet —
they still accept a literal.

# Ingress trust anchor (OCP)

On a cluster whose default ingress certificate is self-signed, the Keycloak route
(`sso<APP_DOMAIN>`) is served with a certificate that trustd does not trust: it only loads
the OpenShift Service CA plus the system roots. The server then fails to start with

```
Error: error sending request for url (https://sso-.../realms/trustify/.well-known/openid-configuration)
Caused by:
  client error (Connect)
  ... certificate verify failed ... (self-signed certificate in certificate chain)
```

Export the router CA and hand it to the chart as an additional trust anchor:

```console
  oc get secret router-ca -n openshift-ingress-operator -o go-template='{{index .data "tls.crt"}}' | base64 -d > tls.crt
  # If that secret does not exist (custom ingress certificate), take the serving chain instead:
  #   oc extract secret/router-certs-default -n openshift-ingress --keys=tls.crt --to=.
  oc create configmap ingress-trust-anchor --from-file=tls.crt -n trustify
  rm tls.crt
```

`trusted-profile-analyzer-ocp-cco-manual-aws-s3.yaml` already references it:

```yaml
  tls:
    additionalTrustAnchor: /etc/trust-anchor/tls.crt

  extraVolumes:
  - name: trust-anchor
    configMap:
      name: ingress-trust-anchor

  extraVolumeMounts:
  - name: trust-anchor
    readOnly: true
    mountPath: /etc/trust-anchor
```

`extraVolumes`/`extraVolumeMounts` are chart-wide, so the server, the importer and the init
jobs all get the mount. Set this in the CR, not on the Deployment — the operator reconciles
the Deployment back every minute. On a cluster with a properly trusted ingress certificate
none of this is needed. `oidc.insecure: true` unblocks the same failure by skipping TLS
verification against the issuer entirely — development only.

Verify the chain with:

```console
  openssl s_client -connect sso$APP_DOMAIN:443 -showcerts </dev/null 2>/dev/null | grep -E "^(depth|verify)"
```

# Infrastructure deployment with helm-chart
  This will deploy postgresql, keycloak and otelcol
- Download the repo https://github.com/trustification/trustify-helm-charts/ 
```console 
  NAMESPACE=trustify APP_DOMAIN=-$NAMESPACE.$(oc -n openshift-ingress-operator get ingresscontrollers.operator.openshift.io default -o jsonpath='{.status.domain}')
```
then to install helm-chart
```console 
  helm upgrade --install --dependency-update -n $NAMESPACE infrastructure charts/trustify-infrastructure --values values-ocp-no-aws-crc.yaml  --set-string keycloak.ingress.hostname=sso$APP_DOMAIN --set-string appDomain=$APP_DOMAIN
```
or if you want to enable metrics and tracing
```console 
  helm upgrade --install --dependency-update -n $NAMESPACE infrastructure charts/trustify-infrastructure --values values-ocp-no-aws-crc.yaml  --set-string keycloak.ingress.hostname=sso$APP_DOMAIN --set-string appDomain=$APP_DOMAIN --set tracing.enabled=true --set metrics.enabled=true --set-string collector.endpoint="http://infrastructure-otelcol:4317"
```

# Container repository
- Replace ```registry.redhat.io/rhtpa/rhtpa-rhel10-operator``` occurrences with your registry like quay.io/<your_username>/rhtpa-rhel10-operator 
  or map on the crc/ocp with a registry mirroring 
  
```console
apiVersion: config.openshift.io/v1
kind: ImageDigestMirrorSet
metadata:
  name: rhtap-tp
spec:
  imageDigestMirrors:
    - mirrorSourcePolicy: AllowContactingSource
      mirrors:
        - quay.io/<your_username>/rhtpa-rhel10
      source: registry.redhat.io/rhtpa/rhtpa-rhel10
 ```
  

- Replace IF NEEDED the image ```registry.redhat.io/rhtpa/rhtpa-rhel10``` in the makefile 

# Builds the operator
```console
  make podman-build
  make podman-push
 ```
update the operator sha and then run
```console
  make bundle-build
  make bundle-push
  operator-sdk run bundle -n trustify quay.io/<your_username>/rhtpa-rhel10-operator-bundle:v3.2.0
```

# Deploy an instance for development or demo
From the UI or from cli with the values of trustify of namespace and services configured from helm-chart infrastructure
Note: Storage filesystem is only for development/demo installation purposes, storage filesystem isn't designed for production or upgrades between different versions

```console
kubectl apply -f trusted-profile-analyzer-demo.yaml
```

# Cloud Credential Operator (CCO) integration

Use this when you want the operator to obtain S3 (and optionally RDS IAM) credentials
through OpenShift CCO instead of static access keys in the CR.

## CCO disabled (the default)

CCO is entirely opt-in: `spec.cloudProvider` is the master toggle. Leave it unset — on a
non-STS cluster, or on plain Kubernetes — and the whole feature renders to nothing:

- No `CredentialsRequest` is created. The template is wrapped in
  `{{- if .Values.cloudProvider }}`, which also keeps the chart installable on clusters
  where the `cloudcredential.openshift.io` CRD does not exist.
- No CCO volumes, mounts or environment variables are injected. `ccoMode: manual` alone
  does nothing: the manual/STS path requires *both* `cloudProvider` and `ccoMode: manual`,
  so there is no `cloud-credentials` volume, no projected `bound-sa-token`, and no
  `AWS_SHARED_CREDENTIALS_FILE` / `AWS_WEB_IDENTITY_TOKEN_FILE` / `AWS_ROLE_ARN` /
  `AWS_REGION`.
- No RDS IAM auth. That path also requires both `cloudProvider` and `ccoRds.enabled`, so
  no `TRUSTD_DB_IAM_AUTH` / `TRUSTD_DB_IAM_REGION` is set.

The pre-CCO configuration contract is unchanged:

- With `storage.type: s3` you must supply `storage.accessKey` / `storage.secretKey`
  yourself (literal values or your own `valueFrom` secret reference); they are rendered
  into `TRUSTD_S3_ACCESS_KEY` / `TRUSTD_S3_SECRET_KEY` as before.
- `database.password` is still required — omitting it fails the render with
  `Missing value for database password`. It must be a Secret reference; see
  [Credentials must come from a Secret](#credentials-must-come-from-a-secret).
- `TRUSTD_DB_SSLMODE` follows `database.sslMode` (default `allow`); it is **not** forced
  to `require`.

Two pieces of the feature ship unconditionally in the bundle but stay inert: the
ClusterRole granting access to `credentialsrequests` (an RBAC rule for an API group that
is absent simply matches nothing) and the `features.operators.openshift.io/token-auth-aws`
annotation (the console only renders the role-ARN field on clusters whose credentials mode
is `Manual`).

## Check the cluster's CCO mode

```console
oc get cloudcredential cluster -o jsonpath='{.spec.credentialsMode}'
```

If it returns `Manual` (the default on STS/WIF clusters), CCO does **not** turn
`CredentialsRequest` objects into Secrets automatically. The operator still renders a
`CredentialsRequest` when `spec.cloudProvider` is set, but CCO ignores it — you must
pre-provision the IAM role and the Secret yourself with `ccoctl` before deploying the CR.
This matches `ccoMode: manual` (STS) in the CR.

## Naming constraint

The pods mount a Secret named `<cr-name>-cloud-creds` in the CR's namespace. For the demo
CR `rhtpa-demo` in namespace `trustify`, the Secret must be `rhtpa-demo-cloud-creds`.
The standalone `cco/aws-credentialRequest.yaml` must produce exactly that `secretRef`.

## 1. Prepare devel/cco/credentialRequest.yaml

Set the `secretRef` to match `<cr-name>-cloud-creds` / the CR namespace, list the
ServiceAccounts the role may be assumed by, and keep `cloudTokenPath` for manual/STS mode:

```yaml
apiVersion: cloudcredential.openshift.io/v1
kind: CredentialsRequest
metadata:
  name: rhtpa-demo-cloud-creds
  namespace: openshift-cloud-credential-operator
spec:
  secretRef:
    name: rhtpa-demo-cloud-creds      # must equal <cr-name>-cloud-creds
    namespace: trustify               # the CR's namespace
  serviceAccountNames:
    - default                         # the SA the trustd pods run as
  cloudTokenPath: /var/run/secrets/openshift/serviceaccount/token
  providerSpec:
    apiVersion: cloudcredential.openshift.io/v1
    kind: AWSProviderSpec
    statementEntries:
      - effect: Allow
        action:
          - "s3:GetObject"
          - "s3:PutObject"
          - "s3:DeleteObject"
          - "s3:ListBucket"
          - "s3:GetBucketLocation"
          - "s3:ListBucketMultipartUploads"
          - "s3:AbortMultipartUpload"
          - "s3:ListMultipartUploadParts"
          - "rds-db:connect"
        resource: "*"
```

`serviceAccountNames` is what `ccoctl` turns into the role's trust policy — one
`system:serviceaccount:<secretRef.namespace>:<name>` condition per entry. The chart
creates no ServiceAccount and sets no `modules.*.serviceAccountName`, so the pods run as
`default` in the release namespace. If you do set `modules.<name>.serviceAccountName` in
the CR, list those names here instead — a mismatch is not caught at deploy time, it shows
up later as `AccessDenied`/`InvalidIdentityToken` when a pod calls S3.

## 2. Provision the IAM role and Secret with ccoctl (before deploying the CR)

```console
# Extract the ccoctl binary matching your cluster (once)

oc extract secret/pull-secret -n openshift-config --to=- > ~/pull-secret.json
 chmod 600 ~/pull-secret.json

oc get secret/pull-secret -n openshift-config \
    -o jsonpath='{.data.\.dockerconfigjson}' | base64 -d > ~/pull-secret.json

RELEASE_IMAGE=$(oc get clusterversion version -o jsonpath='{.status.desired.image}')

CCO_IMAGE=$(oc adm release info --image-for='cloud-credential-operator' "$RELEASE_IMAGE")

oc image extract $CCO_IMAGE --file="/usr/bin/ccoctl" -a ~/pull-secret.json
  chmod 775 ccoctl

# Point ccoctl at a directory containing the CredentialsRequest above
mkdir -p /tmp/credreqs && cp devel/cco/aws-credentialRequest.yaml /tmp/credreqs/

# Derive the cluster's region and IAM OIDC provider ARN.
# The ARN is arn:aws:iam::<account>:oidc-provider/<issuer-host>, where <issuer-host>
# is the serviceAccountIssuer with the https:// prefix stripped and no trailing slash.
REGION=$(oc get infrastructure cluster -o jsonpath='{.status.platformStatus.aws.region}')

ISSUER=$(oc get authentication cluster -o jsonpath='{.spec.serviceAccountIssuer}')

ACCOUNT=$(oc get secret installer-cloud-credentials -n openshift-image-registry \
    -o jsonpath='{.data.credentials}' | base64 -d | sed -n 's/.*iam::\([0-9]*\):.*/\1/p')

OIDC_ARN="arn:aws:iam::${ACCOUNT}:oidc-provider/${ISSUER#https://}"

# Sanity check (optional, needs the aws CLI): the ARN must appear in this list
aws iam list-open-id-connect-providers

# Create IAM role(s) + the Secret manifest, reusing the cluster's OIDC provider.
# Requires AWS credentials in the environment (AWS_ACCESS_KEY_ID/AWS_SECRET_ACCESS_KEY
# or AWS_PROFILE) with IAM write permissions.
./ccoctl aws create-iam-roles \
  --name=rhtpa-demo \
  --region="$REGION" \
  --credentials-requests-dir=/tmp/credreqs \
  --identity-provider-arn="$OIDC_ARN" \
  --output-dir=/tmp/cco-output

# Apply the generated Secret manifest to the cluster
oc apply -f /tmp/cco-output/manifests/trustify-rhtpa-demo-cloud-creds-credentials.yaml
```

> **Troubleshooting**
>
> - `failed to get IAM Identity Provider: ... ValidationError: Invalid resource type in
>   ARN` — `--identity-provider-arn` was not an `oidc-provider` ARN; most often the raw
>   issuer URL (with `https://`), a role ARN, or a bucket ARN was passed instead.
> - `error while creating Role policy document ...: CredentialsRequest must provide
>   ServieAccounts to bind the Role policy to` (sic) — `spec.serviceAccountNames` is
>   missing or empty in the CredentialsRequest from step 1.

`ccoctl` prints the **role ARN** it created — copy it into `spec.cloudCredentials.aws.stsIAMRoleARN`
in the CR (next step).

## 3. Enable CCO in devel/trusted-profile-analyzer-ocp.yaml

Add the CCO block to `spec` and switch storage from `filesystem` to `s3` (CCO credentials
are only used by S3/RDS). Do **not** set `storage.accessKey`/`storage.secretKey` — in
manual/STS mode the AWS SDK uses the projected SA token and role instead.

```yaml
spec:
  appDomain: -change-me

  cloudProvider: aws
  ccoMode: manual
  cloudCredentials:
    aws:
      statementEntries:
        - effect: Allow
          action:
            - "s3:GetObject"
            - "s3:PutObject"
            - "s3:DeleteObject"
            - "s3:ListBucket"
            - "s3:GetBucketLocation"
            - "s3:ListBucketMultipartUploads"
            - "s3:AbortMultipartUpload"
            - "s3:ListMultipartUploadParts"
          resource: "*"
      stsIAMRoleARN: "arn:aws:iam::<ACCOUNT_ID>:role/<role-name>"   # from ccoctl output

  storage:
    type: s3
    bucket: <your-bucket-name>
    region: <your-region>
```

The operator automatically injects the projected SA token volume, the
`/var/run/secrets/cloud` mount, and `AWS_SHARED_CREDENTIALS_FILE`,
`AWS_WEB_IDENTITY_TOKEN_FILE`, `AWS_ROLE_ARN` — no further changes needed.

## 4. Deploy the CR

```console
kubectl apply -f trusted-profile-analyzer-ocp.yaml
```

## Ordering summary

1. Edit `cco/aws-credentialRequest.yaml` (`secretRef` → `rhtpa-demo-cloud-creds` / `trustify`).
2. Run `ccoctl create-iam-roles` → note the role ARN, apply the generated Secret.
3. Edit `trusted-profile-analyzer-ocp-cco-manual-aws-s3.yaml` (add `cloudProvider`/`ccoMode`/`stsIAMRoleARN`, storage → s3).
4. `kubectl apply` the CR.

## Optional: RDS IAM auth on the same role

To reach an RDS database with IAM authentication instead of a static password, use
`trusted-profile-analyzer-ocp-cco-manual-aws-s3-rds.yaml` — a ready-made variant of the CR above. It
adds `ccoRds.enabled: true` / `ccoRds.region`, includes `rds-db:connect` in the
`statementEntries`, and drops `database.password`. Add `rds-db:connect` to
`cco/aws-credentialRequest.yaml` as well, before running `ccoctl`, so the role can
actually log in.

How the three init jobs authenticate:

- `migrate-database` runs `trustd db migrate`, which speaks IAM auth natively. It
  connects as `database.username`, which must therefore own the schema.
- `create-database` and `create-importers` shell out to `psql`, which cannot mint an RDS
  IAM token. Whenever the connection they make uses IAM auth, the chart prepends an
  `rds-auth-token` init container — the operator image, which carries a small helper of
  that name — that mints a token onto a shared in-memory volume; the job reads it into
  `PGPASSWORD`. The image is `ccoRds.tokenImage` if you set it, otherwise
  `ccoRds.defaultTokenImage`, which the operator injects from the optional
  `RELATED_IMAGE_RDS_AUTH_TOKEN` env var (added by the `config/rds-auth-token` kustomize
  component, enabled from `config/default/kustomization.yaml`; see `watches.yaml` for the
  injection). Set `ccoRds.tokenImage` by hand to pin a specific image, to run the chart
  standalone, or when the operator was deployed with that component disabled.

None of this touches a deployment that is not using RDS IAM auth: those jobs still exec
`psql` directly, exactly as before.

IAM auth is chosen per connection, not globally, and `iamAuth` is the switch — set it on
any database block to override `ccoRds.enabled` for that one connection.
`create-database` bootstraps the database and the login role, and the RDS master user it
connects as normally still has a
password — so the CR sets `createDatabase.iamAuth: false` and points the password at a
Secret. The `trustify` role that job creates is granted `rds_iam` instead of a password,
which is why `create-importers`, connecting as that role, does need the init container.

# TLS configurator — configuring it per platform

The `tlsConfigurator` module is OpenShift-only. Which setting is correct depends
on where you deployed the operator.

| Platform | `.spec.modules.tlsConfigurator.enabled` | What happens otherwise |
|---|---|---|
| OpenShift (any version) | optional, recommended | Nothing — the chart does not force the choice |
| Plain Kubernetes | `false` — the default | Install fails if you enable it |

From OpenShift 5.1 the cluster-wide default TLS profile is `Modern`
(TLS 1.3 only) rather than `Intermediate`, so a cluster with no
`.spec.tlsSecurityProfile` is already on TLS 1.3. The reconciler reads the
cluster version and resolves an unset profile accordingly.

Full reference, including `tlsAdherence` and post-quantum:
[`docs/tls-configurator/DEPLOYMENT.md`](../docs/tls-configurator/DEPLOYMENT.md).

## Which platform am I on?

```console
# OpenShift if this returns a version; empty/error means plain Kubernetes
kubectl get clusterversion version -o jsonpath='{.status.desired.version}{"\n"}'

# The cluster-wide TLS profile and adherence policy (OpenShift only)
kubectl get apiserver cluster -o jsonpath='{.spec.tlsSecurityProfile}{"\n"}'
kubectl get apiserver cluster -o jsonpath='{.spec.tlsAdherence}{"\n"}'
```

## OpenShift

Add this to your `TrustedProfileAnalyzer` CR (`trusted-profile-analyzer-demo.yaml`
already uses the `modules:` block — put it alongside `server:` and `importer:`):

```yaml
spec:
  modules:
    tlsConfigurator:
      enabled: true
      # Deployments to roll when the cluster TLS configuration changes.
      # These are *rendered* names: the server Deployment renders as "server".
      targetDeployments:
        - server
      # Optional: force TLS 1.3 + hybrid post-quantum X25519MLKEM768.
      pqc:
        enabled: true
      # Optional: periodic drift correction (default 5m).
      resyncPeriod: 5m
```

Apply and check the reconciler came up:

```console
kubectl apply -f devel/trusted-profile-analyzer-demo.yaml
oc -n trustify rollout status deployment/tls-configurator
oc -n trustify logs deployment/tls-configurator
```

The log reports the cluster's `tlsAdherence` policy on the first reconcile.
Inspect the inputs and the resulting `crypto/tls.Config` with the same binary:

```console
oc -n trustify exec deployment/tls-configurator -- \
  /usr/local/bin/tls-configurator --action=get-cluster
oc -n trustify exec deployment/tls-configurator -- \
  /usr/local/bin/tls-configurator --action=get-adherence
oc -n trustify exec deployment/tls-configurator -- \
  /usr/local/bin/tls-configurator --action=show-tlsconfig
oc -n trustify exec deployment/tls-configurator -- \
  /usr/local/bin/tls-configurator --action=validate
```

Verify the whole loop — change the cluster profile, watch the operand roll:

```console
oc -n trustify get deployment server \
  -o jsonpath='{.spec.template.metadata.annotations.rhtpa\.io/tls-config-hash}{"\n"}'

oc patch apiserver cluster --type=merge \
  -p '{"spec":{"tlsSecurityProfile":{"type":"Modern"}}}'

oc -n trustify rollout status deployment/server
oc -n trustify get deployment server \
  -o jsonpath='{.spec.template.metadata.annotations.rhtpa\.io/tls-config-hash}{"\n"}'   # changed
```

Tightening the cluster adherence policy rolls the workloads too, even though
the profile itself is unchanged:

```console
oc patch apiserver cluster --type=merge \
  -p '{"spec":{"tlsAdherence":"StrictAllComponents"}}'
oc -n trustify rollout status deployment/server
```

To install *without* the module, just leave it off — that is the chart
default and nothing has to be acknowledged:

```yaml
spec:
  modules:
    tlsConfigurator:
      enabled: false
```

This used to be refused on OpenShift 4.22+ unless `allowDisabled: true` was
also set. It no longer is, and that key has been removed; a CR still setting it
is accepted and ignored.

## Automated TLS 1.3 / PQC tests on CRC (`make e2e-crc`)

The manual checks above have an automated counterpart:

```console
make e2e-crc
```

It applies [`trusted-profile-analyzer-ocp-5-crc.yaml`](trusted-profile-analyzer-ocp-5-crc.yaml)
— the demo CR with `tlsConfigurator` **and** `pqc` **and** `operandTls` all on —
waits for the rollouts, and runs the `TestOpenShift*` tests in
[`test/e2e/tlsconfigurator_cluster_test.go`](../test/e2e/tlsconfigurator_cluster_test.go).

**This needs CRC (or any OpenShift); the minikube job cannot do it.** Off
OpenShift `openshift.useServiceCa` is false, so the chart never sets
`HTTP_SERVER_TLS_ENABLED`, the server listens on plain HTTP, and there is no
handshake in the RHTPA pods for a cluster profile to apply to — and the chart
refuses to enable the module there at all. The existing minikube
coverage can therefore only assert *rendered YAML*
(`test/e2e/tlsconfigurator_helm_rendering_test.go`), never a negotiated
connection.

What the suite asserts:

| Test | Checks |
|---|---|
| `TestOpenShiftClusterDefaultProfileMatchesTheVersion` | reports which default an unset profile means on this release (`Modern` from 5.1, `Intermediate` below) and that the reconciler this suite needs is installed |
| `TestOpenShiftTLSReconcilerIsRunning` | one available replica, `strategy: Recreate` (the reconciler must stay a singleton) |
| `TestOpenShiftOperandProfileIsPublished` | the operand ConfigMap carries `app.kubernetes.io/managed-by: tls-configurator`, `HTTP_SERVER_TLS_MIN_VERSION=1.3` and `X25519MLKEM768` in `HTTP_SERVER_TLS_GROUPS`, and no published list is empty |
| `TestOpenShiftServerConsumesOperandProfile` | the server reads it through an **optional** `envFrom`, and carries `rhtpa.io/tls-config-hash` |
| `TestOpenShiftServerNegotiatesTLS13WithPQC` | a real handshake with trustd negotiates TLS 1.3 **and** the hybrid post-quantum group |
| `TestOpenShiftServerHonorsThePublishedFloor` | a TLS 1.2-only client is refused when the cluster profile's floor is TLS 1.3, and accepted when it is not — the listener tracks the profile in both directions |
| `TestOpenShiftProfileChangeRollsServer` | changing the cluster profile moves the hash and rolls the workload (opt-in, see below) |

The handshake goes over a **port-forward to the server pod**, not through the
Route: a Route terminates TLS at the router, so dialling it would measure
HAProxy's settings rather than trustd's. Go's own client offers
`X25519MLKEM768` by default, so the assertion is that the server *selected* the
hybrid group, not merely that it tolerated a client demanding it.

Prerequisites: infrastructure and the operator installed as in the sections
above (`operator-sdk run bundle -n trustify <bundle-image>`), and
`oc login`. Then:

```console
# Override the namespace if the CR does not live in trustify
make e2e-crc E2E_NAMESPACE=trustify

# Or run the tests directly against an already-deployed instance
E2E_OPENSHIFT=1 E2E_NAMESPACE=trustify go test ./test/e2e -run TestOpenShift -v
```

`TestOpenShiftProfileChangeRollsServer` is skipped unless you also opt in,
because it patches `apiserver/cluster` — cluster-wide state that rolls the
kube-apiserver too, which on single-node CRC means minutes of churn with the
API briefly unavailable. The original profile is restored on cleanup:

```console
E2E_OPENSHIFT=1 E2E_CLUSTER_MUTATION=1 go test ./test/e2e -run TestOpenShiftProfileChange -v -timeout 40m
```

Without `E2E_OPENSHIFT=1` every test in that file skips, so `make test` and the
minikube workflow are unaffected.

A note on why this is not a GitHub Actions job: CRC needs a Red Hat pull
secret, ~4 vCPU / 11 GB RAM and a ~30 GB bundle, and takes 10–15 minutes to
start — more than a hosted runner can give. Run it locally, or on a
self-hosted runner against a real cluster.

## Plain Kubernetes (kind, minikube, EKS/GKE/AKS)

Leave the module out of the CR entirely — disabled is the default, so **no TLS
configurator configuration is needed**:

```yaml
spec:
  appDomain: -trustify.example.com
  ingress:
    className: nginx
  # no modules.tlsConfigurator block
```

Enabling it fails the install: there is no `config.openshift.io/v1` APIServer CR
to read, so the reconciler would retry forever without accomplishing anything.

There is a second reason it would be pointless. Off OpenShift the chart resolves
`openshift.useServiceCa` to `false`, so the server never gets
`HTTP_SERVER_TLS_ENABLED` and listens on plain HTTP — TLS terminates at your
ingress controller, and the RHTPA pods are not part of the handshake at all.

So on plain Kubernetes, TLS is configured in two places, neither of them the
TLS configurator:

```yaml
# 1. Certificates and hostnames -- via the CR, standard Ingress TLS
spec:
  ingress:
    className: nginx
    tls:
      - hosts:
          - server-trustify.example.com
        secretName: rhtpa-server-tls
    additionalAnnotations:
      cert-manager.io/cluster-issuer: letsencrypt-prod
```

```yaml
# 2. Protocol versions and ciphers -- on the ingress controller itself.
#    This is the plain-Kubernetes analogue of OpenShift's cluster-wide TLS
#    profile. Example for ingress-nginx; other controllers differ.
apiVersion: v1
kind: ConfigMap
metadata:
  name: ingress-nginx-controller
  namespace: ingress-nginx
data:
  ssl-protocols: "TLSv1.3"
  ssl-ciphers: "ECDHE-ECDSA-AES256-GCM-SHA384:ECDHE-RSA-AES256-GCM-SHA384"
```

Changing that rolls the ingress controller, not the RHTPA pods — which is
exactly why no configurator is needed here.

If detection is wrong for your cluster (it keys off `route.openshift.io/v1`),
override it in either direction with `.spec.openshift.enabled: true|false`.

# Cleanup an instance
From the UI
- Delete deployment rhtpa-operator-controller-manager 
- Delete subscription rhtpa-operator-v1-0-0-sub
- Delete catalogSource rhtpa-operator-catalog

