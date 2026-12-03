// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
	"github.com/openai/openai-cli/internal/requestflag"
)

func TestAdminOrganizationProjectsServiceAccountsCreate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts", "create",
			"--project-id", "project_id",
			"--name", "name",
			"--create-service-account-only=true",
			"--expires-in-seconds", "1",
			"--spend-limit", "{currency: USD, interval: month, threshold_amount: 1}",
		)
	})

	t.Run("inner flags", func(t *testing.T) {
		// Check that inner flags have been set up correctly
		requestflag.CheckInnerFlags(adminOrganizationProjectsServiceAccountsCreate)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts", "create",
			"--project-id", "project_id",
			"--name", "name",
			"--create-service-account-only=true",
			"--expires-in-seconds", "1",
			"--spend-limit.currency", "USD",
			"--spend-limit.interval", "month",
			"--spend-limit.threshold-amount", "1",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"name: name\n" +
			"create_service_account_only: true\n" +
			"expires_in_seconds: 1\n" +
			"spend_limit:\n" +
			"  currency: USD\n" +
			"  interval: month\n" +
			"  threshold_amount: 1\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts", "create",
			"--project-id", "project_id",
		)
	})
}

func TestAdminOrganizationProjectsServiceAccountsRetrieve(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts", "retrieve",
			"--project-id", "project_id",
			"--service-account-id", "service_account_id",
		)
	})
}

func TestAdminOrganizationProjectsServiceAccountsUpdate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts", "update",
			"--project-id", "project_id",
			"--service-account-id", "service_account_id",
			"--name", "name",
			"--role", "member",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"name: name\n" +
			"role: member\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts", "update",
			"--project-id", "project_id",
			"--service-account-id", "service_account_id",
		)
	})
}

func TestAdminOrganizationProjectsServiceAccountsList(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts", "list",
			"--max-items", "10",
			"--project-id", "project_id",
			"--after", "after",
			"--limit", "0",
		)
	})
}

func TestAdminOrganizationProjectsServiceAccountsDelete(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:projects:service-accounts", "delete",
			"--project-id", "project_id",
			"--service-account-id", "service_account_id",
		)
	})
}
