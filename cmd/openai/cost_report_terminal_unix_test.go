//go:build !windows

package main

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainCostReportCSVTerminalControlsKeepRedirectedBytes(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for Unix cost-report PTY checks")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for Unix cost-report PTY checks")
	}
	const project = "=project\x1b]0;synthetic-title\x07\u009b31m\trow\nnext\rreturn"
	const currency = "+usd\x1b[31m\x07\u009dtitle\tcolumn\nrow\rreturn"
	const amount = "9007199254740993.000000000000000001"
	const terminalProject = `'=project\u001b]0;synthetic-title\u0007\u009b31m\trow\nnext\rreturn`
	const terminalCurrency = `'+usd\u001b[31m\u0007\u009dtitle\tcolumn\nrow\rreturn`
	projectJSON, err := json.Marshal(project)
	require.NoError(t, err)
	currencyJSON, err := json.Marshal(currency)
	require.NoError(t, err)
	response := costReportPage(`{"object":"organization.costs.result","project_id":`+string(projectJSON)+
		`,"amount":{"value":`+amount+`,"currency":`+string(currencyJSON)+`}}`, "", false)
	server, requests := costReportServer(t, func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, response); err != nil {
			t.Errorf("write synthetic terminal Costs response: %v", err)
		}
	})
	args := costReportArgs("--export", "csv")
	wantRedirected := "project_id,currency,amount\n\"'" + project + "\",\"'" + currency + "\"," + amount + "\n"
	for _, tc := range []struct {
		name, term, noColor string
	}{
		{"xterm", "xterm-256color", ""},
		{"NO_COLOR", "xterm-256color", "1"},
		{"TERM dumb", "dumb", ""},
		{"TERM dumb and NO_COLOR", "dumb", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			environment := map[string]string{
				"OPENAI_ADMIN_KEY": "synthetic-cost-report-admin",
				"TERM":             tc.term, "NO_COLOR": tc.noColor, "FORCE_COLOR": "0",
			}
			before := requests.Load()
			// The existing helper gives stdout and stderr separate raw PTYs.
			terminal := runFilesReceiptPTY(t, python, bash, work, server.URL, args, environment)
			require.Zero(t, terminal.code, "%+v", terminal)
			require.Empty(t, terminal.stderr)
			rows, err := csv.NewReader(strings.NewReader(terminal.stdout)).ReadAll()
			require.NoError(t, err)
			require.Equal(t, [][]string{
				{"project_id", "currency", "amount"},
				{terminalProject, terminalCurrency, amount},
			}, rows, "terminal escaping must retain formula protection and the exact decimal amount")
			require.Equal(t, 2, strings.Count(terminal.stdout, "\n"), "API fields must not introduce terminal rows")
			for _, character := range terminal.stdout {
				if character < 0x20 && character != '\n' || character == 0x7f || character >= 0x80 && character <= 0x9f {
					t.Fatalf("terminal CSV contains an active control character: %U", character)
				}
			}
			require.Equal(t, before+1, requests.Load())

			// The same values keep their original bytes when stdout is a pipe.
			pipeEnv := append(costReportEnv(server), "TERM="+tc.term, "NO_COLOR="+tc.noColor)
			pipe := runMainDispatchWithEnv(t, "bash", pipeEnv, args...)
			require.Zero(t, pipe.code, "%+v", pipe)
			require.Empty(t, pipe.stderr)
			require.Equal(t, wantRedirected, pipe.stdout)
			require.Equal(t, before+2, requests.Load())

			// Bash keeps stderr on a PTY while redirecting only CSV stdout to a file.
			file := runFilesReceiptPTYCommand(t, python, bash, work, server.URL,
				"openai costs report --from 2026-10-01 --to 2026-10-08 --export csv > report.csv", nil, environment)
			require.Zero(t, file.code, "%+v", file)
			require.Empty(t, file.stdout)
			require.Empty(t, file.stderr)
			data, err := os.ReadFile(filepath.Join(work, "report.csv"))
			require.NoError(t, err)
			require.Equal(t, wantRedirected, string(data))
			require.Equal(t, before+3, requests.Load())
		})
	}
}

func TestMainCostReportLineItemCSVTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for Unix cost-report PTY checks")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for Unix cost-report PTY checks")
	}
	server, _ := costReportServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, costReportPage(`{"object":"organization.costs.result","line_item":"=Input,\nusage","amount":{"value":0.125,"currency":"usd"}}`, "", false))
	})
	args := costReportArgs("--group-by", "line-item", "--export", "csv")
	tty := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, args, map[string]string{
		"OPENAI_ADMIN_KEY": "synthetic-cost-report-admin", "TERM": "xterm-256color",
	})
	require.Zero(t, tty.code, "%+v", tty)
	require.Empty(t, tty.stderr)
	rows, err := csv.NewReader(strings.NewReader(tty.stdout)).ReadAll()
	require.NoError(t, err)
	require.Equal(t, [][]string{{"line_item", "currency", "amount"}, {`'=Input,\nusage`, "usd", "0.125"}}, rows)
	pipe := runMainDispatchWithEnv(t, "bash", costReportEnv(server), args...)
	require.Zero(t, pipe.code, "%+v", pipe)
	require.Empty(t, pipe.stderr)
	rows, err = csv.NewReader(strings.NewReader(pipe.stdout)).ReadAll()
	require.NoError(t, err)
	require.Equal(t, [][]string{{"line_item", "currency", "amount"}, {"'=Input,\nusage", "usd", "0.125"}}, rows)
}

func TestMainCostReportJSONTerminalPreservesRedirectedBytes(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for Unix cost-report PTY checks")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for Unix cost-report PTY checks")
	}

	const amount = "9007199254740993.000000000000000001"
	const entry = `{"object":"organization.costs.result","project_id":"project\u200e-\\u200e-東京","amount":{"currency":"unit\u0085","value":` + amount + `}}`
	server, _ := costReportServer(t, func(w http.ResponseWriter, r *http.Request) {
		result := ""
		if r.URL.Query().Get("start_time") == costReportStart {
			result = entry
		}
		_, _ = io.WriteString(w, costReportPage(result, "", false))
	})

	const period = `"from":"2026-10-01","to":"2026-10-08","timezone":"UTC","start_time":1790812800,"end_time":1791417600`
	const previous = `"comparison_period":{"from":"2026-09-24","to":"2026-10-01","timezone":"UTC","start_time":1790208000,"end_time":1790812800},`
	const row = `"group_by":"project","rows":[{"project_id":"project` + "\u200e" + `-\\u200e-東京","currency":"unit` + "\u0085" + `","amount":"` + amount + `"`
	for _, tc := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"ordinary", nil, "{" + period + "," + row + "}]}\n"},
		{"comparison", []string{"--compare", "previous"}, "{" + period + "," + previous + row + `,"comparison_amount":"0","change":"` + amount + "\"}]}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(costReportArgs("--format", "json"), tc.flags...)
			pipe := runMainDispatchWithEnv(t, "bash", costReportEnv(server), args...)
			require.Zero(t, pipe.code, "%+v", pipe)
			require.Empty(t, pipe.stderr)
			require.Equal(t, tc.want, pipe.stdout)

			tty := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, args, map[string]string{
				"OPENAI_ADMIN_KEY": "synthetic-cost-report-admin", "TERM": "dumb", "NO_COLOR": "1",
			})
			require.Zero(t, tty.code, "%+v", tty)
			require.Empty(t, tty.stderr)
			wantTTY := strings.NewReplacer("\u200e", `\u200e`, "\u0085", `\u0085`).Replace(tc.want)
			require.Equal(t, wantTTY, tty.stdout)
			require.JSONEq(t, tc.want, tty.stdout)
		})
	}
}
