{{/* Initialization mode, shared by database and importer setup. Arguments: root context. */}}
{{- define "trustification.initialization.mode" -}}
{{- $mode := (.Values.initialization).mode | default "psql" -}}
{{- if not (has $mode (list "psql" "trustd")) -}}
{{- fail "initialization.mode must be psql or trustd" -}}
{{- end -}}
{{- $mode -}}
{{- end -}}

{{/*
Initialization image. Arguments: module context (root, module).

Both modes default to the RHTPA application image, which ships the PostgreSQL
client as well as `trustd`. This deviates from upstream trustify, where psql
mode defaults to docker.io/library/postgres; that image is not reachable from a
disconnected cluster. Explicit per-job image overrides still win.
*/}}
{{- define "trustification.initialization.image" -}}
{{- $image := dict "root" .root "image" (.module.image | default dict) "defaults" .root.Values.image -}}
image: {{ include "trustification.common.imageName" $image | quote }}
imagePullPolicy: {{ include "trustification.common.imagePullPolicy" $image | quote }}
{{- end -}}
