// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
)

func TestAdminOrganizationWebhooksCreate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "create",
			"--event-type", "safety.warning_issued",
			"--name", "Safety warnings",
			"--url", "https://example.com/openai/webhooks",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"event_types:\n" +
			"  - safety.warning_issued\n" +
			"name: Safety warnings\n" +
			"url: https://example.com/openai/webhooks\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "create",
		)
	})
}

func TestAdminOrganizationWebhooksRetrieve(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "retrieve",
			"--webhook-endpoint-id", "whe_123",
		)
	})
}

func TestAdminOrganizationWebhooksUpdate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "update",
			"--webhook-endpoint-id", "whe_123",
			"--event-type", "safety.warning_issued",
			"--name", "Operations warnings",
			"--url", "https://example.com/openai/webhooks",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"event_types:\n" +
			"  - safety.warning_issued\n" +
			"name: Operations warnings\n" +
			"url: https://example.com/openai/webhooks\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "update",
			"--webhook-endpoint-id", "whe_123",
		)
	})
}

func TestAdminOrganizationWebhooksList(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "list",
			"--max-items", "10",
			"--after", "whe_123",
			"--limit", "1",
			"--order", "asc",
		)
	})
}

func TestAdminOrganizationWebhooksDelete(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "delete",
			"--webhook-endpoint-id", "whe_123",
		)
	})
}

func TestAdminOrganizationWebhooksRotateSecret(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "rotate-secret",
			"--webhook-endpoint-id", "whe_123",
			"--keep-old-secret-active-for-24-hours=true",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("keep_old_secret_active_for_24_hours: true")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "rotate-secret",
			"--webhook-endpoint-id", "whe_123",
		)
	})
}

func TestAdminOrganizationWebhooksTest(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "test",
			"--webhook-endpoint-id", "whe_123",
			"--event-type", "safety.warning_issued",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("event_type: safety.warning_issued")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"admin:organization:webhooks", "test",
			"--webhook-endpoint-id", "whe_123",
		)
	})
}
