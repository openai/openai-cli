package cli_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDecisionsImageReplaySnippet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shells and hard-link permissions")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	doc, err := os.ReadFile("../../docs/decisions-playground.md")
	require.NoError(t, err)
	const start = "```sh\npython3 - request.json image.png request-with-image.json <<'PY'\n"
	_, rest, found := strings.Cut(strings.ReplaceAll(string(doc), "\r\n", "\n"), start)
	require.True(t, found, "documented image helper changed")
	body, _, found := strings.Cut(rest, "\n```\n")
	require.True(t, found, "image helper must have a closing fence")
	command := strings.TrimPrefix(start, "```sh\n")
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+nmN0AAAAASUVORK5CYII=")
	require.NoError(t, err)
	const requestSecret = "SYNTHETIC_REQUEST_PRIVATE"
	const imageSecret = "SYNTHETIC_IMAGE_PRIVATE"
	const destinationSecret = "SYNTHETIC_DESTINATION_PRIVATE"
	// A signature and a distinct marker suffice for failures after the signature check.
	markedImage := []byte("\x89PNG\r\n\x1a\n" + imageSecret)
	const literal = "data:image/png;base64,..."
	const escaped = `data:image\/png;base64,...`
	const imagePart = `{"type":"input_image","image_url":"` + literal + `"}`
	const request = `{"model":"synthetic","input":[{"role":"user","content":[{"type":"input_text","text":"@literal"},` + imagePart + `]}],"questions":[{"type":"predicate","name":"` + requestSecret + `","instructions":"Check."}]}`
	withQuestionImage := func(url string) string {
		return strings.Replace(request, `"Check."`, `[{"type":"input_image","image_url":"`+url+`"}]`, 1)
	}
	withNumber := func(token string) string {
		return strings.Replace(request, `"model":"synthetic"`, `"model":"synthetic","temperature":`+token, 1)
	}

	// Keep the real opener, file and directory cleanup for both staged file faults.
	const partialWrite = `import io
class PartialWrite(io.FileIO):
    def write(self, data):
        super().write(data[:1])
        print("injected write failure", file=sys.stderr)
        raise OSError()
open = PartialWrite
`
	const failedClose = `import io
class FailedClose(io.FileIO):
    def close(self):
        super().close()
        print("injected close failure", file=sys.stderr)
        raise OSError()
open = FailedClose
`
	// Decimal implementations have different exponent ranges. Ask the same interpreter
	// which outcome to require, then exercise InvalidOperation even on wider implementations.
	const extremeExponent = "1e999999999999999999999999999999"
	const acceptedExponent = "Decimal accepted the exponent\n"
	const decimalRange = `from decimal import Decimal, InvalidOperation
try:
    Decimal("` + extremeExponent + `")
except InvalidOperation:
    pass
else:
    print("Decimal accepted the exponent", flush=True)
`
	const failedDecimal = `import decimal
def reject_number(token):
    print("injected InvalidOperation", file=sys.stderr)
    raise decimal.InvalidOperation()
decimal.Decimal = reject_number
`
	const invalidJSON = "Check the request for invalid JSON, duplicate keys or unsupported numbers."
	const invalidPlaceholder = "Expected one literal PNG placeholder in the request input."
	const unsupportedQuestion = "This helper cannot fill image placeholders in question instructions."
	const writeError = "Could not write the temporary request file."
	cases := []struct {
		name, request string
		image         []byte
		existing      bool
		prelude       string
		wantError     string
	}{
		{name: "success", request: request},
		{name: "restrictive umask", request: request, prelude: "import os\nos.umask(0o200)\n"},
		{name: "precise number", request: withNumber("0.12345678901234567890123")},
		{name: "format preservation", request: "\r\n " + strings.Replace(request, "@literal", "café \\u2603", 1) + "\r\n"},
		{name: "complete question image", request: withQuestionImage("data:image/png;base64,AAAA")},
		{name: "escaped question placeholder", request: withQuestionImage(escaped), wantError: unsupportedQuestion},
		{name: "other question format", request: withQuestionImage("data:image/jpeg;base64,..."), wantError: unsupportedQuestion},
		{name: "question only", request: strings.Replace(withQuestionImage(literal), literal, "data:image/png;base64,AAAA", 1), wantError: unsupportedQuestion},
		{name: "escaped placeholder", request: strings.Replace(request, literal, escaped, 1), wantError: invalidPlaceholder},
		{name: "other literal placeholder", request: strings.Replace(request, "@literal", literal, 1), wantError: invalidPlaceholder},
		{
			name:      "wrong literal location",
			request:   strings.Replace(strings.Replace(request, literal, escaped, 1), "@literal", literal, 1),
			wantError: "Could not safely replace the PNG placeholder.",
		},
		{
			name:      "nested escaped duplicate with valid last value",
			request:   strings.Replace(request, `"type":"input_image"`, `"type":"other","\u0074ype":"input_image"`, 1),
			wantError: invalidJSON,
		},
		{name: "existing destination", request: request, existing: true},
		{name: "partial write", request: request, image: markedImage, prelude: partialWrite, wantError: "injected write failure\n" + writeError},
		{name: "close failure", request: request, image: markedImage, prelude: failedClose, wantError: "injected close failure\n" + writeError},
		{name: "invalid PNG", request: request, image: []byte(imageSecret), wantError: "Use the original PNG file from the Playground."},
		{name: "missing placeholder", request: strings.Replace(request, literal, "data:image/png;base64,AAAA", 1), wantError: invalidPlaceholder},
		{name: "multiple placeholders", request: strings.Replace(request, imagePart, imagePart+","+imagePart, 1), wantError: invalidPlaceholder},
		{name: "malformed request", request: strings.TrimSuffix(request, "}"), wantError: invalidJSON},
		{name: "duplicate model", request: strings.Replace(request, `"model":`, `"model":"other","model":`, 1), wantError: invalidJSON},
		{name: "non-finite value", request: withNumber("NaN"), wantError: invalidJSON},
		{name: "extreme exponent", request: withNumber(extremeExponent), prelude: decimalRange, wantError: invalidJSON},
		{name: "decimal failure", request: withNumber(extremeExponent), prelude: failedDecimal, wantError: "injected InvalidOperation\n" + invalidJSON},
	}
	for _, shellName := range []string{"bash", "zsh"} {
		t.Run(shellName, func(t *testing.T) {
			shell, err := exec.LookPath(shellName)
			if err != nil {
				t.Skip(shellName + " is unavailable")
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					dir := filepath.Join(t.TempDir(), "working directory")
					require.NoError(t, os.Mkdir(dir, 0700))
					input := filepath.Join(dir, "request.json")
					image := filepath.Join(dir, "image.png")
					output := filepath.Join(dir, "request-with-image.json")
					imageData := tc.image
					if imageData == nil {
						imageData = png
					}
					require.NoError(t, os.WriteFile(input, []byte(tc.request), 0600))
					require.NoError(t, os.WriteFile(image, imageData, 0600))
					if tc.existing {
						require.NoError(t, os.WriteFile(output, []byte(destinationSecret), 0600))
					}
					home := t.TempDir()
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					defer cancel()
					cmd := exec.CommandContext(ctx, shell, "-c", command+tc.prelude+body+"\n")
					cmd.Dir = dir
					cmd.Env = []string{"HOME=" + home, "TMPDIR=" + home, "PATH=" + filepath.Dir(python) + ":/usr/bin:/bin"}
					diagnostic, runErr := cmd.CombinedOutput()
					require.NoError(t, ctx.Err(), "helper timed out")
					encoded := base64.StdEncoding.EncodeToString(imageData)
					for _, secret := range []string{requestSecret, imageSecret, destinationSecret, string(imageData), encoded} {
						require.False(t, strings.Contains(string(diagnostic), secret), "helper printed private data")
					}
					success := tc.wantError == "" && !tc.existing
					if tc.prelude == decimalRange && strings.HasPrefix(string(diagnostic), acceptedExponent) {
						success = true
						require.Equal(t, acceptedExponent, string(diagnostic))
					} else if success {
						require.Zero(t, len(diagnostic), "unexpected helper output on success")
					}
					if success {
						require.NoError(t, runErr)
						got, err := os.ReadFile(output)
						require.NoError(t, err)
						want := strings.Replace(tc.request, literal, "data:image/png;base64,"+encoded, 1)
						if tc.prelude == decimalRange {
							// JSONEq converts numbers to float64, which cannot hold this exponent.
							require.True(t, json.Valid(got))
						} else {
							require.JSONEq(t, want, string(got))
						}
						require.Equal(t, want, string(got), "only the placeholder bytes should change")
						info, err := os.Stat(output)
						require.NoError(t, err)
						require.Equal(t, os.FileMode(0600), info.Mode().Perm())
					} else {
						var exit *exec.ExitError
						require.ErrorAs(t, runErr, &exit)
						require.Equal(t, 1, exit.ExitCode())
						if tc.wantError != "" {
							require.Equal(t, tc.wantError, strings.TrimSpace(string(diagnostic)))
						}
						if tc.existing {
							// The success PNG's IHDR marker also survives Python's escaped bytes representation.
							require.False(t, strings.Contains(string(diagnostic), "IHDR"), "helper printed PNG data")
							// Match the conflict and destination together without relying on localized OS text.
							require.Regexp(t, `(?m)^FileExistsError: .*['"]request-with-image\.json['"]`, string(diagnostic))
							got, err := os.ReadFile(output)
							require.NoError(t, err)
							require.Equal(t, destinationSecret, string(got))
						} else {
							_, err := os.Lstat(output)
							require.True(t, os.IsNotExist(err), "unexpected output: %v", err)
						}
					}
					gotInput, err := os.ReadFile(input)
					require.NoError(t, err)
					require.Equal(t, tc.request, string(gotInput))
					gotImage, err := os.ReadFile(image)
					require.NoError(t, err)
					require.Equal(t, imageData, gotImage)
					entries, err := os.ReadDir(dir)
					require.NoError(t, err)
					names := make([]string, 0, len(entries))
					for _, entry := range entries {
						names = append(names, entry.Name())
					}
					wantNames := []string{"request.json", "image.png"}
					if success || tc.existing {
						wantNames = append(wantNames, "request-with-image.json")
					}
					require.ElementsMatch(t, wantNames, names)
				})
			}
		})
	}
}
