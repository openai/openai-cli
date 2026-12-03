// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
	"github.com/openai/openai-cli/internal/requestflag"
)

func TestAdminOrganizationProjectsAPIKeysRetrieve(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:api-keys", "retrieve",
			"--project-id", "project_id",
			"--api-key-id", "api_key_id",
		)
	})
}

func TestAdminOrganizationProjectsAPIKeysUpdate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:api-keys", "update",
			"--project-id", "project_id",
			"--api-key-id", "api_key_id",
			"--expires-in-seconds", "1",
			"--scope", "api.all.read",
			"--spend-limit", "{currency: USD, interval: month, threshold_amount: 1}",
		)
	})

	t.Run("inner flags", func(t *testing.T) {
		// Check that inner flags have been set up correctly
		requestflag.CheckInnerFlags(adminOrganizationProjectsAPIKeysUpdate)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:api-keys", "update",
			"--project-id", "project_id",
			"--api-key-id", "api_key_id",
			"--expires-in-seconds", "1",
			"--scope", "api.all.read",
			"--spend-limit.currency", "USD",
			"--spend-limit.interval", "month",
			"--spend-limit.threshold-amount", "1",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"expires_in_seconds: 1\n" +
			"scopes:\n" +
			"  - api.all.read\n" +
			"spend_limit:\n" +
			"  currency: USD\n" +
			"  interval: month\n" +
			"  threshold_amount: 1\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:api-keys", "update",
			"--project-id", "project_id",
			"--api-key-id", "api_key_id",
		)
	})
}

func TestAdminOrganizationProjectsAPIKeysList(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:api-keys", "list",
			"--max-items", "10",
			"--project-id", "project_id",
			"--after", "after",
			"--limit", "0",
			"--owner-project-access", "active",
		)
	})
}

func TestAdminOrganizationProjectsAPIKeysDelete(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:api-keys", "delete",
			"--project-id", "project_id",
			"--api-key-id", "api_key_id",
		)
	})
}
