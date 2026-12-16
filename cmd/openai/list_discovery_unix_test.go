//go:build !windows

package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/generated/commands"
	"github.com/openai/openai-cli/internal/app"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestMainListCommandsOpenPager(t *testing.T) {
	testConfiguredListCommands(t, true)
}

func TestMainListCommandsBrowseByDefault(t *testing.T) {
	testConfiguredListCommands(t, false)
}

func testConfiguredListCommands(t *testing.T, direct bool) {
	t.Helper()
	app.ConfigureCommand(commands.Command)
	// Limit concurrent PTYs, CLI processes, and fixture servers on large hosts.
	observerSlots := make(chan struct{}, 4)
	count := 0
	var walk func(*cli.Command, []string)
	walk = func(parent *cli.Command, path []string) {
		for _, command := range parent.Commands {
			names := command.Names()
			list := slices.ContainsFunc(names, func(name string) bool {
				return name == "list" || name == "ls" || strings.HasPrefix(name, "list-")
			})
			for _, name := range names {
				args := append(slices.Clone(path), name)
				if len(command.Commands) != 0 {
					walk(command, args)
				}
				if !list || command.Action == nil {
					continue
				}
				count++
				t.Run(strings.Join(args[1:], " "), func(t *testing.T) {
					if slices.Equal(args, []string{"openai", "org", "keys", "list"}) {
						// This route requires one of two selectors. Use the ID so the fixture only receives the key list request.
						args = append(args, "--project-id", "parent_synthetic")
					}
					for _, flag := range requestflag.GetMissingRequiredFlags(command, nil) {
						args = append(args, "--"+flag.Names()[0], "parent_synthetic")
					}
					pageLimit := slices.ContainsFunc(command.Flags, func(flag cli.Flag) bool {
						switch size := flag.(type) {
						case *requestflag.Flag[int64]:
							return size.QueryPath == "limit"
						case *requestflag.Flag[*int64]:
							return size.QueryPath == "limit"
						}
						return false
					})
					if direct {
						args = append(args, "--pager")
					}
					t.Parallel()
					observerSlots <- struct{}{}
					t.Cleanup(func() { <-observerSlots })
					if slices.Equal(path, []string{"openai", "profile"}) && name == "list" {
						screen := testListPresentation(t, args, "print-return", 0, 0, false)
						require.Contains(t, screen, "No saved profiles.")
						return
					}
					if slices.Equal(path, []string{"openai", "images", "history"}) && name == "list" {
						// Image history reads private local records, including with --pager.
						screen := testListPresentation(t, args, "print-return", 0, 0, false)
						require.Contains(t, screen, "No saved image history for this project.")
						return
					}
					testListPresentation(t, args, "discover", 0, 1, pageLimit)
				})
			}
		}
	}
	walk(commands.Command, []string{"openai"})
	require.Positive(t, count, "the configured tree must include list commands")
}

func TestMainBatchWatchRetainsTerminalStream(t *testing.T) {
	base := []string{"openai", "batches", "list"}
	t.Run("watch", func(t *testing.T) {
		testListPresentation(t, append(slices.Clone(base), "--watch", "--watch-count", "2", "--poll-interval", "1ms"), "watch", 0, 2, false)
	})
	t.Run("watch-only option", func(t *testing.T) {
		testListPresentation(t, append(slices.Clone(base), "--watch-count", "1"), "watch-without-flag", 1, 0, false)
	})
}

func TestMainTerminalListPrintsEveryPageAndReturns(t *testing.T) {
	for _, resource := range []string{"webhooks", "skills"} {
		t.Run(resource, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				page := calls.Add(1)
				if page > 2 {
					t.Error("list fetched past the last page")
					http.Error(w, "unexpected page", http.StatusBadRequest)
					return
				}
				expectedCursor := ""
				if page == 2 {
					expectedCursor = "item_015"
				}
				if got := r.URL.Query().Get("after"); got != expectedCursor {
					t.Errorf("cursor = %q, want %q", got, expectedCursor)
				}
				if r.URL.Query().Has("limit") {
					t.Errorf("printed list added a page limit: %s", r.URL)
				}
				var rows []string
				for i := 1; i <= 15; i++ {
					id := (int(page)-1)*15 + i
					if resource == "webhooks" {
						rows = append(rows, fmt.Sprintf(`{"object":"webhook_endpoint","id":"item_%03d","name":"hook","event_types":["batch.failed"]}`, id))
					} else {
						rows = append(rows, fmt.Sprintf(`{"object":"skill","id":"item_%03d","name":"skill","default_version":"1","latest_version":"2"}`, id))
					}
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"object":"list","data":[%s],"has_more":%t}`, strings.Join(rows, ","), page == 1)
			}))
			defer server.Close()
			screen := runResourceListObserver(t, map[string]any{
				"endpoint": server.URL, "home": t.TempDir(), "args": []string{"openai", resource, "list", "--browse=false"},
				"mode": "complete", "action": "print-return", "expected": 0,
			})
			require.EqualValues(t, 2, calls.Load())
			require.Contains(t, screen, "NAME")
			for id := 1; id <= 30; id++ {
				require.Equal(t, 1, strings.Count(screen, fmt.Sprintf("item_%03d", id)))
			}
			require.Greater(t, strings.Index(screen, "NEXT_COMMAND"), strings.Index(screen, "item_030"))
		})
	}
}

func TestMainListReturningMutationDoesNotBrowse(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/organization/certificates/activate" || r.URL.RawQuery != "" {
			t.Errorf("unexpected activation request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		// More records than fit in this pane must still print to completion.
		rows := []string{`{"id":"cert_one"}`, `{"id":"cert_two"}`, `{"id":"cert_three"}`}
		fmt.Fprintf(w, `{"object":"list","data":[%s],"has_more":false}`, strings.Join(rows, ","))
	}))
	t.Cleanup(server.Close)
	out := runResourceListObserver(t, map[string]any{
		"endpoint": server.URL, "home": t.TempDir(), "height": 3, "mode": "complete", "action": "print-return",
		"args": []string{"openai", "admin", "certificates", "activate", "--certificate-id", "cert_one"},
	})
	require.EqualValues(t, 1, calls.Load())
	require.Contains(t, out, "cert_three")
}

func TestMainModelsPrintsOneHintAfterAllRows(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		var rows []string
		for i := 1; i <= 205; i++ {
			rows = append(rows, fmt.Sprintf(`{"object":"model","id":"model_%03d","owned_by":"team","created":1}`, i))
		}
		fmt.Fprintf(w, `{"object":"list","data":[%s]}`, strings.Join(rows, ","))
	}))
	defer server.Close()
	output := runResourceListObserver(t, map[string]any{
		"endpoint": server.URL, "home": t.TempDir(), "args": []string{"openai", "models", "list", "--browse=false"},
		"mode": "complete", "action": "print-return", "expected": 0,
	})
	require.EqualValues(t, 1, calls.Load())
	require.Equal(t, 1, strings.Count(output, "Details: --format json"))
	require.NotContains(t, output, "Showing 5 of 205")
	require.Greater(t, strings.Index(output, "Details: --format json"), strings.Index(output, "model_205"))
	require.Contains(t, output, "model_205")
}

func TestMainListPagerSummarizesEncodedMedia(t *testing.T) {
	const records = `[
		{"id":"ig_sample","type":"image_generation_call","status":"completed","result":"AQID"},
		{"id":"other_sample","type":"future_item","status":"completed","result":"BQQD"}
	]`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"object":"list","has_more":false,"data":`+records+`}`)
	}))
	defer server.Close()

	for _, route := range [][]string{
		{"openai", "responses", "input-items", "list", "--response-id", "resp_sample"},
		{"openai", "beta:responses:input-items", "list", "--response-id", "resp_sample"},
		{"openai", "conversations", "items", "list", "--conversation-id", "conv_sample"},
	} {
		t.Run(strings.Join(route[1:len(route)-2], " "), func(t *testing.T) {
			for _, screen := range []struct {
				width int
				field string
			}{{110, "RESULT"}, {30, "Result:"}} {
				runResourceListObserver(t, map[string]any{
					"args": route, "home": t.TempDir(), "endpoint": server.URL,
					"mode": "complete", "action": "inspect", "expected": 0, "width": screen.width,
					"markers": []string{screen.field, "4 base64 characters", "BQQD"}, "omit": []string{"AQID"},
				})
			}
			result := runMainDispatchWithEnv(t, "", []string{"OPENAI_BASE_URL=" + server.URL + "/v1", "OPENAI_API_KEY=synthetic"},
				append(slices.Clone(route), "--format", "json")...)
			require.Equal(t, 0, result.code, result.stderr)
			require.JSONEq(t, records, result.stdout)
		})
	}
}

// Discovery supplies parent_synthetic for each required path argument.
// Every registered API list must also exercise its real response schema.
var listDiscoveryPaths = func() map[string]bool {
	paths := make(map[string]bool, len(listSchemaCases))
	param := regexp.MustCompile(`\{[^}]+\}`)
	for _, tc := range listSchemaCases {
		path, _, _ := strings.Cut(tc.path, "?")
		paths["/v1"+param.ReplaceAllString(path, "parent_synthetic")] = true
	}
	return paths
}()

// Give the terminal observer a predictable ID and one distinctive heading.
func listTableFixture(path, id string) (record, heading string) {
	switch path {
	case "/v1/files":
		return fmt.Sprintf(`{"id":%q,"object":"file","filename":"fixture","bytes":1,"status":"processed","purpose":"batch"}`, id), "FILENAME"
	case "/v1/batches":
		return fmt.Sprintf(`{"id":%q,"object":"batch","status":"completed"}`, id), "STATUS"
	case "/v1/organization/projects":
		return fmt.Sprintf(`{"id":%q,"object":"organization.project","name":"Fixture","status":"active"}`, id), "STATUS"
	case "/v1/models":
		return fmt.Sprintf(`{"id":%q,"object":"model","owned_by":"Fixture","created":1}`, id), "OWNER"
	case "/v1/organization/webhook_endpoints":
		return fmt.Sprintf(`{"id":%q,"object":"webhook_endpoint","name":"Fixture","event_types":["safety.warning_issued"],"url":"https://example.invalid/receiver","signing_secret_hint":null,"updated_at":null,"created_at":1700000000}`, id), "EVENTS"
	case "/v1/webhook_endpoints":
		return fmt.Sprintf(`{"id":%q,"object":"webhook_endpoint","name":"Fixture","event_types":["batch.failed"]}`, id), "EVENTS"
	case "/v1/skills":
		return fmt.Sprintf(`{"id":%q,"object":"skill","name":"Fixture","default_version":"1","latest_version":"2"}`, id), "LATEST VERSION"
	case "/v1/organization/projects/parent_synthetic/groups":
		return fmt.Sprintf(`{"group_id":%q,"group_name":"Fixture","group_type":"test","project_id":"parent_synthetic"}`, id), "GROUP ID"
	case "/v1/organization/admin_api_keys":
		return fmt.Sprintf(`{"id":%q,"object":"organization.admin_api_key","name":"Fixture"}`, id), "ADMIN KEY ID"
	}
	switch {
	case strings.HasSuffix(path, "/health/alert_rules"):
		return fmt.Sprintf(`{"id":%q,"object":"health.alert_rule","name":"Fixture","enabled":false,"version":1,"condition":{"type":"prompt_cache_hit_rate","threshold":0.5},"filters":{},"notifications":{"webhook":{"enabled":true},"email":{"enabled":false}}}`, id), "ENABLED"
	case strings.HasSuffix(path, "/roles"):
		return fmt.Sprintf(roleCatalogFixture, id, "Fixture"), "PERMISSIONS"
	case strings.HasSuffix(path, "/api_keys"):
		key := projectKeyFixture(id, "Build key", "user", "Avery")
		return strings.TrimSuffix(key, "}") + `,"status":"active","deleted_at":null,"spend_limit":null}`, "KEY STATUS"
	case strings.HasSuffix(path, "/service_accounts"):
		return fmt.Sprintf(`{"id":%q,"object":"organization.project.service_account","name":"Fixture","role":"member"}`, id), "ACCOUNT ID"
	default:
		return fmt.Sprintf(`{"id":%q,"future":"value"}`, id), "FUTURE"
	}
}

func testListPresentation(t *testing.T, args []string, action string, status, requests int, pageLimit bool) string {
	t.Helper()
	var calls atomic.Int32
	var heading atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_state" {
			fmt.Fprintf(w, `{"requests":%d}`, calls.Load())
			return
		}
		call := calls.Add(1)
		if r.Method != http.MethodGet {
			t.Errorf("list attempted %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected method", http.StatusMethodNotAllowed)
			return
		}
		if action == "discover" && !listDiscoveryPaths[r.URL.Path] {
			t.Errorf("add a list schema case for %s", r.URL.Path)
		}
		if action == "discover" && r.URL.Path != "/v1/models" {
			query := r.URL.Query()
			if query.Has("limit") != pageLimit || pageLimit && query.Get("limit") != "6" {
				t.Errorf("8-line list GET %s: limit=%q, declared HTTP page limit=%t", r.URL.Path, query["limit"], pageLimit)
			}
		}
		if action == "discover" && call > 1 {
			http.Error(w, "fetched past the initial page before input", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/organization/webhook_event_types" {
			heading.Store("CATEGORY")
			io.WriteString(w, `{"object":"list","data":["safety.warning_issued","safety.future_one","safety.future_two","safety.future_three","safety.future_four","safety.future_five","safety.future_six"]}`)
		} else if r.URL.Path == "/v1/webhook_event_types" {
			heading.Store("CATEGORY")
			io.WriteString(w, `{"object":"list","data":["batch.failed","batch.completed","response.completed","response.failed","response.incomplete","batch.cancelled","batch.expired","response.cancelled"]}`)
		} else if action == "discover" {
			var records []string
			for n := 1; n <= 6; n++ {
				record, header := listTableFixture(r.URL.Path, fmt.Sprintf("item_synthetic_%d", n))
				// Only one row receives new metadata. It must not change the whole page to labels.
				if n == 2 {
					record = strings.TrimSuffix(record, "}") + `,"extra_flag":true}`
				}
				heading.Store(header)
				records = append(records, record)
			}
			fmt.Fprintf(w, `{"object":"page","data":[%s],"has_more":true,"next":"cursor_synthetic","last_id":"item_synthetic_6"}`, strings.Join(records, ","))
		} else {
			io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
		}
	}))
	t.Cleanup(server.Close)
	copyID := ""
	if action == "discover" && !strings.Contains(strings.Join(args, " "), "event-types") {
		copyID = "item_synthetic_2"
	}
	screen := runResourceListObserver(t, map[string]any{
		"endpoint": server.URL, "home": t.TempDir(), "args": args, "copyID": copyID,
		"mode": "empty", "action": action, "expected": status, "height": 8, "requirePaused": action == "discover",
	})
	if action == "discover" {
		header, _ := heading.Load().(string)
		require.NotEmpty(t, header)
		require.Contains(t, screen, header, "expected table heading")
		if slices.Contains(args, "--pager") {
			require.Contains(t, screen, "i: inline")
		} else {
			require.Contains(t, screen, "Space: browse")
		}
		if command := strings.Join(args, " "); strings.Contains(command, "event-types") && strings.Contains(command, "admin") {
			require.Contains(t, screen, "safety.warning_issued")
		} else if strings.Contains(command, "event-types") {
			require.Contains(t, screen, "batch.failed")
			require.Contains(t, screen, "response.completed")
		} else {
			require.Contains(t, screen, "item_synthetic")
		}
	}
	require.Equal(t, int32(requests), calls.Load(), "GET requests for %v", args)
	return screen
}

// When every record gets new metadata, a full scalar table can outgrow the
// terminal even though the compact user table still fits.
func TestMainSparseListWidthFallback(t *testing.T) {
	const page = `{"object":"list","data":[
		{"object":"organization.user","id":"user_abc","added_at":1711471533,"created":1701111000,"is_service_account":true,"name":null,"email":null,"role":null,"extra_flag":true},
		{"object":"organization.user","id":"user_xyz","added_at":1711471534,"created":1701111001,"is_service_account":false,"name":null,"email":null,"role":null,"extra_flag":false}
	],"has_more":false}`
	for _, width := range []int{80, 120} {
		for _, flag := range []string{"", "--pager", "--browse=false"} {
			t.Run(fmt.Sprintf("%d/%s", width, flag), func(t *testing.T) {
				server, requests := globalFlagsServer(t, page)
				args := []string{"openai", "admin", "users", "list"}
				if flag != "" {
					args = append(args, flag)
				}
				action := "discover"
				if flag == "--browse=false" {
					action = "print-return"
				}
				screen := runResourceListObserver(t, map[string]any{
					"endpoint": server.URL, "home": t.TempDir(), "args": args, "mode": "populated",
					"action": action, "expected": 0, "width": width, "height": 30,
				})
				require.Regexp(t, `ID +NAME +EMAIL +ROLE`, screen)
				require.Contains(t, screen, "user_abc")
				require.Contains(t, screen, "user_xyz")
				require.NotContains(t, screen, "Object:")
				require.Equal(t, "/v1/organization/users", globalFlagsOneRequest(t, requests).path)
			})
		}
	}
}
