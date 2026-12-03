{{/*
Initialization mode, shared by the database and importer setup jobs.

  * psql   - (default) the jobs shell out to the `psql` client, driving a SQL
             script (create-database) or an inline statement (create-importers)
  * trustd - the jobs run `trustd db provision` / `trustd db importers`, so the
             image needs no PostgreSQL client at all

`trustd` requires an operand image carrying those two subcommands. They are not
in every build: check that the image pinned in `.Values.image` has them before
switching, otherwise the hook jobs fail with "unrecognized subcommand".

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
