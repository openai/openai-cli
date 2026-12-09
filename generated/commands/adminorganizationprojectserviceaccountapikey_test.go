// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
	"github.com/openai/openai-cli/internal/requestflag"
)

func TestAdminOrganizationProjectsServiceAccountsAPIKeysCreate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts:api-keys", "create",
			"--project-id", "project_id",
			"--service-account-id", "service_account_id",
			"--expires-in-seconds", "1",
			"--name", "name",
			"--scope", "string",
			"--spend-limit", "{currency: USD, interval: month, threshold_amount: 1}",
		)
	})

	t.Run("inner flags", func(t *testing.T) {
		// Check that inner flags have been set up correctly
		requestflag.CheckInnerFlags(adminOrganizationProjectsServiceAccountsAPIKeysCreate)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts:api-keys", "create",
			"--project-id", "project_id",
			"--service-account-id", "service_account_id",
			"--expires-in-seconds", "1",
			"--name", "name",
			"--scope", "string",
			"--spend-limit.currency", "USD",
			"--spend-limit.interval", "month",
			"--spend-limit.threshold-amount", "1",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"expires_in_seconds: 1\n" +
			"name: name\n" +
			"scopes:\n" +
			"  - string\n" +
			"spend_limit:\n" +
			"  currency: USD\n" +
			"  interval: month\n" +
			"  threshold_amount: 1\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts:api-keys", "create",
			"--project-id", "project_id",
			"--service-account-id", "service_account_id",
		)
	})
}
