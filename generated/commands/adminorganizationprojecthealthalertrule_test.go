// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
	"github.com/openai/openai-cli/internal/requestflag"
)

func TestAdminOrganizationProjectsHealthAlertRulesCreate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:health:alert-rules", "create",
			"--project-id", "x",
			"--condition", "{threshold: 0, type: error_rate, window_seconds: 300, status_class: all, status_codes: [400]}",
			"--name", "x",
			"--enabled=true",
			"--filters", "{models: [string], observability_tags: ['360'], project_ids: [string], service_tiers: [default]}",
			"--notifications", "{email: {addresses: [xxx], enabled: true, org_owners: true, project_owners: true}, webhook: {enabled: true}}",
		)
	})

	t.Run("inner flags", func(t *testing.T) {
		// Check that inner flags have been set up correctly
		requestflag.CheckInnerFlags(adminOrganizationProjectsHealthAlertRulesCreate)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:health:alert-rules", "create",
			"--project-id", "x",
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
			"admin:organization:projects:health:alert-rules", "create",
			"--project-id", "x",
		)
	})
}

func TestAdminOrganizationProjectsHealthAlertRulesRetrieve(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:health:alert-rules", "retrieve",
			"--project-id", "x",
			"--alert-rule-id", "alertrule_ecc2efdd09bd231a9ad9bd2aada37aa7",
		)
	})
}

func TestAdminOrganizationProjectsHealthAlertRulesUpdate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:health:alert-rules", "update",
			"--project-id", "x",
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
		requestflag.CheckInnerFlags(adminOrganizationProjectsHealthAlertRulesUpdate)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:health:alert-rules", "update",
			"--project-id", "x",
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
			"admin:organization:projects:health:alert-rules", "update",
			"--project-id", "x",
			"--alert-rule-id", "alertrule_ecc2efdd09bd231a9ad9bd2aada37aa7",
		)
	})
}

func TestAdminOrganizationProjectsHealthAlertRulesList(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:health:alert-rules", "list",
			"--max-items", "10",
			"--project-id", "x",
			"--enabled=true",
			"--limit", "1",
			"--page", "page",
			"--type", "error_rate",
		)
	})
}

func TestAdminOrganizationProjectsHealthAlertRulesDelete(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:health:alert-rules", "delete",
			"--project-id", "x",
			"--alert-rule-id", "alertrule_ecc2efdd09bd231a9ad9bd2aada37aa7",
			"--expected-version", "1",
		)
	})
}
