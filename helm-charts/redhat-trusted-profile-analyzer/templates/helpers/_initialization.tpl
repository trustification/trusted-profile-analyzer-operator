{{/*
Initialization mode, shared by the database and importer setup jobs.

  * trustd - (shipped default, see values.yaml) the jobs run
             `trustd db provision` / `trustd db importers`, so the image needs
             no PostgreSQL client at all
  * psql   - the jobs shell out to the `psql` client, driving a SQL script
             (create-database) or an inline statement (create-importers)

The product image no longer carries a `psql` client, so `psql` mode only works
with an image that supplies one; with the pinned image the jobs would fail at
runtime with "psql: command not found". Conversely `trustd` mode needs an image
carrying those two subcommands — older builds only have
`db create|migrate|refresh|data` and fail with "unrecognized subcommand".

The literal fallback below stays `psql` for the case where a release removes
the key altogether; values.yaml sets the mode explicitly, so that fallback is
not what an ordinary install gets.

Arguments: root context.
*/}}
{{- define "trustification.initialization.mode" -}}
{{- $mode := (.Values.initialization).mode | default "psql" -}}
{{- if not (has $mode (list "psql" "trustd")) -}}
{{- fail "initialization.mode must be psql or trustd" -}}
{{- end -}}
{{- $mode -}}
{{- end -}}

{{/*
Initialization image.

Upstream falls back to a stock `docker.io/library/postgres` image in `psql`
mode. This chart does not: both modes run the product image, which carries the
`psql` client as well as `trustd`, and pulling a community image is not an
option for a disconnected install. The helper exists so the job templates stay
aligned with upstream; an explicit per-job `image` override still wins.

Arguments (dict):
  * root - .
  * module - module object
*/}}
{{- define "trustification.initialization.image" }}
{{- include "trustification.common.defaultImage" (dict "root" .root "module" .module) }}
{{- end }}
