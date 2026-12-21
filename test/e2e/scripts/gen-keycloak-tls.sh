#!/usr/bin/env bash
#
# Generate a self-signed CA and a server certificate for the e2e Keycloak, and
# publish them as two secrets in the e2e namespace:
#
#   keycloak-tls  tls.crt / tls.key  mounted by the Keycloak deployment
#   keycloak-ca   ca.crt             mounted into the trustd server pod and
#                                    referenced by .spec.tls.additionalTrustAnchor
#
# Keycloak has to be reachable over HTTPS because trustd refuses a plain-http
# OIDC issuer: the `openid` crate validates the scheme before fetching the JWK
# set ("Url must use TLS: ..."), and the server exits at startup.
#
# Usage: gen-keycloak-tls.sh [namespace] [service-name]

set -euo pipefail

NAMESPACE="${1:-e2e-test}"
SERVICE="${2:-keycloak}"
FQDN="${SERVICE}.${NAMESPACE}.svc.cluster.local"

workdir="$(mktemp -d)"
trap 'rm -rf "${workdir}"' EXIT

openssl req -x509 -newkey rsa:2048 -nodes \
  -keyout "${workdir}/ca.key" -out "${workdir}/ca.crt" \
  -days 3650 -subj "/CN=rhtpa-e2e-ca" \
  -addext "basicConstraints=critical,CA:TRUE"

openssl req -newkey rsa:2048 -nodes \
  -keyout "${workdir}/tls.key" -out "${workdir}/tls.csr" \
  -subj "/CN=${FQDN}"

cat > "${workdir}/ext.cnf" <<EOF
subjectAltName=DNS:${SERVICE},DNS:${SERVICE}.${NAMESPACE},DNS:${SERVICE}.${NAMESPACE}.svc,DNS:${FQDN}
extendedKeyUsage=serverAuth
EOF

openssl x509 -req -in "${workdir}/tls.csr" \
  -CA "${workdir}/ca.crt" -CAkey "${workdir}/ca.key" -CAcreateserial \
  -days 3650 -out "${workdir}/tls.crt" -extfile "${workdir}/ext.cnf"

kubectl -n "${NAMESPACE}" create secret tls keycloak-tls \
  --cert="${workdir}/tls.crt" --key="${workdir}/tls.key" \
  --dry-run=client -o yaml | kubectl apply -f -

kubectl -n "${NAMESPACE}" create secret generic keycloak-ca \
  --from-file=ca.crt="${workdir}/ca.crt" \
  --dry-run=client -o yaml | kubectl apply -f -

echo "Created secrets keycloak-tls and keycloak-ca in namespace ${NAMESPACE} for ${FQDN}"
