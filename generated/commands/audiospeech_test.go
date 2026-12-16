// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
)

func TestAudioSpeechCreate(t *testing.T) {
	t.Run("regular flags", func(t *testing.T) {
		mocktest.TestRunMockTestWithFlags(
			t,
			"--api-key", "string",
			"--admin-api-key", "string",
			"audio:speech", "create",
			"--input", "input",
			"--model", "gpt-4o-mini-tts",
			"--voice", "ash",
			"--instructions", "instructions",
			"--response-format", "mp3",
			"--speed", "0.25",
			"--stream-format", "sse",
			"--output", "/dev/null",
		)
	})

	t.Run("piping data", func(t *testing.T) {
		// Test piping YAML data over stdin
		pipeData := []byte("" +
			"input: input\n" +
			"model: gpt-4o-mini-tts\n" +
			"voice: ash\n" +
			"instructions: instructions\n" +
			"response_format: mp3\n" +
			"speed: 0.25\n" +
			"stream_format: sse\n")
		mocktest.TestRunMockTestWithPipeAndFlags(
			t, pipeData,
			"--api-key", "string",
			"--admin-api-key", "string",
			"audio:speech", "create",
			"--output", "/dev/null",
		)
	})
}
