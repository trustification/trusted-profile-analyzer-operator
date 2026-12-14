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

Unlike upstream, both modes default to the product application image
(`.Values.image`): the productized chart must not pull from a non-Red Hat
registry, and the shipped image provides the PostgreSQL client used by the
`psql` mode. Explicit per-job overrides (`.module.image`) still win.
*/}}
{{- define "trustification.initialization.image" -}}
{{- $defaults := deepCopy .root.Values.image -}}
{{- $image := dict "root" .root "image" (.module.image | default dict) "defaults" $defaults -}}
image: {{ include "trustification.common.imageName" $image | quote }}
imagePullPolicy: {{ include "trustification.common.imagePullPolicy" $image | quote }}
{{- end -}}
