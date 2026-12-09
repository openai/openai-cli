//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"
	"unsafe"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/windows"
)

const adminConsoleSyntheticKey = "sk-admin-SYNTHETIC-console-only"

type adminConsoleTestModes struct {
	Stdin  uint32 `json:"stdin"`
	Stdout uint32 `json:"stdout"`
	Stderr uint32 `json:"stderr"`
}

type adminConsoleTestQueueEvidence struct {
	RecordsRequested     uint32 `json:"records_requested"`
	RecordsWritten       uint32 `json:"records_written"`
	PendingBefore        uint32 `json:"pending_before"`
	PendingAfter         uint32 `json:"pending_after"`
	WriteSucceeded       bool   `json:"write_succeeded"`
	CountBeforeSucceeded bool   `json:"count_before_succeeded"`
	CountAfterSucceeded  bool   `json:"count_after_succeeded"`
	EchoOffBefore        bool   `json:"echo_off_before"`
	EchoOffAfter         bool   `json:"echo_off_after"`
	Passed               bool   `json:"passed"`
}

type adminConsoleTestInjection struct {
	RawStorage         bool   `json:"raw_storage"`
	InjectionMode      uint32 `json:"injection_mode"`
	EchoOff            bool   `json:"echo_off"`
	ActiveModeRestored bool   `json:"active_mode_restored"`
}

type adminConsoleTestPeek struct {
	PendingBefore          uint32            `json:"pending_before"`
	Peeked                 uint32            `json:"peeked"`
	PendingAfter           uint32            `json:"pending_after"`
	CountBeforeSucceeded   bool              `json:"count_before_succeeded"`
	CountAfterSucceeded    bool              `json:"count_after_succeeded"`
	PeekSucceeded          bool              `json:"peek_succeeded"`
	Complete               bool              `json:"complete"`
	RecordsMatchFixture    bool              `json:"records_match_fixture"`
	KeyDownRecords         uint32            `json:"key_down_records"`
	CharacterKeyUpRecords  uint32            `json:"character_key_up_records"`
	RepeatTotal            uint64            `json:"repeat_total"`
	MaxRepeat              uint16            `json:"max_repeat"`
	Repeat37Records        uint32            `json:"repeat_37_records"`
	AltReleaseARecords     uint32            `json:"alt_release_a_records"`
	ZeroCharacterAltDigits uint32            `json:"zero_character_alt_digits"`
	Categories             map[string]uint32 `json:"categories"`
}

type adminConsoleTestFrame struct {
	Event, Phase, Nonce              string
	Scenario                         string
	ReaderMode                       string                         `json:"reader_mode"`
	Checks                           map[string]bool                `json:"checks"`
	Queue                            *adminConsoleTestQueueEvidence `json:"queue"`
	Original, Active, Restored       adminConsoleTestModes
	ExpectedActive                   adminConsoleTestModes `json:"expected_active"`
	PromptVisible                    bool                  `json:"prompt_visible"`
	PasteControlsLiteral             bool                  `json:"paste_controls_literal"`
	Exit, Started, Completed, Phases int
	Passed                           bool
	ReaderType                       string                     `json:"reader_type"`
	ActiveReads                      int                        `json:"active_reads"`
	ReadBytes                        int                        `json:"read_bytes"`
	LastReadBytes                    int                        `json:"last_read_bytes"`
	LastReadError                    string                     `json:"last_read_error"`
	FirstByteCategory                string                     `json:"first_byte_category"`
	LastByteCategory                 string                     `json:"last_byte_category"`
	ByteCategories                   map[string]int             `json:"byte_categories"`
	ReadErrorCategory                string                     `json:"read_error_category"`
	KeyEmpty                         bool                       `json:"key_empty"`
	RestoredModesMatch               bool                       `json:"restored_modes_match"`
	ObserverHealthy                  bool                       `json:"observer_healthy"`
	ControlValid                     bool                       `json:"control_valid"`
	Predicates                       map[string]bool            `json:"predicates"`
	CancelCalls                      int                        `json:"cancel_calls"`
	CancelReturned                   *bool                      `json:"cancel_returned"`
	CloseCalls                       int                        `json:"close_calls"`
	CloseStartedReads                int                        `json:"close_started_reads"`
	CloseCompletedReads              int                        `json:"close_completed_reads"`
	CloseActiveReads                 int                        `json:"close_active_reads"`
	ReadsCompleteAtClose             bool                       `json:"reads_complete_at_close"`
	CloseSucceeded                   *bool                      `json:"close_succeeded"`
	KeyMatches                       bool                       `json:"key_matches"`
	ContextCanceled                  bool                       `json:"context_canceled"`
	ReadsComplete                    bool                       `json:"reads_complete"`
	FixtureClass                     string                     `json:"fixture_class"`
	ParserOutcome                    string                     `json:"parser_outcome"`
	AcceptedKeySHA256                string                     `json:"accepted_key_sha256"`
	AcceptedKeyLength                int                        `json:"accepted_key_length"`
	TimedOut                         bool                       `json:"timed_out"`
	ContextCanceledBeforeCleanup     bool                       `json:"context_canceled_before_cleanup"`
	RecordsRequested                 int                        `json:"records_requested"`
	RecordsWritten                   int                        `json:"records_written"`
	WriteSucceeded                   bool                       `json:"write_succeeded"`
	Injection                        *adminConsoleTestInjection `json:"injection"`
	Peek                             *adminConsoleTestPeek      `json:"peek"`
	RawStorageProved                 bool                       `json:"raw_storage_proved"`
}

// Existing Windows CI selects TestMainDispatch. The outer job owns the worker,
// ConPTY hosts, and CLI children, including any blocked console teardown.
func TestMainDispatchAdminSetupConsole(t *testing.T) {
	adminConsoleTestWorker(t, "TestMainDispatchAdminSetupConsole", "./internal/commands/admin", adminConsoleRunCases)
}

// Share the owned worker and build lifecycle with other native console suites.
func adminConsoleTestWorker(t *testing.T, testName, observerPackage string, runCases func(*testing.T), extraEnv ...string) {
	t.Helper()
	if os.Getenv("OPENAI_ADMIN_CONSOLE_WORKER") == "1" {
		adminConsoleWorkerGate(t)
		if observerPackage == "" {
			// Public dispatch probes use the current test executable directly.
			runCases(t)
			return
		}
		// Compile inside the owned job so watchdog cleanup also owns Go children.
		buildContext, cancelBuild := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancelBuild()
		build := exec.CommandContext(buildContext, "go", "test", "-c", "-p", "2", "-o", os.Getenv("OPENAI_ADMIN_CONSOLE_OBSERVER"), observerPackage)
		build.Dir = filepath.Clean(filepath.Join("..", ".."))
		build.Env = append(os.Environ(), "GOFLAGS=-p=2 -mod=readonly")
		build.WaitDelay = 5 * time.Second
		var output adminConsoleCapture
		build.Stdout, build.Stderr = &output, &output
		if err := build.Run(); err != nil {
			t.Fatalf("compile native observer: %v\n%s", err, output.checkedText(t))
		}
		output.checkedText(t)
		adminConsoleLogExecutable(t, "private reader observer test executable", os.Getenv("OPENAI_ADMIN_CONSOLE_OBSERVER"))
		runCases(t)
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	adminConsoleLogExecutable(t, "controller test executable", executable)
	directory := t.TempDir()
	observer := filepath.Join(directory, "custom-console.test.exe")
	listener, nonce := adminConsoleListen(t)
	defer listener.Close()
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	worker := exec.CommandContext(ctx, executable, "-test.run=^"+testName+"$", "-test.v")
	worker.Env = append(adminConsoleEnvironment(directory),
		"OPENAI_ADMIN_CONSOLE_WORKER=1", "OPENAI_ADMIN_CONSOLE_OBSERVER="+observer,
		"OPENAI_ADMIN_CONSOLE_GATE="+listener.Addr().String(), "OPENAI_ADMIN_CONSOLE_NONCE="+nonce)
	worker.Env = append(worker.Env, extraEnv...)
	worker.Cancel = func() error { return windows.TerminateJobObject(job, 1) }
	worker.WaitDelay = 5 * time.Second
	var output adminConsoleCapture
	worker.Stdout, worker.Stderr = &output, &output
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(worker.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		windows.CloseHandle(process)
	}
	if err != nil {
		_ = worker.Process.Kill()
		_ = worker.Wait()
		t.Fatalf("own console worker job: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- worker.Wait() }()
	reaped := false
	defer func() {
		if !reaped {
			_ = windows.TerminateJobObject(job, 1)
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("owned console worker could not be reaped")
			}
		}
	}()
	connection := adminConsoleAccept(t, listener, nonce)
	adminConsoleSend(t, connection, map[string]any{"action": "start", "nonce": nonce})
	connection.Close()
	err = <-done
	reaped = true
	workerOutput := output.checkedText(t)
	// Preserve sanitized partial evidence even when a watchdog makes the test fail.
	t.Log(workerOutput)
	if ctx.Err() != nil {
		t.Fatal("console worker watchdog terminated the owned job")
	}
	if err != nil {
		t.Fatalf("native console worker failed: %v", err)
	}
}

func adminConsoleWorkerGate(t *testing.T) {
	t.Helper()
	connection := adminConsoleDial(t, os.Getenv("OPENAI_ADMIN_CONSOLE_GATE"))
	defer connection.Close()
	nonce := os.Getenv("OPENAI_ADMIN_CONSOLE_NONCE")
	adminConsoleSend(t, connection, map[string]any{"event": "hello", "nonce": nonce})
	var start struct{ Action, Nonce string }
	if connection.decoder.Decode(&start) != nil || start.Action != "start" || start.Nonce != nonce {
		t.Fatal("console worker did not receive its job-ownership acknowledgement")
	}
}

func adminConsoleRunCases(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	adminConsoleLogExecutable(t, "actual main via TestMainDispatchProcess", executable)
	for _, test := range []struct {
		name, input     string
		exit, requests  int
		disableOutputVT bool
	}{
		{"success", adminConsoleSyntheticKey + "\r", 0, 1, false},
		{"ctrl_c", "\x03", 130, 0, false},
		{"incomplete_paste_ctrl_c", "\x1b[200~sk-admin-SYNTHETIC\x03", 130, 0, false},
		{"output_vt_disabled_success", adminConsoleSyntheticKey + "\r", 0, 1, true},
		{"output_vt_disabled_ctrl_c", "\x03", 130, 0, true},
		{"output_vt_disabled_multiline_paste", "\x1b[200~" + adminConsoleSyntheticKey + "\n" + adminConsoleSyntheticKey + "\x1b[201~\r", 1, 0, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/v1/organization/projects" || r.URL.RawQuery != "limit=1" || r.Header.Get("Authorization") != "Bearer "+adminConsoleSyntheticKey {
					t.Error("verification request changed its method, path, limit, or synthetic authorization")
				}
				w.Header().Set("Content-Type", "application/json")
				if _, err := io.WriteString(w, `{"object":"list","data":[],"has_more":false}`); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			extra := []string{"OPENAI_BASE_URL=" + server.URL + "/v1"}
			if test.disableOutputVT {
				extra = append(extra, "OPENAI_ADMIN_CONSOLE_OUTPUT_VT=disabled")
			}
			session := adminConsoleStart(t, executable, "TestMainDispatchAdminSetupConsoleHost", extra)
			hello := session.hello
			if hello.Original.Stdin&windows.ENABLE_ECHO_INPUT == 0 {
				t.Fatal("fresh console did not start with echo enabled")
			}
			if test.disableOutputVT && hello.Original.Stderr&(windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.ENABLE_PROCESSED_OUTPUT) != 0 {
				t.Fatal("fixture did not disable output VT and processed output before CLI startup")
			}
			session.send(t, map[string]any{"action": "start", "nonce": session.nonce})
			active := session.receive(t)
			if active.Event != "active" || !adminConsoleHiddenInput(active.Active.Stdin) {
				t.Fatal("CLI did not establish hidden console input")
			}
			if test.disableOutputVT {
				if active.Active != hello.ExpectedActive {
					t.Errorf("CLI active console modes=%+v, want %+v", active.Active, hello.ExpectedActive)
				}
				if !active.PromptVisible || active.PasteControlsLiteral {
					t.Error("native console screen did not interpret startup paste controls before the prompt")
				}
			}
			session.waitPrompt(t)
			session.write(t, test.name, test.input)
			completed := session.receive(t)
			if completed.Event != "completed" || completed.Exit != test.exit || completed.Restored != hello.Original {
				t.Fatalf("CLI console lifecycle failed: exit=%d, expected=%d, modes_restored=%t", completed.Exit, test.exit, completed.Restored == hello.Original)
			}
			if test.disableOutputVT && completed.PasteControlsLiteral {
				t.Error("native console screen displayed literal paste controls during cleanup")
			}
			session.send(t, map[string]any{"action": "ack"})
			output := session.finish(t)
			if requests.Load() != int32(test.requests) {
				t.Errorf("verification requests=%d, want %d", requests.Load(), test.requests)
			}
			want := "Admin setup canceled."
			if test.exit == 0 {
				want = "Admin access verified."
			} else if test.exit == 1 {
				want = "Could not read the key securely."
			}
			if !strings.Contains(ansi.Strip(output), want) {
				t.Error("CLI did not display its expected result")
			}
			t.Logf("console handles verified; original=%+v active=%+v restored=%+v exit=%d requests=%d", hello.Original, active.Active, completed.Restored, completed.Exit, requests.Load())
			if test.disableOutputVT {
				t.Log("native output VT activation/restoration and screen parsing checked; paste markers were injected, not clipboard-generated")
			}
		})
	}
	const readerMode = "production"
	for _, scenario := range []struct {
		name, mode              string
		phases                  []string
		plainCancel, splitFinal bool
	}{
		{"native_reader_lifecycle", "original", []string{"success1", "cancel_partial", "success2"}, false, false},
		{"native_reader_success_only", "success_only", []string{"success1", "success2"}, false, false},
		{"native_reader_cancel_first", "cancel_first", []string{"cancel_partial", "success2"}, false, false},
		{"native_reader_cancel_plain", "cancel_plain", []string{"success1", "cancel_partial", "success2"}, true, false},
		{"native_reader_split_final", "split_final", []string{"success1", "cancel_partial", "success2"}, false, true},
		{"native_reader_queue_startup", "queue_startup", []string{"success1"}, false, false},
		{"native_reader_queue_success", "queue_success", []string{"success1", "success2"}, false, false},
		{"native_reader_queue_cancel", "queue_cancel", []string{"cancel_partial", "success2"}, false, false},
	} {
		queueScenario := strings.HasPrefix(scenario.mode, "queue_")
		name := scenario.name
		expectedReaderType := "*admin.adminSetupConsoleReader"
		t.Run(name, func(t *testing.T) {
			var extra []string
			if scenario.mode != "original" {
				extra = []string{"OPENAI_ADMIN_CONSOLE_SCENARIO=" + scenario.mode}
			}
			extra = append(extra, "OPENAI_ADMIN_CONSOLE_READER="+readerMode)
			session := adminConsoleStart(t, os.Getenv("OPENAI_ADMIN_CONSOLE_OBSERVER"), "TestAdminSetupConsoleObserverChild", extra)
			if session.hello.Scenario != scenario.mode || session.hello.ReaderMode != readerMode {
				t.Fatal("observer selected a different diagnostic scenario")
			}
			if session.connection.SetDeadline(time.Now().Add(10*time.Second)) != nil {
				t.Fatal("could not bound the production observer scenario")
			}
			session.send(t, map[string]any{"action": "start", "nonce": session.nonce})
			sent := map[string]bool{}
			partialPaste := "\x1b[200~sk-admin-SYNTHETIC"
			if scenario.plainCancel {
				partialPaste = "sk-admin-SYNTHETIC"
			}
			canceled, phases := false, 0
			finalEnterSent := false
			checksPassed := false
			queueObserved := false
			wantsCancel := false
			for _, phase := range scenario.phases {
				wantsCancel = wantsCancel || phase == "cancel_partial"
			}
			for {
				frame := session.receive(t)
				if frame.Event != "done" && frame.Event != "reader_checks" && (phases >= len(scenario.phases) || frame.Phase != scenario.phases[phases]) {
					t.Fatal("observer phase order differs from the diagnostic scenario")
				}
				switch frame.Event {
				case "reader_checks":
					if frame.ReaderMode != readerMode || checksPassed || len(frame.Checks) != 37 || !frame.Passed {
						t.Fatal("production reader did not execute the required record-conversion and ABI checks")
					}
					t.Logf("production reader record-conversion and ABI checks: count=%d results=%v", len(frame.Checks), frame.Checks)
					for _, passed := range frame.Checks {
						if !passed {
							t.Fatal("production reader record-conversion or ABI check failed")
						}
					}
					checksPassed = true
				case "startup_queue", "queue_cleanup":
					expectedEvent := "queue_cleanup"
					if scenario.mode == "queue_startup" {
						expectedEvent = "startup_queue"
					}
					if !queueScenario || queueObserved || frame.Event != expectedEvent || phases != 0 {
						t.Fatal("observer reported an unexpected queue snapshot boundary")
					}
					adminConsoleCheckQueueEvidence(t, frame)
					if frame.Event == "queue_cleanup" && (frame.CloseCalls != 1 || frame.CloseActiveReads != 0 || frame.CloseStartedReads != frame.CloseCompletedReads || !frame.ReadsCompleteAtClose || frame.CloseSucceeded == nil || !*frame.CloseSucceeded) {
						t.Fatal("queue cleanup did not follow joined reads and successful Close")
					}
					queueObserved = true
				case "ready":
					if !checksPassed {
						t.Fatal("production reader started before its focused checks completed")
					}
					if scenario.mode == "queue_startup" && !queueObserved {
						t.Fatal("production reader became ready before proving startup queue cleanup")
					}
					if !adminConsoleHiddenInput(frame.Active.Stdin) || frame.Original != session.hello.Original {
						t.Fatal("reader did not establish hidden input from restored modes")
					}
				case "read_started":
					t.Logf("phase=%s read_started=%d read_completed=%d active=%d bytes=%d", frame.Phase, frame.Started, frame.Completed, frame.ActiveReads, frame.ReadBytes)
					if !sent[frame.Phase] {
						session.waitPrompt(t)
						input := adminConsoleSyntheticKey + "\r"
						label := frame.Phase + "/combined"
						if frame.Phase == "success2" {
							input = "sk-admin-SYNTHETIC-console-next\r"
							if scenario.splitFinal {
								input = strings.TrimSuffix(input, "\r")
								label = frame.Phase + "/prefix"
							}
						}
						if frame.Phase == "cancel_partial" {
							input = partialPaste
						}
						session.write(t, label, input)
						sent[frame.Phase] = true
					} else if frame.Phase == "cancel_partial" && frame.ReadBytes == len(partialPaste) && !canceled {
						session.send(t, map[string]any{"action": "cancel", "phase": frame.Phase})
						canceled = true
					}
				case "read_completed":
					t.Logf("phase=%s read_started=%d read_completed=%d active=%d bytes=%d last_read_bytes=%d last_read_error=%s first_category=%s last_category=%s categories=%v", frame.Phase, frame.Started, frame.Completed, frame.ActiveReads, frame.ReadBytes, frame.LastReadBytes, frame.LastReadError, frame.FirstByteCategory, frame.LastByteCategory, frame.ByteCategories)
					if scenario.splitFinal && frame.Phase == "success2" && !finalEnterSent {
						if frame.ByteCategories["CR"] != 0 {
							t.Error("CR reached the final reader before the controller sent this phase's Enter")
						}
						if frame.ReadBytes == 31 && frame.ByteCategories["ascii-printable"] == 31 && frame.LastReadError == "nil" {
							t.Log("final printable prefix consumed; now sending the separate Enter")
							session.write(t, frame.Phase+"/enter", "\r")
							finalEnterSent = true
						}
					}
				case "cancel_result":
					if frame.CancelReturned == nil {
						t.Fatal("observer omitted the actual Cancel result")
					}
					t.Logf("phase=%s actual Cancel=%t", frame.Phase, *frame.CancelReturned)
				case "close_result":
					if frame.CloseSucceeded == nil {
						t.Fatal("observer omitted the actual Close result")
					}
					t.Logf("phase=%s Close calls=%d started=%d completed=%d active=%d reads_complete_at_close=%t close_succeeded=%t", frame.Phase, frame.CloseCalls, frame.CloseStartedReads, frame.CloseCompletedReads, frame.CloseActiveReads, frame.ReadsCompleteAtClose, *frame.CloseSucceeded)
				case "phase_complete":
					adminConsoleLogPhaseDiagnostics(t, frame)
					if scenario.splitFinal && frame.Phase == "success2" && !finalEnterSent {
						t.Error("final helper returned before the controller sent this phase's Enter")
					}
					if frame.CloseCalls != 1 || frame.CloseActiveReads != 0 || frame.CloseStartedReads != frame.CloseCompletedReads || !frame.ReadsCompleteAtClose || frame.CloseSucceeded == nil || !*frame.CloseSucceeded {
						t.Fatalf("native reader Close ordering failed: phase=%s calls=%d started=%d completed=%d active=%d", frame.Phase, frame.CloseCalls, frame.CloseStartedReads, frame.CloseCompletedReads, frame.CloseActiveReads)
					}
					if !frame.Passed || !frame.ReadsComplete || frame.Started != frame.Completed || frame.ActiveReads != 0 || frame.CancelCalls != 1 || frame.CancelReturned == nil || frame.Restored != session.hello.Original || frame.ReaderType != expectedReaderType {
						t.Fatalf("native reader lifecycle failed: phase=%s started=%d completed=%d active=%d", frame.Phase, frame.Started, frame.Completed, frame.ActiveReads)
					}
					if (frame.Phase == "cancel_partial") != frame.ContextCanceled || (frame.Phase != "cancel_partial") != frame.KeyMatches {
						t.Fatal("native reader returned the wrong phase result")
					}
					phases++
					t.Logf("phase=%s reader=%s started=%d completed=%d active=%d modes_restored=true", frame.Phase, frame.ReaderType, frame.Started, frame.Completed, frame.ActiveReads)
					if frame.Phase == "success2" {
						t.Log("success2 verifies later-key ownership in the surviving reader process; it is not a shell read")
					}
				case "done":
					if !frame.Passed || !checksPassed || frame.Phases != len(scenario.phases) || phases != len(scenario.phases) || canceled != wantsCancel || queueObserved != queueScenario {
						t.Fatal("native reader did not complete the diagnostic scenario's required phases")
					}
					session.send(t, map[string]any{"action": "ack"})
					session.finish(t)
					return
				default:
					t.Fatal("observer sent an unexpected control event")
				}
			}
		})
	}
	adminConsoleRunParityCases(t)
}

func adminConsoleRunParityCases(t *testing.T) {
	for _, fixture := range []struct{ name, class string }{
		{"printable_boundary", "accepted-input"}, {"repeat_boundary", "normalization-control"},
		{"repeat_raw_storage", "accepted-input"},
		{"backspace_delete", "accepted-input"}, {"ctrl_c", "cancel-input"}, {"ctrl_d", "cancel-input"},
		{"bracketed_paste", "accepted-input"}, {"invalid_paste_space", "rejected-input"},
		{"invalid_paste_nested", "rejected-input"}, {"incomplete_paste_ctrl_c", "cancel-input"},
		{"nul", "rejected-input"}, {"space", "rejected-input"}, {"tab", "rejected-input"},
		{"unicode", "rejected-input"}, {"surrogate_pair", "rejected-input"}, {"lone_surrogate", "normalization-control"},
		{"modifier_transitions", "accepted-input"}, {"navigation", "rejected-input"}, {"alt_ascii", "rejected-input"},
		{"altgr_translated_ascii", "accepted-input"}, {"altgr_physical_ascii", "accepted-input"},
		{"alt_numpad_release", "normalization-control"}, {"malformed_alt_release", "unsupported-record"},
		{"alt_numpad_raw_storage", "accepted-input"},
	} {
		t.Run("native_input/"+fixture.name, func(t *testing.T) {
			frame := adminConsoleObserveParity(t, fixture.name, fixture.class, "production")
			exact := adminConsoleParityExpected(fixture.name, frame)
			t.Logf("production input contract fixture=%s class=%s exact=%t outcome=%s length=%d", fixture.name, fixture.class, exact, frame.ParserOutcome, frame.AcceptedKeyLength)
			if !exact {
				t.Error("production reader did not preserve the fixture's expected input contract")
			}
		})
	}
}

// Expected keys are independent of the native record writer. Normalization
// controls require the queue shape observed before Read; raw controls retain
// the full repeated-key and Alt-release contracts. Legacy UV evidence stays
// pinned at 4ef1a0ee instead of remaining a mandatory product success gate.
func adminConsoleParityExpected(fixture string, frame adminConsoleTestFrame) bool {
	if fixture == "ctrl_c" || fixture == "ctrl_d" || fixture == "incomplete_paste_ctrl_c" {
		return frame.ParserOutcome == "canceled" && frame.KeyEmpty
	}
	switch fixture {
	case "invalid_paste_space", "invalid_paste_nested", "nul", "space", "tab", "unicode", "surrogate_pair", "navigation", "alt_ascii", "malformed_alt_release":
		return frame.ParserOutcome == "invalid" && frame.KeyEmpty
	case "alt_numpad_release":
		// The native VT writer adds ESC prefixes before either reader starts.
		return frame.ParserOutcome == "invalid" && frame.KeyEmpty && frame.Peek != nil &&
			frame.Peek.Peeked == 33 && frame.Peek.Categories["ESC"] == 2 && frame.Peek.Categories["ascii-printable"] == 30
	}
	const prefix = "sk-admin-SYNTHETIC-parity-"
	var suffix string
	switch fixture {
	case "printable_boundary":
		suffix = "!\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~"
	case "repeat_boundary":
		if frame.Peek == nil || frame.Peek.Peeked != 60 || frame.Peek.MaxRepeat != 1 || frame.Peek.Repeat37Records != 0 || frame.Peek.RepeatTotal != 60 {
			return false
		}
		suffix = "0123456789abcdef0123456789abcdefa"
	case "repeat_raw_storage":
		suffix = "0123456789abcdef0123456789abcdef" + strings.Repeat("a", 37)
	case "backspace_delete":
		suffix = "ad"
	case "bracketed_paste":
		suffix = "paste"
	case "modifier_transitions":
		suffix = "a"
	case "altgr_translated_ascii", "altgr_physical_ascii":
		suffix = "@z"
	case "alt_numpad_raw_storage":
		suffix = "Az"
	case "lone_surrogate":
		// VT normalization removed these records before the production reader.
		if frame.Peek == nil || frame.Peek.Peeked != 27 || frame.Peek.Categories["surrogate"] != 0 || frame.Peek.Categories["ascii-printable"] != 26 {
			return false
		}
	default:
		return false
	}
	want := prefix + suffix
	digest := sha256.Sum256([]byte(want))
	return frame.ParserOutcome == "accepted" && frame.AcceptedKeyLength == len(want) && frame.AcceptedKeySHA256 == hex.EncodeToString(digest[:])
}

func adminConsoleObserveParity(t *testing.T, fixture, class, mode string) adminConsoleTestFrame {
	t.Helper()
	session := adminConsoleStart(t, os.Getenv("OPENAI_ADMIN_CONSOLE_OBSERVER"), "TestAdminSetupConsoleParityChild", []string{
		"OPENAI_ADMIN_CONSOLE_PARITY=" + fixture, "OPENAI_ADMIN_CONSOLE_READER=" + mode,
	})
	if session.hello.Scenario != "parity/"+fixture || session.hello.ReaderMode != mode {
		t.Fatal("parity observer selected a different fixture or reader")
	}
	if session.connection.SetDeadline(time.Now().Add(10*time.Second)) != nil {
		t.Fatal("could not bound the native parity observer")
	}
	session.send(t, map[string]any{"action": "start", "nonce": session.nonce})
	expectedReader := "*admin.adminSetupConsoleReader"
	ready, written, peeked, promptObserved := false, false, false, false
	rawStorage := fixture == "repeat_raw_storage" || fixture == "alt_numpad_raw_storage"
	var activeInputMode uint32
	var requested, accepted int
	var observedPeek *adminConsoleTestPeek
	for {
		frame := session.receive(t)
		if frame.Phase != fixture {
			t.Fatal("parity observer changed its fixture")
		}
		switch frame.Event {
		case "ready":
			if ready || !adminConsoleHiddenInput(frame.Active.Stdin) || frame.Original != session.hello.Original || frame.ReaderType != expectedReader {
				t.Fatal("parity observer did not establish the required native hidden-input reader")
			}
			ready = true
			activeInputMode = frame.Active.Stdin
		case "parity_write":
			t.Logf("native fixture acceptance requested_records=%d accepted_records=%d write_succeeded=%t", frame.RecordsRequested, frame.RecordsWritten, frame.WriteSucceeded)
			if !ready || written || !frame.WriteSucceeded || frame.RecordsRequested <= 0 || frame.RecordsWritten != frame.RecordsRequested {
				t.Fatal("native console did not accept the complete fixed fixture")
			}
			injectionMode := activeInputMode
			if rawStorage {
				injectionMode &^= windows.ENABLE_VIRTUAL_TERMINAL_INPUT
			}
			if frame.Injection == nil || frame.Injection.RawStorage != rawStorage || frame.Injection.InjectionMode != injectionMode || !frame.Injection.EchoOff || !frame.Injection.ActiveModeRestored {
				t.Fatal("native fixture did not preserve hidden input and restore its exact active mode")
			}
			t.Logf("native fixture injection raw_storage=%t mode=%d echo_off=%t active_mode_restored=%t", rawStorage, frame.Injection.InjectionMode, frame.Injection.EchoOff, frame.Injection.ActiveModeRestored)
			requested, accepted, written = frame.RecordsRequested, frame.RecordsWritten, true
		case "parity_peek":
			if !written || peeked || frame.Peek == nil {
				t.Fatal("native fixture queue observation was absent or out of order")
			}
			t.Logf("native fixture queue metadata: %+v", *frame.Peek)
			peek := frame.Peek
			if !peek.Complete || !peek.CountBeforeSucceeded || !peek.CountAfterSucceeded || !peek.PeekSucceeded || peek.PendingBefore == 0 || peek.PendingBefore > 256 || peek.Peeked != peek.PendingBefore || peek.PendingAfter != peek.PendingBefore || !frame.RawStorageProved {
				t.Fatal("native fixture queue observation was incomplete or changed its record count")
			}
			if rawStorage {
				if !peek.RecordsMatchFixture || peek.Peeked != uint32(requested) || peek.Categories["ESC"] != 0 || peek.Categories["CR"] != 1 {
					t.Fatal("raw storage did not preserve the complete fixed native fixture")
				}
				if fixture == "repeat_raw_storage" && (peek.Repeat37Records != 1 || peek.MaxRepeat != 37 || peek.RepeatTotal != 96) {
					t.Fatal("raw repeat control requires a native repeat37 record before Read")
				}
				if fixture == "alt_numpad_raw_storage" && (peek.AltReleaseARecords != 1 || peek.CharacterKeyUpRecords != 1 || peek.ZeroCharacterAltDigits != 2 || peek.RepeatTotal != 31) {
					t.Fatal("raw Alt control requires zero-character digits and the character-bearing Alt release before Read")
				}
			}
			observedPeek, peeked = peek, true
		case "read_started":
			if !written || !peeked {
				t.Fatal("parity reader started before native fixture injection and queue observation completed")
			}
			if !promptObserved {
				session.waitPrompt(t)
				promptObserved = true
			}
		case "read_completed":
			if !written {
				t.Fatal("parity reader completed before fixture injection")
			}
		case "cancel_result":
			if frame.CancelReturned == nil {
				t.Fatal("parity observer omitted the actual Cancel result")
			}
		case "close_result":
			if frame.CloseSucceeded == nil {
				t.Fatal("parity observer omitted the actual Close result")
			}
		case "parity_complete":
			adminConsoleLogPhaseDiagnostics(t, frame)
			t.Logf("native fixture result class=%s outcome=%s accepted_length=%d timed_out=%t context_canceled_before_cleanup=%t", frame.FixtureClass, frame.ParserOutcome, frame.AcceptedKeyLength, frame.TimedOut, frame.ContextCanceledBeforeCleanup)
			// Always acknowledge a completed observation before asserting its result.
			session.send(t, map[string]any{"action": "ack"})
			session.finish(t)
			if !ready || !written || !peeked || !promptObserved || !frame.Passed || frame.FixtureClass != class || frame.Scenario != session.hello.Scenario || frame.ReaderMode != mode || frame.ReaderType != expectedReader {
				t.Fatal("parity observer did not complete the required fixture and reader lifecycle")
			}
			if !frame.WriteSucceeded || frame.RecordsRequested != requested || frame.RecordsWritten != accepted || frame.TimedOut || frame.ContextCanceledBeforeCleanup || !frame.ObserverHealthy || !frame.RestoredModesMatch || frame.Restored != session.hello.Original {
				t.Fatal("parity fixture delivery, deadline, or console restoration failed")
			}
			if !frame.ReadsComplete || frame.Started == 0 || frame.Started != frame.Completed || frame.ActiveReads != 0 || frame.CancelCalls != 1 || frame.CancelReturned == nil || frame.CloseCalls != 1 || frame.CloseActiveReads != 0 || frame.CloseStartedReads != frame.CloseCompletedReads || !frame.ReadsCompleteAtClose || frame.CloseSucceeded == nil || !*frame.CloseSucceeded {
				t.Fatal("parity observer did not join its reads before successful Close")
			}
			if len(frame.Predicates) != 17 {
				t.Fatal("parity observer omitted required lifecycle predicates")
			}
			for _, valid := range frame.Predicates {
				if !valid {
					t.Fatal("parity observer reported a failed lifecycle predicate")
				}
			}
			switch frame.ParserOutcome {
			case "accepted":
				digest, err := hex.DecodeString(frame.AcceptedKeySHA256)
				if err != nil || len(digest) != sha256.Size || frame.AcceptedKeyLength <= 0 || frame.KeyEmpty || frame.ReadErrorCategory != "nil" {
					t.Fatal("parity observer omitted its accepted-key identity")
				}
			case "canceled", "empty", "invalid":
				if frame.AcceptedKeySHA256 != "" || frame.AcceptedKeyLength != 0 || !frame.KeyEmpty {
					t.Fatal("parity observer retained a key after a rejected or canceled result")
				}
				expectedError := map[string]string{"canceled": "context.Canceled", "empty": "errAdminSetupKeyEmpty", "invalid": "errAdminSetupKeyInvalid"}[frame.ParserOutcome]
				if frame.ReadErrorCategory != expectedError {
					t.Fatal("parity observer returned inconsistent parser outcome metadata")
				}
			default:
				t.Fatal("parity observer returned an unexpected parser outcome")
			}
			frame.Peek = observedPeek
			return frame
		default:
			t.Fatal("parity observer sent an unexpected control event")
		}
	}
}

func adminConsoleCheckQueueEvidence(t *testing.T, frame adminConsoleTestFrame) {
	t.Helper()
	queue := frame.Queue
	if queue == nil {
		t.Fatal("observer omitted queue snapshot evidence")
	}
	t.Logf("queue boundary=%s phase=%s requested=%d accepted=%d pending_before=%d pending_after=%d write=%t count_before=%t count_after=%t echo_off_before=%t echo_off_after=%t passed=%t", frame.Event, frame.Phase, queue.RecordsRequested, queue.RecordsWritten, queue.PendingBefore, queue.PendingAfter, queue.WriteSucceeded, queue.CountBeforeSucceeded, queue.CountAfterSucceeded, queue.EchoOffBefore, queue.EchoOffAfter, queue.Passed)
	if queue.RecordsRequested != 5000 || queue.RecordsWritten != queue.RecordsRequested || queue.PendingBefore <= 32 || queue.PendingAfter != 0 || !queue.WriteSucceeded || !queue.CountBeforeSucceeded || !queue.CountAfterSucceeded || !queue.EchoOffBefore || !queue.EchoOffAfter || !queue.Passed {
		t.Fatal("production reader failed the finite queue snapshot boundary")
	}
}

func adminConsoleLogPhaseDiagnostics(t *testing.T, frame adminConsoleTestFrame) {
	t.Helper()
	// Select only observed predicates, counters, modes, and fixed categories.
	// Exclude the control nonce and never stringify input bytes or raw errors.
	diagnostic := map[string]any{
		"phase": frame.Phase, "passed": frame.Passed, "predicates": frame.Predicates,
		"read_error_category": frame.ReadErrorCategory, "key_empty": frame.KeyEmpty, "key_matches": frame.KeyMatches,
		"context_canceled": frame.ContextCanceled, "control_valid": frame.ControlValid, "observer_healthy": frame.ObserverHealthy,
		"original": frame.Original, "active": frame.Active, "restored": frame.Restored, "restored_modes_match": frame.RestoredModesMatch,
		"reader_type": frame.ReaderType, "started": frame.Started, "completed": frame.Completed, "active_reads": frame.ActiveReads,
		"read_bytes": frame.ReadBytes, "last_read_bytes": frame.LastReadBytes, "last_read_error": frame.LastReadError,
		"first_byte_category": frame.FirstByteCategory, "last_byte_category": frame.LastByteCategory, "byte_categories": frame.ByteCategories,
		"reads_complete": frame.ReadsComplete, "cancel_calls": frame.CancelCalls, "cancel_returned": frame.CancelReturned,
		"close_calls": frame.CloseCalls, "close_started_reads": frame.CloseStartedReads, "close_completed_reads": frame.CloseCompletedReads,
		"close_active_reads": frame.CloseActiveReads, "reads_complete_at_close": frame.ReadsCompleteAtClose, "close_succeeded": frame.CloseSucceeded,
	}
	encoded, err := json.Marshal(diagnostic)
	if err != nil {
		t.Fatal("could not encode sanitized phase diagnostics")
	}
	t.Logf("native phase diagnostics: %s", encoded)
}

// This process stays attached after the real main child exits, so restored modes
// come from live console handles instead of handles already closed at process exit.
func TestMainDispatchAdminSetupConsoleHost(t *testing.T) {
	if os.Getenv("OPENAI_ADMIN_CONSOLE_CONTROL") == "" {
		return
	}
	connection := adminConsoleDial(t, os.Getenv("OPENAI_ADMIN_CONSOLE_CONTROL"))
	defer connection.Close()
	original := adminConsoleGetTestModes(t)
	var expectedActive adminConsoleTestModes
	disabledOutputVT := os.Getenv("OPENAI_ADMIN_CONSOLE_OUTPUT_VT") == "disabled"
	if disabledOutputVT {
		output := windows.Handle(os.Stderr.Fd())
		const required = windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING | windows.ENABLE_PROCESSED_OUTPUT
		fixtureMode := original.Stderr &^ required
		if windows.SetConsoleMode(output, fixtureMode) != nil {
			t.Fatal("console host could not disable output VT and processed output")
		}
		original = adminConsoleGetTestModes(t)
		if original.Stderr != fixtureMode {
			t.Fatal("console host did not establish its exact output fixture mode")
		}
		// Observe whether stdout shares stderr's screen buffer, then restore the fixture.
		if windows.SetConsoleMode(output, fixtureMode|required) != nil {
			t.Fatal("console host could not establish expected output modes")
		}
		expectedActive = adminConsoleGetTestModes(t)
		if expectedActive.Stderr != fixtureMode|required {
			t.Fatal("console host did not observe enabled output VT and processed output")
		}
		expectedActive.Stdin = windows.ENABLE_VIRTUAL_TERMINAL_INPUT | windows.ENABLE_WINDOW_INPUT | windows.ENABLE_EXTENDED_FLAGS
		if windows.SetConsoleMode(output, fixtureMode) != nil || adminConsoleGetTestModes(t) != original {
			t.Fatal("console host did not restore disabled output modes before CLI startup")
		}
	}
	nonce := os.Getenv("OPENAI_ADMIN_CONSOLE_NONCE")
	adminConsoleSend(t, connection, map[string]any{"event": "hello", "nonce": nonce, "original": original, "expected_active": expectedActive})
	decoder := connection.decoder
	var control struct{ Action, Nonce string }
	if decoder.Decode(&control) != nil || control.Action != "start" || control.Nonce != nonce {
		t.Fatal("console host authentication failed")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestMainDispatchProcess$", "--", "openai", "setup", "admin")
	child.Env = append(os.Environ(), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1")
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal("console host could not start the real main child")
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	activeSent := false
	for {
		select {
		case err := <-done:
			if ctx.Err() != nil {
				t.Fatal("real main child required watchdog termination")
			}
			if !activeSent {
				t.Fatal("real main child exited before hidden input")
			}
			exit := 0
			if err != nil {
				var status *exec.ExitError
				if !errors.As(err, &status) {
					t.Fatal("real main child wait failed")
				}
				exit = status.ExitCode()
			}
			frame := map[string]any{"event": "completed", "exit": exit, "restored": adminConsoleGetTestModes(t)}
			if disabledOutputVT {
				screen, err := readOutputConsole(os.Stderr)
				if err != nil {
					t.Fatal("console host could not inspect the completed native screen")
				}
				frame["paste_controls_literal"] = strings.Contains(screen, "?2004h") || strings.Contains(screen, "?2004l")
			}
			adminConsoleSend(t, connection, frame)
			if decoder.Decode(&control) != nil || control.Action != "ack" {
				t.Fatal("console host did not receive teardown acknowledgement")
			}
			return
		case <-ticker.C:
			active := adminConsoleGetTestModes(t)
			if !activeSent && adminConsoleHiddenInput(active.Stdin) {
				frame := map[string]any{"event": "active", "active": active}
				if disabledOutputVT {
					screen, err := readOutputConsole(os.Stderr)
					if err != nil {
						t.Fatal("console host could not inspect the pending native screen")
					}
					if !strings.Contains(screen, "Admin API key (hidden):") {
						continue
					}
					frame["active"] = adminConsoleGetTestModes(t)
					frame["prompt_visible"] = true
					frame["paste_controls_literal"] = strings.Contains(screen, "?2004h") || strings.Contains(screen, "?2004l")
				}
				adminConsoleSend(t, connection, frame)
				activeSent = true
			}
		}
	}
}

func adminConsoleGetTestModes(t *testing.T) adminConsoleTestModes {
	t.Helper()
	var modes adminConsoleTestModes
	for _, item := range []struct {
		file *os.File
		mode *uint32
	}{{os.Stdin, &modes.Stdin}, {os.Stdout, &modes.Stdout}, {os.Stderr, &modes.Stderr}} {
		if windows.GetConsoleMode(windows.Handle(item.file.Fd()), item.mode) != nil {
			adminConsoleLogHandleFailure(t)
			t.Fatal("observer standard handle is not a Windows console")
		}
	}
	return modes
}

func adminConsoleLogHandleFailure(t *testing.T) {
	t.Helper()
	for _, item := range []struct {
		name     string
		file     *os.File
		standard uint32
	}{{"stdin", os.Stdin, windows.STD_INPUT_HANDLE}, {"stdout", os.Stdout, windows.STD_OUTPUT_HANDLE}, {"stderr", os.Stderr, windows.STD_ERROR_HANDLE}} {
		handle := windows.Handle(item.file.Fd())
		fileType, typeErr := windows.GetFileType(handle)
		var mode uint32
		modeErr := windows.GetConsoleMode(handle, &mode)
		standard, standardErr := windows.GetStdHandle(item.standard)
		var standardMode uint32
		standardModeErr := windows.GetConsoleMode(standard, &standardMode)
		t.Logf("console handle=%s file_type=%d file_type_error=%d mode=%d mode_error=%d std_error=%d go_equals_std=%t std_null=%t std_invalid=%t std_mode=%d std_mode_error=%d", item.name, fileType, adminConsoleErrorCode(typeErr), mode, adminConsoleErrorCode(modeErr), adminConsoleErrorCode(standardErr), handle == standard, standard == 0, standard == windows.InvalidHandle, standardMode, adminConsoleErrorCode(standardModeErr))
	}
}

func adminConsoleErrorCode(err error) uint32 {
	if err == nil {
		return 0
	}
	var code syscall.Errno
	if errors.As(err, &code) {
		return uint32(code)
	}
	return ^uint32(0)
}

func adminConsoleHiddenInput(mode uint32) bool {
	return mode&(windows.ENABLE_ECHO_INPUT|windows.ENABLE_LINE_INPUT) == 0 && mode&windows.ENABLE_VIRTUAL_TERMINAL_INPUT != 0
}

type adminConsoleCapture struct {
	sync.Mutex
	data     []byte
	overflow bool
}

func (capture *adminConsoleCapture) Write(data []byte) (int, error) {
	capture.Lock()
	defer capture.Unlock()
	if len(capture.data)+len(data) <= 1024*1024 {
		capture.data = append(capture.data, data...)
	} else {
		capture.overflow = true
	}
	return len(data), nil // Continue draining even when a faulty child floods output.
}
func (capture *adminConsoleCapture) text() string {
	capture.Lock()
	defer capture.Unlock()
	return string(capture.data)
}

type adminConsoleSession struct {
	console, process windows.Handle
	input, output    *os.File
	connection       *adminConsoleConnection
	capture          adminConsoleCapture
	drained          chan error
	hello            adminConsoleTestFrame
	nonce            string
	finished         bool
	prompts          int
	writes           int
	acceptedBytes    int
}

func adminConsoleStart(t *testing.T, executable, testName string, extra []string) *adminConsoleSession {
	t.Helper()
	listener, nonce := adminConsoleListen(t)
	defer listener.Close()
	extra = append(extra, "OPENAI_ADMIN_CONSOLE_CONTROL="+listener.Addr().String(), "OPENAI_ADMIN_CONSOLE_NONCE="+nonce)
	session := startWindowsPTY(t, executable, []string{"-test.run=^" + testName + "$", "-test.v"}, extra)
	session.nonce = nonce
	session.connection = adminConsoleAccept(t, listener, nonce)
	// Accept consumes hello while preserving all of its sanitized evidence.
	session.hello = session.connection.hello
	return session
}

// startWindowsPTY owns the terminal and drains output for both public CLI
// probes and observers that additionally use a private control connection.
func startWindowsPTY(t *testing.T, executable string, args, extra []string) *adminConsoleSession {
	t.Helper()
	inputRead, inputWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer inputRead.Close()
	outputRead, outputWrite, err := os.Pipe()
	if err != nil {
		inputWrite.Close()
		t.Fatal(err)
	}
	defer outputWrite.Close()
	session := &adminConsoleSession{input: inputWrite, output: outputRead, drained: make(chan error, 1)}
	t.Cleanup(func() { session.finish(t) })
	go func() { _, err := io.Copy(&session.capture, outputRead); session.drained <- err }()
	if err := windows.CreatePseudoConsole(windows.Coord{X: 120, Y: 40}, windows.Handle(inputRead.Fd()), windows.Handle(outputWrite.Fd()), 0, &session.console); err != nil {
		t.Fatalf("create native ConPTY: %v", err)
	}
	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		t.Fatal(err)
	}
	defer attributes.Delete()
	// This attribute takes the opaque HPCON value as lpValue, not &HPCON.
	// Reinterpret its stored bits without a Go uintptr-to-pointer conversion.
	// https://learn.microsoft.com/en-us/windows/console/creating-a-pseudoconsole-session
	consoleValue := *(*unsafe.Pointer)(unsafe.Pointer(&session.console))
	if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, consoleValue, unsafe.Sizeof(session.console)); err != nil {
		t.Fatal(err)
	}
	startup := windows.StartupInfoEx{StartupInfo: windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfoEx{}))}, ProcThreadAttributeList: attributes.List()}
	application, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		t.Fatal(err)
	}
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{executable}, args...)))
	if err != nil {
		t.Fatal(err)
	}
	environment := append(adminConsoleEnvironment(t.TempDir()), extra...)
	sort.Slice(environment, func(i, j int) bool { return strings.ToUpper(environment[i]) < strings.ToUpper(environment[j]) })
	block := utf16.Encode([]rune(strings.Join(environment, "\x00") + "\x00\x00"))
	var information windows.ProcessInformation
	launchErr := adminConsoleWithFreshStandardHandles(func() error {
		return windows.CreateProcess(application, command, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT, &block[0], nil, &startup.StartupInfo, &information)
	})
	// A child can start successfully even if restoring the worker table fails.
	// Transfer its ownership before reporting either launch or restoration errors.
	session.process = information.Process
	if information.Thread != 0 {
		windows.CloseHandle(information.Thread)
	}
	if launchErr != nil {
		t.Fatalf("start native console child: %v", launchErr)
	}
	inputRead.Close()
	outputWrite.Close()
	return session
}

// This isolated worker launches console children sequentially. Leave its Go
// os.Std* objects untouched; only prevent redirected table entries reaching the
// child before Windows supplies the new ConPTY's console handles.
// https://learn.microsoft.com/en-us/windows/console/getstdhandle
func adminConsoleWithFreshStandardHandles(start func() error) (err error) {
	if os.Getenv("OPENAI_ADMIN_CONSOLE_WORKER") != "1" {
		return errors.New("console standard-handle setup requires the isolated worker")
	}
	ids := [...]uint32{windows.STD_INPUT_HANDLE, windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE}
	var original [3]windows.Handle
	for i, id := range ids {
		original[i], err = windows.GetStdHandle(id)
		if err != nil {
			return err
		}
	}
	changed := 0
	defer func() {
		var restoreErr error
		for i := 0; i < changed; i++ {
			restoreErr = errors.Join(restoreErr, windows.SetStdHandle(ids[i], original[i]))
		}
		if restoreErr != nil {
			err = errors.Join(err, errors.New("could not restore the worker standard-handle table"), restoreErr)
		}
	}()
	for _, id := range ids {
		if err = windows.SetStdHandle(id, 0); err != nil {
			return err
		}
		changed++
	}
	return start()
}

// Keep hello with its accepted connection without global mutable test state.
type adminConsoleConnection struct {
	net.Conn
	decoder *json.Decoder
	hello   adminConsoleTestFrame
}

func adminConsoleListen(t *testing.T) (*net.TCPListener, string) {
	t.Helper()
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		listener.Close()
		t.Fatal(err)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		listener.Close()
		t.Fatal(err)
	}
	return listener, hex.EncodeToString(nonce[:])
}
func adminConsoleAccept(t *testing.T, listener *net.TCPListener, nonce string) *adminConsoleConnection {
	t.Helper()
	connection, err := listener.Accept()
	if err != nil {
		t.Fatal("console child did not connect before the watchdog")
	}
	if err := connection.SetDeadline(time.Now().Add(40 * time.Second)); err != nil {
		connection.Close()
		t.Fatal(err)
	}
	control := &adminConsoleConnection{Conn: connection, decoder: json.NewDecoder(io.LimitReader(connection, 128*1024))}
	if control.decoder.Decode(&control.hello) != nil || control.hello.Event != "hello" || control.hello.Nonce != nonce {
		connection.Close()
		t.Fatal("console control authentication failed")
	}
	return control
}
func adminConsoleDial(t *testing.T, address string) *adminConsoleConnection {
	t.Helper()
	host, _, err := net.SplitHostPort(address)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || !ip.IsLoopback() {
		t.Fatal("console control address must be loopback")
	}
	connection, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		t.Fatal("console control connection failed")
	}
	if connection.SetDeadline(time.Now().Add(40*time.Second)) != nil {
		connection.Close()
		t.Fatal("console control deadline failed")
	}
	return &adminConsoleConnection{Conn: connection, decoder: json.NewDecoder(io.LimitReader(connection, 128*1024))}
}
func adminConsoleSend(t *testing.T, connection net.Conn, frame any) {
	t.Helper()
	if json.NewEncoder(connection).Encode(frame) != nil {
		t.Fatal("console control write failed")
	}
}
func (session *adminConsoleSession) send(t *testing.T, frame any) {
	adminConsoleSend(t, session.connection, frame)
}
func (session *adminConsoleSession) receive(t *testing.T) adminConsoleTestFrame {
	t.Helper()
	var frame adminConsoleTestFrame
	if session.connection.decoder.Decode(&frame) != nil {
		t.Fatal("console control ended before the expected result")
	}
	return frame
}
func (session *adminConsoleSession) write(t *testing.T, label, input string) {
	t.Helper()
	n, err := io.WriteString(session.input, input)
	session.writes++
	session.acceptedBytes += n
	// Pipe acceptance is not evidence of delivery to the application's reader.
	t.Logf("console pipe acceptance write=%d label=%s requested_bytes=%d accepted_bytes=%d total_accepted_bytes=%d error_present=%t", session.writes, label, len(input), n, session.acceptedBytes, err != nil)
	if err != nil || n != len(input) {
		t.Fatal("console input pipe did not accept the complete synthetic write")
	}
}
func (session *adminConsoleSession) waitPrompt(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Count(ansi.Strip(session.capture.text()), "Admin API key (hidden):") > session.prompts {
			session.prompts++
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("console never displayed its hidden-input prompt")
}

func (session *adminConsoleSession) finish(t *testing.T) string {
	t.Helper()
	if session.finished {
		return session.capture.checkedText(t)
	}
	session.finished = true
	if session.connection != nil {
		defer session.connection.Close()
	}
	if session.input != nil {
		defer session.input.Close()
	}
	if session.output != nil {
		defer session.output.Close()
	}
	if session.process != 0 {
		defer windows.CloseHandle(session.process)
		state, err := windows.WaitForSingleObject(session.process, 10000)
		if err != nil || state != windows.WAIT_OBJECT_0 {
			t.Error("console child required watchdog termination")
			_ = windows.TerminateProcess(session.process, 1)
			if state, err := windows.WaitForSingleObject(session.process, 5000); err != nil || state != windows.WAIT_OBJECT_0 {
				t.Error("terminated console child could not be reaped")
			}
		} else {
			var exit uint32
			if windows.GetExitCodeProcess(session.process, &exit) != nil || exit != 0 {
				t.Error("console observer child did not exit successfully")
			}
		}
	}
	if session.console != 0 {
		closed := make(chan struct{})
		go func() { windows.ClosePseudoConsole(session.console); close(closed) }()
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Error("ConPTY close exceeded its watchdog")
			session.output.Close()
		}
		// Keep draining through ClosePseudoConsole's final frame, including teardown.
		select {
		case err := <-session.drained:
			if err != nil {
				t.Error("ConPTY output drain failed")
			}
		case <-time.After(5 * time.Second):
			t.Error("ConPTY output did not close after teardown")
		}
	}
	return session.capture.checkedText(t)
}

func (capture *adminConsoleCapture) checkedText(t *testing.T) string {
	t.Helper()
	output := capture.text()
	normalized := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, ansi.Strip(output))
	if strings.Contains(output, adminConsoleSyntheticKey) || strings.Contains(normalized, "sk-admin-SYNTHETIC") || strings.Contains(normalized, "QRQRQRQRQRQRQRQR") {
		t.Error("synthetic key bytes appeared in console output")
		return "" // Never copy a privacy failure into the enclosing test's logs.
	}
	capture.Lock()
	overflow := capture.overflow
	capture.Unlock()
	if overflow {
		t.Error("console output exceeded the capture budget; privacy evidence is incomplete")
		return ""
	}
	return output
}

func adminConsoleEnvironment(home string) []string {
	var environment []string
	for _, name := range []string{"SystemRoot", "SystemDrive", "WINDIR", "PATH", "TEMP", "TMP", "GOMODCACHE", "ImageOS", "ImageVersion"} {
		if value := os.Getenv(name); value != "" {
			environment = append(environment, name+"="+value)
		}
	}
	// Preserve explicit offline constraints without forwarding host proxy URLs or Go hooks.
	for name, value := range map[string]string{
		"GOPROXY": "off", "GOTOOLCHAIN": "local", "GOENV": "off", "GOWORK": "off",
	} {
		if os.Getenv(name) == value {
			environment = append(environment, name+"="+value)
		}
	}
	// Keep the existing Go caches while isolating all application home paths.
	goPath := os.Getenv("GOPATH")
	if goPath == "" {
		originalHome, _ := os.UserHomeDir()
		goPath = filepath.Join(originalHome, "go")
	}
	goCache := os.Getenv("GOCACHE")
	if goCache == "" {
		originalCache, _ := os.UserCacheDir()
		goCache = filepath.Join(originalCache, "go-build")
	}
	return append(environment, "GOPATH="+goPath, "GOCACHE="+goCache, "HOME="+home, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"), "GOMAXPROCS=2", "GOFLAGS=-p=2 -mod=readonly", "TERM=xterm-256color", "NO_COLOR=1")
}

func TestMainDispatchConsoleEnvironment(t *testing.T) {
	constraints := map[string]string{
		"GOPROXY": "off", "GOTOOLCHAIN": "local", "GOENV": "off", "GOWORK": "off",
	}
	for name, value := range constraints {
		t.Setenv(name, value)
	}
	t.Setenv("GOFLAGS", "-mod=mod -p=99")
	t.Setenv("GOMAXPROCS", "99")
	t.Setenv("OPENAI_API_KEY", "synthetic-unused-key")
	t.Setenv("HTTPS_PROXY", "https://unexpected.invalid")
	for _, accepted := range []bool{true, false} {
		if !accepted {
			for name := range constraints {
				t.Setenv(name, "unexpected-host-setting")
			}
		}
		environment := map[string]string{}
		for _, entry := range adminConsoleEnvironment(t.TempDir()) {
			name, value, _ := strings.Cut(entry, "=")
			environment[strings.ToUpper(name)] = value
		}
		for name, value := range constraints {
			if accepted && environment[name] != value || !accepted && environment[name] != "" {
				t.Errorf("console worker did not constrain %s", name)
			}
		}
		if environment["GOFLAGS"] != "-p=2 -mod=readonly" || environment["GOMAXPROCS"] != "2" {
			t.Error("console worker lost its fixed Go build limits")
		}
		if environment["OPENAI_API_KEY"] != "" || environment["HTTPS_PROXY"] != "" {
			t.Error("console worker inherited credentials or an unapproved proxy")
		}
	}
}

func adminConsoleLogExecutable(t *testing.T, role, path string) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal("could not open console executable for identity verification")
	}
	digest := sha256.New()
	_, readErr := io.Copy(digest, file)
	closeErr := file.Close()
	if readErr != nil || closeErr != nil {
		t.Fatal("could not hash the complete console executable")
	}
	version := windows.RtlGetVersion()
	t.Logf("console identity role=%q sha256=%s runtime=%q platform=%s/%s windows=%d.%d.%d ImageOS=%q ImageVersion=%q",
		role, hex.EncodeToString(digest.Sum(nil)), runtime.Version(), runtime.GOOS, runtime.GOARCH,
		version.MajorVersion, version.MinorVersion, version.BuildNumber, os.Getenv("ImageOS"), os.Getenv("ImageVersion"))
}
