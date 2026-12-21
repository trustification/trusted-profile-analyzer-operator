/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package e2e

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	fieldInitialization  = "initialization"
	fieldMode            = "mode"
	fieldSize            = "size"
	fieldIamAuth         = "iamAuth"
	fieldCreateDatabase  = "createDatabase"
	fieldCreateImporters = "createImporters"
	modePsql             = "psql"
	modeTrustd           = "trustd"
	importersSecretKey   = "importers.json"
	storageFilesystem    = "filesystem"
	hookAnnotation       = "helm.sh/hook"
	hookInitOrder        = "pre-install,pre-upgrade"

	// Bootstrap (admin) connection used by the create-database job, distinct
	// from the application connection in testDatabaseValues.
	testAdminDatabase = "postgres"
	testAdminUser     = "admin"
	testAdminPassword = "adminpass"

	// trustdBinary is the operand executable the init jobs exec in trustd
	// mode. Same spelling as the mode it implements, kept as its own name
	// because the two are different things.
	trustdBinary = modeTrustd
)

// The commands the two init jobs run in trustd mode.
var (
	trustdProvisionCommand = []interface{}{trustdBinary, "db", "provision"}
	trustdImportersCommand = []interface{}{
		trustdBinary, "db", "importers", "--file", "/etc/init-data/importers.json",
	}
)

// testAdminValues is the top-level `createDatabase` block: the bootstrap
// connection the create-database job authenticates with.
func testAdminValues() map[string]interface{} {
	return map[string]interface{}{
		fieldName:     testAdminDatabase,
		fieldUsername: testAdminUser,
		fieldPassword: testAdminPassword,
	}
}

// initValues is a minimal set of values with both psql-capable init jobs
// enabled, which is what the initialization mode switches over.
func initValues() map[string]interface{} {
	return map[string]interface{}{
		fieldAppDomain: testAppDomain,
		fieldStorage: map[string]interface{}{
			fieldType: storageFilesystem,
			fieldSize: "10Gi",
		},
		fieldDatabase: testDatabaseValues(),
		fieldMetrics:  map[string]interface{}{fieldEnabled: false},
		fieldTracing:  map[string]interface{}{fieldEnabled: false},
		fieldModules: map[string]interface{}{
			fieldCreateDatabase:  map[string]interface{}{fieldEnabled: true},
			fieldCreateImporters: map[string]interface{}{fieldEnabled: true},
		},
		fieldCreateDatabase: testAdminValues(),
	}
}

func withInitMode(v map[string]interface{}, mode string) map[string]interface{} {
	v[fieldInitialization] = map[string]interface{}{fieldMode: mode}
	return v
}

// findResourceByName returns the first rendered document of the given kind
// whose name matches, or nil.
func findResourceByName(t *testing.T, docs []string, kind, name string) map[string]interface{} {
	t.Helper()
	for _, doc := range docs {
		obj, err := parseYAMLDoc(doc)
		if err != nil || obj[fieldKind] != kind {
			continue
		}
		metadata, _ := obj[fieldMetadata].(map[string]interface{})
		if n, _ := metadata[fieldName].(string); n == name {
			return obj
		}
	}
	return nil
}

// envNameCount counts how often an env var name appears, to catch a key
// emitted twice (the last one wins, silently).
func envNameCount(envList []interface{}, name string) int {
	count := 0
	for _, e := range envList {
		env, _ := e.(map[string]interface{})
		if n, _ := env[fieldName].(string); n == name {
			count++
		}
	}
	return count
}

// TestHelmRenderInitializationDefaultsToTrustd pins the shipped default:
// values.yaml sets `initialization.mode: trustd`, so a release that says
// nothing gets the init jobs running the operand binary.
//
// The default used to be psql. It moved with the product image: the image the
// chart pins no longer carries a `psql` client, and it does carry
// `trustd db provision` / `trustd db importers`, so psql mode cannot run
// there at all. Rendering it is still supported for an image that has the
// client — see TestHelmRenderInitializationPsqlMode — but it is now an
// explicit opt-in rather than what an unconfigured release gets.
func TestHelmRenderInitializationDefaultsToTrustd(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	docs := splitYAMLDocs(renderHelmChart(t, getChartPath(t), initValues()))

	assert.Nil(t, findResourceByName(t, docs, "ConfigMap", jobCreateDb),
		"the init.sql ConfigMap belongs to psql mode only")
	require.NotNil(t, findResourceByName(t, docs, "Secret", jobCreateImporters),
		"the importers Secret should be rendered by default")

	createDb := containerByName(jobPodSpec(t, docs, jobCreateDb), "containers", "job")
	require.NotNil(t, createDb, "create-db job container should be rendered")
	assert.Equal(t, trustdProvisionCommand, createDb["command"],
		"create-db should run `trustd db provision` by default")

	createImporters := containerByName(jobPodSpec(t, docs, jobCreateImporters), "containers", "job")
	require.NotNil(t, createImporters, "create-importers job container should be rendered")
	assert.Equal(t, trustdImportersCommand, createImporters["command"],
		"create-importers should run `trustd db importers` by default")
}

// TestHelmRenderInitializationPsqlMode keeps the psql rendering path covered
// now that it is no longer the default. It needs an image carrying a psql
// client, which the pinned product image no longer is, so nothing here
// asserts that the jobs would succeed at runtime — only that the chart still
// renders the mode for a release that supplies such an image.
func TestHelmRenderInitializationPsqlMode(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	docs := splitYAMLDocs(renderHelmChart(t, getChartPath(t), withInitMode(initValues(), modePsql)))

	require.NotNil(t, findResourceByName(t, docs, "ConfigMap", jobCreateDb),
		"the init.sql ConfigMap should be rendered in psql mode")
	assert.Nil(t, findResourceByName(t, docs, "Secret", jobCreateImporters),
		"the importers Secret belongs to trustd mode only")

	createDb := containerByName(jobPodSpec(t, docs, jobCreateDb), "containers", "job")
	require.NotNil(t, createDb, "create-db job container should be rendered")
	assert.Contains(t, containerScript(createDb), "psql",
		"create-db should run psql in psql mode")

	createImporters := containerByName(jobPodSpec(t, docs, jobCreateImporters), "containers", "job")
	require.NotNil(t, createImporters, "create-importers job container should be rendered")
	assert.Contains(t, containerScript(createImporters), "psql",
		"create-importers should run psql in psql mode")
}

// TestHelmRenderInitializationTrustdMode covers the trustd mode: the jobs run
// the operand binary, the init.sql ConfigMap disappears and the importer
// configurations travel in a Secret instead of a psql argument.
func TestHelmRenderInitializationTrustdMode(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	docs := splitYAMLDocs(renderHelmChart(t, getChartPath(t), withInitMode(initValues(), modeTrustd)))

	assert.Nil(t, findResourceByName(t, docs, "ConfigMap", jobCreateDb),
		"the init.sql ConfigMap should not be rendered in trustd mode")

	createDbPod := jobPodSpec(t, docs, jobCreateDb)
	createDb := containerByName(createDbPod, "containers", "job")
	require.NotNil(t, createDb, "create-db job container should be rendered")
	assert.Equal(t, trustdProvisionCommand, createDb["command"],
		"create-db should run `trustd db provision`")
	assert.NotContains(t, mountPaths(createDb), "/etc/init-data",
		"create-db needs no init-data mount in trustd mode")

	env := containerEnv(createDb)
	// The connection is the bootstrap one from `createDatabase`...
	value, ok := envValue(env, "TRUSTD_DB_USER")
	assert.True(t, ok && value == testAdminUser,
		"create-db should connect with the createDatabase credentials")
	// ...while the role it provisions is the application one.
	value, ok = envValue(env, "TRUSTD_DB_PROVISION_USER")
	assert.True(t, ok && value == testDatabaseValues()[fieldUsername],
		"create-db should provision the application user")
	value, ok = envValue(env, "TRUSTD_DB_PROVISION_NAME")
	assert.True(t, ok && value == testDatabaseValues()[fieldName],
		"create-db should provision the application database")
	_, ok = envValue(env, "TRUSTD_DB_PROVISION_PASSWORD")
	assert.True(t, ok, "create-db should pass the application password")

	secret := findResourceByName(t, docs, "Secret", jobCreateImporters)
	require.NotNil(t, secret, "the importers Secret should be rendered in trustd mode")
	stringData, _ := secret["stringData"].(map[string]interface{})
	require.Contains(t, stringData, importersSecretKey, "the Secret should carry importers.json")
	assert.Contains(t, stringData[importersSecretKey], "redhat-sboms",
		"importers.json should hold the configured importers")
	metadata, _ := secret[fieldMetadata].(map[string]interface{})
	annotations, _ := metadata["annotations"].(map[string]interface{})
	assert.Equal(t, hookInitOrder, annotations[hookAnnotation],
		"the Secret must exist before the job that reads it")

	createImportersPod := jobPodSpec(t, docs, jobCreateImporters)
	createImporters := containerByName(createImportersPod, "containers", "job")
	require.NotNil(t, createImporters, "create-importers job container should be rendered")
	assert.Equal(t, trustdImportersCommand, createImporters["command"],
		"create-importers should run `trustd db importers`")
	assert.Contains(t, mountPaths(createImporters), "/etc/init-data",
		"create-importers should mount the importers Secret")
	assert.True(t, volumeNames(createImportersPod)["init-data"],
		"create-importers should carry the init-data volume")

	importerEnv := containerEnv(createImporters)
	value, ok = envValue(importerEnv, "TRUSTD_DB_MIN_CONN")
	assert.True(t, ok && value == "1", "importer seeding should hold a single connection")
	value, ok = envValue(importerEnv, "TRUSTD_DB_MAX_CONN")
	assert.True(t, ok && value == "1", "importer seeding should hold a single connection")
	assert.Equal(t, 1, envNameCount(importerEnv, "TRUSTD_DB_MIN_CONN"),
		"TRUSTD_DB_MIN_CONN should be emitted once")
}

// TestHelmRenderInitializationImportersHookOrder pins the hook move: the
// importers are seeded before the application starts, in either mode.
func TestHelmRenderInitializationImportersHookOrder(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	for _, mode := range []string{modePsql, modeTrustd} {
		t.Run(mode, func(t *testing.T) {
			docs := splitYAMLDocs(renderHelmChart(t, getChartPath(t), withInitMode(initValues(), mode)))
			job := findResourceByName(t, docs, "Job", jobCreateImporters)
			require.NotNil(t, job, "create-importers job should be rendered")
			metadata, _ := job[fieldMetadata].(map[string]interface{})
			annotations, _ := metadata["annotations"].(map[string]interface{})
			assert.Equal(t, hookInitOrder, annotations[hookAnnotation],
				"create-importers should run before the application starts")
			assert.Equal(t, "40", annotations["helm.sh/hook-weight"],
				"create-importers should still run after migrate-database")
		})
	}
}

// TestHelmRenderInitializationRejectsUnknownMode covers both guards: the
// schema enum, which is what `helm install` reports, and the `fail` in the
// shared helper, which is what catches it on a render path that does not
// apply values.schema.json.
func TestHelmRenderInitializationRejectsUnknownMode(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	_, stderr, err := tryRenderHelmChart(t, getChartPath(t), withInitMode(initValues(), "pgcli"))
	require.Error(t, err, "an unknown initialization mode should not render")
	assert.Contains(t, stderr, "'/initialization/mode'",
		"the schema should name the offending key")

	// Same value, schema validation skipped: the template guard has to catch it.
	_, stderr, err = tryRenderHelmChart(t, getChartPath(t), withInitMode(initValues(), "pgcli"),
		"--skip-schema-validation")
	require.Error(t, err, "the template guard should refuse an unknown mode on its own")
	assert.Contains(t, stderr, "initialization.mode must be psql or trustd",
		"the failure should name the accepted modes")
}

// TestHelmRenderInitializationTrustdRejectsIamApplicationRole covers the one
// combination trustd cannot express: `trustd db provision` always sets a
// password and never grants `rds_iam`, so it cannot create an application
// role that logs in with an RDS IAM token.
func TestHelmRenderInitializationTrustdRejectsIamApplicationRole(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	values := withInitMode(awsValues(), modeTrustd)
	values[fieldCcoRds] = map[string]interface{}{fieldEnabled: true, fieldRegion: testRegionUSEast1}
	enableInitJobs(values, testAdminValues())

	_, stderr, err := tryRenderHelmChart(t, getChartPath(t), values)
	require.Error(t, err, "trustd mode with an IAM application role should not render")
	assert.Contains(t, stderr, "cannot provision an application role that uses RDS IAM",
		"the failure should explain the unsupported combination")
}

// TestHelmRenderInitializationTrustdAdminIamAuth covers the supported RDS IAM
// shape: the bootstrap connection authenticates with a token while the
// application role keeps a password. trustd mints the token itself, so the
// psql-only `rds-auth-token` init container must not appear.
func TestHelmRenderInitializationTrustdAdminIamAuth(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	values := withInitMode(awsManualValues(), modeTrustd)
	values[fieldCcoRds] = map[string]interface{}{fieldEnabled: true, fieldRegion: testRegionUSEast1}
	database, _ := values[fieldDatabase].(map[string]interface{})
	database[fieldIamAuth] = false
	admin := testAdminValues()
	delete(admin, fieldPassword)
	admin[fieldIamAuth] = true
	enableInitJobs(values, admin)

	docs := splitYAMLDocs(renderHelmChart(t, getChartPath(t), values))

	podSpec := jobPodSpec(t, docs, jobCreateDb)
	assert.Nil(t, containerByName(podSpec, "initContainers", tokenInitContainer),
		"trustd mints the RDS token itself, so no %s init container is needed", tokenInitContainer)
	names := volumeNames(podSpec)
	assert.True(t, names["cloud-credentials"], "manual mode needs the CCO credentials volume")
	assert.True(t, names["bound-sa-token"], "manual mode needs the projected SA token")

	container := containerByName(podSpec, "containers", "job")
	require.NotNil(t, container, "create-db job container should be rendered")
	env := containerEnv(container)
	value, ok := envValue(env, "TRUSTD_DB_IAM_AUTH")
	assert.True(t, ok && value == "true", "the bootstrap connection should use IAM auth")
	value, ok = envValue(env, "TRUSTD_DB_SSLMODE")
	assert.True(t, ok && value == "require", "RDS IAM auth mandates TLS")
	_, ok = envValue(env, "TRUSTD_DB_PASSWORD")
	assert.False(t, ok, "the bootstrap connection should not carry a static password")
	_, ok = envValue(env, "TRUSTD_DB_PROVISION_PASSWORD")
	assert.True(t, ok, "the provisioned application role still needs a password")
	assert.Contains(t, mountPaths(container), "/var/run/secrets/cloud",
		"manual mode should mount the CCO credentials")
	assert.NotContains(t, strings.Join([]string{containerScript(container)}, ""), "psql",
		"trustd mode should not shell out to psql")
}
