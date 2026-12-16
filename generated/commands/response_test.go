// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
	"github.com/openai/openai-cli/internal/requestflag"
)

func TestResponsesCreate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "create",
			"--max-items", "10",
			"--access-programs", "{cyber: standard}",
			"--background=true",
			"--background-options", "{completion_window: soonest, continuation_id: continuation_id}",
			"--context-management", "[{type: type, compact_threshold: 1000}]",
			"--conversation", "string",
			"--image", "{context_compression: auto}",
			"--include", "[file_search_call.results]",
			"--input", "Write a one-sentence bedtime story about a unicorn.",
			"--instructions", "instructions",
			"--max-output-tokens", "16",
			"--max-tool-calls", "0",
			"--metadata", "{foo: string}",
			"--model", "gpt-6.2-sol",
			"--moderation", "{model: model, policy: {input: {mode: score}, output: {mode: score}}}",
			"--parallel-tool-calls=true",
			"--previous-response-id", "previous_response_id",
			"--prompt-cache-key", "prompt-cache-key-1234",
			"--prompt-cache-options", "{comparison_response_id: resp_123, mode: implicit, prewarm: true, ttl: 30m}",
			"--prompt-cache-retention", "in_memory",
			"--reasoning", "{context: auto, effort: none, experimental: {persistent: {deadline: 24h}}, generate_summary: auto, mode: standard, summary: auto}",
			"--safety-identifier", "safety-identifier-1234",
			"--service-tier", "auto",
			"--store=true",
			"--stream=false",
			"--stream-options", "{include_obfuscation: true}",
			"--temperature", "1",
			"--text", "{format: {type: text}, verbosity: low}",
			"--tool-choice", "none",
			"--tool", "{name: name, parameters: {foo: bar}, strict: true, type: function, allowed_callers: [direct], async: true, defer_loading: true, description: description, output_schema: {foo: bar}}",
			"--top-logprobs", "0",
			"--top-p", "1",
			"--truncation", "auto",
			"--user", "user-1234",
		)
	})

	t.Run("inner flags", func(t *testing.T) {
		// Check that inner flags have been set up correctly
		requestflag.CheckInnerFlags(responsesCreate)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "create",
			"--max-items", "10",
			"--access-programs.cyber", "standard",
			"--background=true",
			"--background-options.completion-window", "soonest",
			"--background-options.continuation-id", "continuation_id",
			"--context-management.type", "type",
			"--context-management.compact-threshold", "1000",
			"--conversation", "string",
			"--image.context-compression", "auto",
			"--include", "[file_search_call.results]",
			"--input", "Write a one-sentence bedtime story about a unicorn.",
			"--instructions", "instructions",
			"--max-output-tokens", "16",
			"--max-tool-calls", "0",
			"--metadata", "{foo: string}",
			"--model", "gpt-6.2-sol",
			"--moderation.model", "model",
			"--moderation.policy", "{input: {mode: score}, output: {mode: score}}",
			"--parallel-tool-calls=true",
			"--previous-response-id", "previous_response_id",
			"--prompt-cache-key", "prompt-cache-key-1234",
			"--prompt-cache-options.comparison-response-id", "resp_123",
			"--prompt-cache-options.mode", "implicit",
			"--prompt-cache-options.prewarm=true",
			"--prompt-cache-options.ttl", "30m",
			"--prompt-cache-retention", "in_memory",
			"--reasoning.context", "auto",
			"--reasoning.effort", "none",
			"--reasoning.experimental", "{persistent: {deadline: 24h}}",
			"--reasoning.generate-summary", "auto",
			"--reasoning.mode", "standard",
			"--reasoning.summary", "auto",
			"--safety-identifier", "safety-identifier-1234",
			"--service-tier", "auto",
			"--store=true",
			"--stream=false",
			"--stream-options.include-obfuscation=true",
			"--temperature", "1",
			"--text.format", "{type: text}",
			"--text.verbosity", "low",
			"--tool-choice", "none",
			"--tool", "{name: name, parameters: {foo: bar}, strict: true, type: function, allowed_callers: [direct], async: true, defer_loading: true, description: description, output_schema: {foo: bar}}",
			"--top-logprobs", "0",
			"--top-p", "1",
			"--truncation", "auto",
			"--user", "user-1234",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"access_programs:\n" +
			"  cyber: standard\n" +
			"background: true\n" +
			"background_options:\n" +
			"  completion_window: soonest\n" +
			"  continuation_id: continuation_id\n" +
			"context_management:\n" +
			"  - type: type\n" +
			"    compact_threshold: 1000\n" +
			"conversation: string\n" +
			"image:\n" +
			"  context_compression: auto\n" +
			"include:\n" +
			"  - file_search_call.results\n" +
			"input: Write a one-sentence bedtime story about a unicorn.\n" +
			"instructions: instructions\n" +
			"max_output_tokens: 16\n" +
			"max_tool_calls: 0\n" +
			"metadata:\n" +
			"  foo: string\n" +
			"model: gpt-6.2-sol\n" +
			"moderation:\n" +
			"  model: model\n" +
			"  policy:\n" +
			"    input:\n" +
			"      mode: score\n" +
			"    output:\n" +
			"      mode: score\n" +
			"parallel_tool_calls: true\n" +
			"previous_response_id: previous_response_id\n" +
			"prompt_cache_key: prompt-cache-key-1234\n" +
			"prompt_cache_options:\n" +
			"  comparison_response_id: resp_123\n" +
			"  mode: implicit\n" +
			"  prewarm: true\n" +
			"  ttl: 30m\n" +
			"prompt_cache_retention: in_memory\n" +
			"reasoning:\n" +
			"  context: auto\n" +
			"  effort: none\n" +
			"  experimental:\n" +
			"    persistent:\n" +
			"      deadline: 24h\n" +
			"  generate_summary: auto\n" +
			"  mode: standard\n" +
			"  summary: auto\n" +
			"safety_identifier: safety-identifier-1234\n" +
			"service_tier: auto\n" +
			"store: true\n" +
			"stream: false\n" +
			"stream_options:\n" +
			"  include_obfuscation: true\n" +
			"temperature: 1\n" +
			"text:\n" +
			"  format:\n" +
			"    type: text\n" +
			"  verbosity: low\n" +
			"tool_choice: none\n" +
			"tools:\n" +
			"  - name: name\n" +
			"    parameters:\n" +
			"      foo: bar\n" +
			"    strict: true\n" +
			"    type: function\n" +
			"    allowed_callers:\n" +
			"      - direct\n" +
			"    async: true\n" +
			"    defer_loading: true\n" +
			"    description: description\n" +
			"    output_schema:\n" +
			"      foo: bar\n" +
			"top_logprobs: 0\n" +
			"top_p: 1\n" +
			"truncation: auto\n" +
			"user: user-1234\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "create",
			"--max-items", "10",
		)
	})
}

func TestResponsesRetrieve(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "retrieve",
			"--max-items", "10",
			"--response-id", "resp_677efb5139a88190b512bc3fef8e535d",
			"--include", "file_search_call.results",
			"--include-obfuscation=true",
			"--starting-after", "0",
			"--stream=false",
		)
	})
}

func TestResponsesDelete(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "delete",
			"--response-id", "resp_677efb5139a88190b512bc3fef8e535d",
		)
	})
}

func TestResponsesCancel(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "cancel",
			"--response-id", "resp_677efb5139a88190b512bc3fef8e535d",
		)
	})
}

func TestResponsesCompact(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "compact",
			"--model", "gpt-6.3-astra",
			"--image", "{context_compression: auto}",
			"--input", "string",
			"--instructions", "instructions",
			"--previous-response-id", "resp_123",
			"--prompt-cache-key", "prompt_cache_key",
			"--prompt-cache-options", "{mode: implicit, ttl: 30m}",
			"--prompt-cache-retention", "in_memory",
			"--reasoning", "{context: auto, effort: none, experimental: {persistent: {deadline: 24h}}, generate_summary: auto, mode: standard, summary: auto}",
			"--service-tier", "auto",
			"--tool", "{name: name, parameters: {foo: bar}, strict: true, type: function, allowed_callers: [direct], async: true, defer_loading: true, description: description, output_schema: {foo: bar}}",
		)
	})

	t.Run("inner flags", func(t *testing.T) {
		// Check that inner flags have been set up correctly
		requestflag.CheckInnerFlags(responsesCompact)

		// Alternative argument passing style using inner flags
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "compact",
			"--model", "gpt-6.3-astra",
			"--image.context-compression", "auto",
			"--input", "string",
			"--instructions", "instructions",
			"--previous-response-id", "resp_123",
			"--prompt-cache-key", "prompt_cache_key",
			"--prompt-cache-options.mode", "implicit",
			"--prompt-cache-options.ttl", "30m",
			"--prompt-cache-retention", "in_memory",
			"--reasoning.context", "auto",
			"--reasoning.effort", "none",
			"--reasoning.experimental", "{persistent: {deadline: 24h}}",
			"--reasoning.generate-summary", "auto",
			"--reasoning.mode", "standard",
			"--reasoning.summary", "auto",
			"--service-tier", "auto",
			"--tool", "{name: name, parameters: {foo: bar}, strict: true, type: function, allowed_callers: [direct], async: true, defer_loading: true, description: description, output_schema: {foo: bar}}",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"model: gpt-6.3-astra\n" +
			"image:\n" +
			"  context_compression: auto\n" +
			"input: string\n" +
			"instructions: instructions\n" +
			"previous_response_id: resp_123\n" +
			"prompt_cache_key: prompt_cache_key\n" +
			"prompt_cache_options:\n" +
			"  mode: implicit\n" +
			"  ttl: 30m\n" +
			"prompt_cache_retention: in_memory\n" +
			"reasoning:\n" +
			"  context: auto\n" +
			"  effort: none\n" +
			"  experimental:\n" +
			"    persistent:\n" +
			"      deadline: 24h\n" +
			"  generate_summary: auto\n" +
			"  mode: standard\n" +
			"  summary: auto\n" +
			"service_tier: auto\n" +
			"tools:\n" +
			"  - name: name\n" +
			"    parameters:\n" +
			"      foo: bar\n" +
			"    strict: true\n" +
			"    type: function\n" +
			"    allowed_callers:\n" +
			"      - direct\n" +
			"    async: true\n" +
			"    defer_loading: true\n" +
			"    description: description\n" +
			"    output_schema:\n" +
			"      foo: bar\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"responses", "compact",
		)
	})
}
