package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

const answerOnlyResponse = `{"object":"response","id":"resp_fixture","model":"fake-model","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello!"},{"type":"output_text","text":"Next paragraph."}]}],"usage":{"total_tokens":13}}`

func TestMainResponsesSaveAnswer(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var body map[string]any
		if r.Method != http.MethodPost || r.URL.Path != "/responses" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 ||
			body["model"] != "fake-model" || body["input"] != "fixture" {
			t.Error("unexpected synthetic request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answerOnlyResponse)
	}))
	defer server.Close()

	args := []string{"responses", "create", "--model", "fake-model", "--input", "fixture"}
	saved := runReadableCommand(t, server, append(args, "--answer-only")...)
	require.Equal(t, 0, saved.code, saved.stderr)
	require.Equal(t, "Hello!\n\nNext paragraph.\n", saved.stdout)
	require.Empty(t, saved.stderr)

	ordinary := runReadableCommand(t, server, args...)
	require.Equal(t, 0, ordinary.code, ordinary.stderr)
	require.Contains(t, ordinary.stdout, "ID: resp_fixture")
	require.Contains(t, ordinary.stdout, "Total tokens: 13")
	disabled := runReadableCommand(t, server, append(args, "--answer-only=false")...)
	require.Equal(t, ordinary, disabled)

	machine := runReadableCommand(t, server, append([]string{"--format", "json"}, args...)...)
	require.Equal(t, 0, machine.code, machine.stderr)
	require.JSONEq(t, answerOnlyResponse, machine.stdout)

	for _, options := range [][]string{
		{"--format", "json"}, {"--transform", "output"}, {"--raw-output"}, {"--max-items", "1"},
	} {
		conflict := runReadableCommand(t, server, append(append(args, "--answer-only"), options...)...)
		require.NotZero(t, conflict.code)
		require.Empty(t, conflict.stdout)
		require.Contains(t, conflict.stderr, "--answer-only")
	}
	require.EqualValues(t, 4, requests.Load())
}

func TestMainResponsesStreamAnswer(t *testing.T) {
	checkStreamedAnswer(t, append(streamingTextArgs("responses"), "--answer-only")...)
}

func TestMainResponsesAskStream(t *testing.T) {
	checkStreamedAnswer(t, "responses", "ask", "--model", "fake-model", "--stream=true", "Say hello")
}

func checkStreamedAnswer(t *testing.T, args ...string) {
	t.Helper()
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["stream"] != true || body["answer_only"] != nil {
			t.Error("unexpected synthetic streaming request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeStreamingTextEvent(w, `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"Hello"}`)
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		writeStreamingTextEvent(w, `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"!"}`)
		writeStreamingTextEvent(w, `{"type":"response.completed","response":`+answerOnlyResponse+`}`)
	}))
	defer server.Close()

	child, output, stderr, ctx := startStreamingTextCommand(t, server, args...)
	readStreamingTextPrefix(t, ctx, output, "Hello")
	close(release)
	rest, err := io.ReadAll(output)
	require.NoError(t, err)
	require.NoError(t, child.Wait(), stderr.String())
	require.Equal(t, "!\n\nNext paragraph.\n", string(rest))
	require.Empty(t, stderr.String())
}

func TestMainResponsesSaveFinalAnswer(t *testing.T) {
	const commentary = `{"type":"message","id":"msg_commentary","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"Checking..."}]}`
	const final = `{"type":"message","id":"msg_final","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"Final answer."}]}`
	const response = `{"object":"response","status":"completed","output":[` + commentary + `,{"type":"reasoning"},` + final + `]}`

	for _, mode := range []string{"response", "stream", "stream snapshot"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if mode == "response" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, response)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if mode == "stream snapshot" {
					writeStreamingTextEvent(w, `{"type":"response.completed","response":`+response+`}`)
					return
				}
				for _, event := range []string{
					`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_commentary","role":"assistant","phase":"commentary","content":[]}}`,
					`{"type":"response.content_part.added","output_index":0,"content_index":0,"part":{"type":"output_text","text":""}}`,
					`{"type":"response.output_text.delta","item_id":"msg_commentary","output_index":0,"content_index":0,"delta":"Checking..."}`,
					`{"type":"response.output_text.done","item_id":"msg_commentary","output_index":0,"content_index":0,"text":"Checking..."}`,
					`{"type":"response.content_part.done","output_index":0,"content_index":0,"part":{"type":"output_text","text":"Checking..."}}`,
					`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_commentary","role":"assistant","content":[{"type":"output_text","text":"Checking..."}]}}`,
					`{"type":"response.output_item.added","output_index":2,"item":{"type":"message","id":"msg_final","role":"assistant","phase":"final_answer","content":[]}}`,
					`{"type":"response.output_text.delta","item_id":"msg_final","output_index":2,"content_index":0,"delta":"Final answer."}`,
					`{"type":"response.completed","response":` + response + `}`,
				} {
					writeStreamingTextEvent(w, event)
				}
			}))
			defer server.Close()

			args := []string{"responses", "create", "--model", "fake-model", "--input", "fixture"}
			if mode != "response" {
				args = append(args, "--stream=true")
			}
			saved := runReadableCommand(t, server, append(args, "--answer-only")...)
			require.Equal(t, 0, saved.code, saved.stderr)
			require.Equal(t, "Final answer.\n", saved.stdout)
			require.Empty(t, saved.stderr)

			ordinary := runReadableCommand(t, server, args...)
			require.Equal(t, 0, ordinary.code, ordinary.stderr)
			require.Contains(t, ordinary.stdout, "Checking...")
			require.Contains(t, ordinary.stdout, "Final answer.")
		})
	}
}

func TestMainResponsesSaveAnswerFailures(t *testing.T) {
	const delta = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Partial answer\"}\n\n"
	for _, test := range []struct {
		name, payload, stdout, stderr string
		stream                        bool
	}{
		{"failed response", `{"object":"response","status":"failed"}`, "", "The response failed.", false},
		{"incomplete response", `{"object":"response","status":"incomplete"}`, "", "The response is incomplete.", false},
		{"tool-only response", `{"object":"response","status":"completed","output":[{"type":"function_call","name":"fixture"}]}`, "", "did not contain answer text", false},
		{"refusal", `{"object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"Fixture refusal"}]}]}`, "", "contains a refusal", false},
		{"failed stream", delta + "data: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\"}}\n\n", "Partial answer\n", "the streamed response failed", true},
		{"early EOF", delta, "Partial answer\n", "ended before the response completed", true},
		{"revised stream", delta + "data: {\"type\":\"response.output_text.done\",\"text\":\"Different answer\"}\n\n", "Partial answer\n", "revised text already written", true},
		{"interleaved stream", delta + "data: {\"type\":\"response.output_text.delta\",\"output_index\":1,\"delta\":\"Second block\"}\n\n" + delta, "Partial answer\n\nSecond block\n", "interleaved answer text", true},
		{"stream refusal", "data: {\"type\":\"response.refusal.delta\",\"delta\":\"Fixture refusal\"}\n\n", "", "contains a refusal", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if test.stream {
					w.Header().Set("Content-Type", "text/event-stream")
				} else {
					w.Header().Set("Content-Type", "application/json")
				}
				_, _ = io.WriteString(w, test.payload)
			}))
			defer server.Close()
			args := []string{"responses", "create", "--model", "fake-model", "--input", "fixture", "--answer-only"}
			if test.stream {
				args = append(args, "--stream=true")
			}
			result := runReadableCommand(t, server, args...)
			require.Equal(t, 1, result.code, result.stderr)
			require.Equal(t, test.stdout, result.stdout)
			require.Contains(t, result.stderr, test.stderr)
		})
	}
}
