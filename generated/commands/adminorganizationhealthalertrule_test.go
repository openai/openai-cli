// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
	"github.com/openai/openai-cli/internal/requestflag"
)

func TestAdminOrganizationHealthAlertRulesCreate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "create",
			"--condition", "{threshold: 0, type: error_rate, window_seconds: 300, status_class: all, status_codes: [400]}",
			"--name", "x",
			"--enabled=true",
			"--filters", "{models: [string], observability_tags: ['360'], project_ids: [string], service_tiers: [default]}",
			"--notifications", "{email: {addresses: [xxx], enabled: true, org_owners: true, project_owners: true}, webhook: {enabled: true}}",
		)
	})

	t.Run("inner flags", func(t *testing.T) {
		// Check that inner flags have been set up correctly
		requestflag.CheckInnerFlags(adminOrganizationHealthAlertRulesCreate)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "create",
			"--condition", "{threshold: 0, type: error_rate, window_seconds: 300, status_class: all, status_codes: [400]}",
			"--name", "x",
			"--enabled=true",
			"--filters.models", "[string]",
			"--filters.observability-tags", "['360']",
			"--filters.project-ids", "[string]",
			"--filters.service-tiers", "[default]",
			"--notifications.email", "{addresses: [xxx], enabled: true, org_owners: true, project_owners: true}",
			"--notifications.webhook", "{enabled: true}",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"condition:\n" +
			"  threshold: 0\n" +
			"  type: error_rate\n" +
			"  window_seconds: 300\n" +
			"  status_class: all\n" +
			"  status_codes:\n" +
			"    - 400\n" +
			"name: x\n" +
			"enabled: true\n" +
			"filters:\n" +
			"  models:\n" +
			"    - string\n" +
			"  observability_tags:\n" +
			"    - '360'\n" +
			"  project_ids:\n" +
			"    - string\n" +
			"  service_tiers:\n" +
			"    - default\n" +
			"notifications:\n" +
			"  email:\n" +
			"    addresses:\n" +
			"      - xxx\n" +
			"    enabled: true\n" +
			"    org_owners: true\n" +
			"    project_owners: true\n" +
			"  webhook:\n" +
			"    enabled: true\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "create",
		)
	})
}

func TestAdminOrganizationHealthAlertRulesRetrieve(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "retrieve",
			"--alert-rule-id", "alertrule_ecc2efdd09bd231a9ad9bd2aada37aa7",
		)
	})
}

func TestAdminOrganizationHealthAlertRulesUpdate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "update",
			"--alert-rule-id", "alertrule_ecc2efdd09bd231a9ad9bd2aada37aa7",
			"--expected-version", "1",
			"--condition", "{threshold: 0, type: error_rate, window_seconds: 300, status_class: all, status_codes: [400]}",
			"--enabled=true",
			"--filters", "{models: [string], observability_tags: ['360'], project_ids: [string], service_tiers: [default]}",
			"--name", "x",
			"--notifications", "{email: {addresses: [xxx], enabled: true, org_owners: true, project_owners: true}, webhook: {enabled: true}}",
		)
	})

	t.Run("inner flags", func(t *testing.T) {
		// Check that inner flags have been set up correctly
		requestflag.CheckInnerFlags(adminOrganizationHealthAlertRulesUpdate)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "update",
			"--alert-rule-id", "alertrule_ecc2efdd09bd231a9ad9bd2aada37aa7",
			"--expected-version", "1",
			"--condition", "{threshold: 0, type: error_rate, window_seconds: 300, status_class: all, status_codes: [400]}",
			"--enabled=true",
			"--filters.models", "[string]",
			"--filters.observability-tags", "['360']",
			"--filters.project-ids", "[string]",
			"--filters.service-tiers", "[default]",
			"--name", "x",
			"--notifications.email", "{addresses: [xxx], enabled: true, org_owners: true, project_owners: true}",
			"--notifications.webhook", "{enabled: true}",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"expected_version: 1\n" +
			"condition:\n" +
			"  threshold: 0\n" +
			"  type: error_rate\n" +
			"  window_seconds: 300\n" +
			"  status_class: all\n" +
			"  status_codes:\n" +
			"    - 400\n" +
			"enabled: true\n" +
			"filters:\n" +
			"  models:\n" +
			"    - string\n" +
			"  observability_tags:\n" +
			"    - '360'\n" +
			"  project_ids:\n" +
			"    - string\n" +
			"  service_tiers:\n" +
			"    - default\n" +
			"name: x\n" +
			"notifications:\n" +
			"  email:\n" +
			"    addresses:\n" +
			"      - xxx\n" +
			"    enabled: true\n" +
			"    org_owners: true\n" +
			"    project_owners: true\n" +
			"  webhook:\n" +
			"    enabled: true\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "update",
			"--alert-rule-id", "alertrule_ecc2efdd09bd231a9ad9bd2aada37aa7",
		)
	})
}

func TestAdminOrganizationHealthAlertRulesList(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "list",
			"--max-items", "10",
			"--enabled=true",
			"--limit", "1",
			"--page", "page",
			"--type", "error_rate",
		)
	})
}

func TestAdminOrganizationHealthAlertRulesDelete(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:health:alert-rules", "delete",
			"--alert-rule-id", "alertrule_ecc2efdd09bd231a9ad9bd2aada37aa7",
			"--expected-version", "1",
		)
	})
}
