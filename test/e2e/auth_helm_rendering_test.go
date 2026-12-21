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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Rendering tests for the OIDC permission mappings in
// `templates/helpers/_auth.tpl`, ported from upstream `trustify-helm-charts`
// commits `42aac79` ("fix(auth): complete OIDC permission mappings") and
// `c31a721` ("test(auth): bind OIDC mapping assertions to the CLI client").
// Upstream expresses these as a helm-unittest suite; this chart has no
// helm-unittest, so the same assertions live here with the rest of the
// rendering tests.
//
// The permissions are plain strings to trustd — an operand that does not know
// `correlationOption` or `generate.sbom` yet ignores them — so the mappings
// can track upstream ahead of the product image.

const (
	authConfigMapName = "server-auth"
	authConfigKey     = "auth.yaml"
	cognitoType       = "cognito"
	clientFrontend    = "frontend"
	clientCli         = "cli"
)

// The four document permission sets, declared once. The chart derives the
// Cognito client from the same lists it gives the Keycloak scopes —
// `additionalPermissions` is the read set, and the `manager` group is the
// three write sets concatenated — so the two variants are asserted against
// one source here rather than against two transcriptions that could drift.
var (
	createDocumentPermissions = []string{
		"create.advisory", "create.correlationOption", "create.exploit",
		"create.exploitIntelligence", "create.importer", "create.metadata",
		"create.sbom", "create.sbomGroup", "create.weakness",
		"generate.sbom", "upload.dataset",
	}
	readDocumentPermissions = []string{
		"ai", "read.advisory", "read.correlationOption", "read.exploit",
		"read.exploitIntelligence", "read.importer", "read.metadata",
		"read.sbom", "read.sbomGroup", "read.systemInformation",
		"read.weakness",
	}
	updateDocumentPermissions = []string{
		"update.advisory", "update.correlationOption", "update.exploit",
		"update.importer", "update.metadata", "update.sbom",
		"update.sbomGroup", "update.weakness",
	}
	deleteDocumentPermissions = []string{
		"delete.advisory", "delete.correlationOption", "delete.exploit",
		"delete.importer", "delete.metadata", "delete.sbom",
		"delete.sbomGroup", "delete.vulnerability", "delete.weakness",
	}
)

// writeDocumentPermissions is every permission that modifies something, in
// the order the chart lists them in the Cognito `manager` group.
func writeDocumentPermissions() []string {
	write := make([]string, 0,
		len(createDocumentPermissions)+len(updateDocumentPermissions)+len(deleteDocumentPermissions))
	write = append(write, createDocumentPermissions...)
	write = append(write, updateDocumentPermissions...)
	write = append(write, deleteDocumentPermissions...)
	return write
}

// authClient is the part of a rendered auth.yaml client entry the mappings
// tests look at.
type authClient struct {
	ClientID              string              `yaml:"clientId"`
	IssuerURL             string              `yaml:"issuerUrl"`
	ScopeMappings         map[string][]string `yaml:"scopeMappings"`
	AdditionalPermissions []string            `yaml:"additionalPermissions"`
	GroupMappings         map[string][]string `yaml:"groupMappings"`
}

// renderAuthClients renders the chart and parses the server's auth
// configuration into its client entries, keyed by client id.
func renderAuthClients(t *testing.T, values map[string]interface{}) map[string]authClient {
	t.Helper()

	docs := splitYAMLDocs(renderHelmChart(t, getChartPath(t), values))
	configMap := findResourceByName(t, docs, "ConfigMap", authConfigMapName)
	require.NotNil(t, configMap, "the server auth ConfigMap should be rendered")

	data, _ := configMap["data"].(map[string]interface{})
	raw, ok := data[authConfigKey].(string)
	require.True(t, ok, "the auth ConfigMap should carry %s", authConfigKey)

	var parsed struct {
		Authentication struct {
			Clients []authClient `yaml:"clients"`
		} `yaml:"authentication"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(raw), &parsed),
		"the rendered auth configuration should be valid YAML")

	clients := map[string]authClient{}
	for _, client := range parsed.Authentication.Clients {
		clients[client.ClientID] = client
	}
	return clients
}

// TestHelmRenderKeycloakScopeMappings covers the default (Keycloak) client
// configuration: every document scope carries the full permission set, and
// the CLI client shares it through the YAML anchor rather than a list of its
// own that could drift.
func TestHelmRenderKeycloakScopeMappings(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	clients := renderAuthClients(t, minimalValues())

	frontend, ok := clients[clientFrontend]
	require.True(t, ok, "the frontend client should be rendered")
	cli, ok := clients[clientCli]
	require.True(t, ok, "the cli client should be rendered")

	for scope, want := range map[string][]string{
		"create:document": createDocumentPermissions,
		"read:document":   readDocumentPermissions,
		"update:document": updateDocumentPermissions,
		"delete:document": deleteDocumentPermissions,
	} {
		assert.Equal(t, want, frontend.ScopeMappings[scope],
			"frontend %q should map the complete permission set", scope)
	}

	// The CLI client aliases the frontend's anchor, so the two can never
	// disagree; asserting equality is what pins that.
	assert.Equal(t, frontend.ScopeMappings, cli.ScopeMappings,
		"the cli client should share the frontend scope mappings")
	assert.NotEmpty(t, cli.IssuerURL, "the cli client should carry an issuer URL")
}

// TestHelmRenderCognitoPermissionMappings covers the Cognito variant: browser
// users get reads directly, writes only through the `manager` group, and the
// CLI reaches each area through its own `trustify/*` scope.
func TestHelmRenderCognitoPermissionMappings(t *testing.T) {
	if testing.Short() {
		t.Skip(skipE2ETest)
	}

	values := minimalValues()
	values["authenticator"] = map[string]interface{}{"type": cognitoType}

	clients := renderAuthClients(t, values)

	frontend, ok := clients[clientFrontend]
	require.True(t, ok, "the frontend client should be rendered")
	cli, ok := clients[clientCli]
	require.True(t, ok, "the cli client should be rendered")

	assert.Equal(t, readDocumentPermissions, frontend.AdditionalPermissions,
		"browser users should receive the full read set")

	// Every write reaches the user through the manager group, and only
	// through it.
	manager := frontend.GroupMappings["manager"]
	require.NotEmpty(t, manager, "the manager group mapping should be rendered")
	assert.Equal(t, writeDocumentPermissions(), manager,
		"the manager group should grant exactly the write permissions")
	for _, permission := range writeDocumentPermissions() {
		assert.NotContains(t, frontend.AdditionalPermissions, permission,
			"%q belongs to the manager group, not to every browser user", permission)
	}

	// The CLI client carries the dedicated resource-server scopes; the
	// frontend does not.
	assert.Empty(t, frontend.ScopeMappings,
		"the Cognito frontend client is driven by groups, not scopes")

	for scope, want := range map[string][]string{
		"trustify/correlationOption": {
			"create.correlationOption", "read.correlationOption",
			"update.correlationOption", "delete.correlationOption",
		},
		"trustify/exploit": {
			"create.exploit", "create.exploitIntelligence", "read.exploit",
			"read.exploitIntelligence", "update.exploit", "delete.exploit",
		},
		"trustify/weakness": {
			"create.weakness", "read.weakness", "update.weakness",
			"delete.weakness",
		},
		"trustify/sbom": {
			"create.sbom", "create.sbomGroup", "generate.sbom", "read.sbom",
			"read.sbomGroup", "update.sbom", "update.sbomGroup", "delete.sbom",
			"delete.sbomGroup",
		},
	} {
		assert.Equal(t, want, cli.ScopeMappings[scope],
			"the cli client should map %q", scope)
	}
}
