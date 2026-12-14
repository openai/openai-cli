package schema

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/stretchr/testify/require"
)

func TestDestinationPreflight(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "private-name")
	require.NoError(t, os.WriteFile(existing, []byte("original"), 0o600))
	for _, path := range []string{"", " ", "-", ".", "..", dir, existing, filepath.Join(dir, "missing", "private-name"), existing + string(os.PathSeparator)} {
		err := withDestination(t.Context(), path, func() ([]byte, error) {
			t.Fatal("generation started with an invalid destination")
			return nil, nil
		})
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-name")
	}
	data, err := os.ReadFile(existing)
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
}

func TestDestinationRejectsDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	target := filepath.Join(dir, "absent")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create a symlink on this filesystem: %v", err)
	}
	err := withDestination(t.Context(), link, func() ([]byte, error) {
		t.Fatal("generation started for a symlink")
		return nil, nil
	})
	require.Error(t, err)
	require.NoFileExists(t, target)
	got, err := os.Readlink(link)
	require.NoError(t, err)
	require.Equal(t, target, got)
}

func TestDestinationPrivateAndComplete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "@literal name.json")
	schema := []byte(" {\n  \"type\": \"object\"\n}\n")
	var probe *os.File
	require.NoError(t, withDestination(t.Context(), path, func() ([]byte, error) {
		require.NoFileExists(t, path)
		files, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Len(t, files, 1)
		if runtime.GOOS != "windows" {
			probe, err = os.Open(filepath.Join(dir, files[0].Name()))
			require.NoError(t, err)
			t.Cleanup(func() { probe.Close() })
		}
		return schema, nil
	}))
	if probe != nil {
		info, err := probe.Stat()
		require.NoError(t, err)
		require.Zero(t, info.Size(), "the file exposed during generation must never receive schema bytes")
	}
	got, err := readSchema(t.Context(), path)
	require.NoError(t, err)
	require.Equal(t, schema, got)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestDestinationRejectsUnavailableLinksBeforeRequest(t *testing.T) {
	dir := t.TempDir()
	err := generateFile(t.Context(), filepath.Join(dir, "schema.json"), func() ([]byte, error) {
		t.Fatal("generation started without hard-link support")
		return nil, nil
	}, func(*os.Root, string, string) error { return errors.New("synthetic-private-filesystem") })
	require.ErrorContains(t, err, "hard links")
	require.NotContains(t, err.Error(), "synthetic-private")
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestAmbiguousProbeFailure(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		dir := t.TempDir()
		var peer string
		err := generateFile(t.Context(), filepath.Join(dir, "schema.json"), func() ([]byte, error) {
			t.Fatal("generation started after a failed publication probe")
			return nil, nil
		}, func(root *os.Root, old, next string) error {
			peer = filepath.Join(dir, next)
			if replaced {
				require.NoError(t, root.WriteFile(next, []byte("other"), 0o600))
			} else {
				require.NoError(t, root.Link(old, next))
			}
			return errors.New("synthetic-private-error")
		})
		require.ErrorContains(t, err, "No request was sent")
		require.NotContains(t, err.Error(), "synthetic-private")
		entries, readErr := os.ReadDir(dir)
		require.NoError(t, readErr)
		if replaced {
			require.ErrorContains(t, err, "cleanup")
			require.Len(t, entries, 1)
			data, readErr := os.ReadFile(peer)
			require.NoError(t, readErr)
			require.Equal(t, "other", string(data))
		} else {
			require.Empty(t, entries)
		}
	}
}

func TestRejectedCandidateAfterLink(t *testing.T) {
	const candidate = `{"type":"object","properties":{"synthetic-private":{"type":"string"}}}`
	encoded, err := json.Marshal(candidate)
	require.NoError(t, err)
	response := completed(strings.Replace(assistantMessage, `" {} "`, string(encoded), 1))
	for _, phase := range []string{"late cancellation", "uncertain link", "verification failure"} {
		t.Run(phase, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, response)
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := filepath.Join(t.TempDir(), "candidate.json")
			link := func(root *os.Root, old, name string) error {
				require.NoError(t, root.Link(old, name))
				if name != filepath.Base(path) {
					return nil // Preflight link.
				}
				switch phase {
				case "late cancellation":
					cancel()
				case "uncertain link":
					return errors.New("synthetic-private-link-error")
				case "verification failure":
					require.NoError(t, root.Link(old, "sibling"))
				}
				return nil
			}
			// Drive the registered action, including the order of rejection,
			// save failure, cancellation and receipt handling after the link.
			root, opts := loopbackConfig(t, server, errors.New("unexpected receipt"))
			var saveErr error
			opts.save = func(ctx context.Context, path string, generate func() ([]byte, error)) error {
				saveErr = generateFile(ctx, path, generate, link)
				return saveErr
			}
			Register(root, opts)
			err := root.Run(ctx, append(generateArgs(path), "--keep-candidate"))
			require.EqualValues(t, 1, calls.Load())
			var outcome *output.DownloadSaveError
			require.ErrorAs(t, err, &outcome)
			var rejection *commands.LocalError
			require.ErrorAs(t, outcome, &rejection)
			require.ErrorContains(t, rejection, "additionalProperties")
			require.ErrorContains(t, outcome, "additionalProperties")
			require.ErrorContains(t, outcome, "local checks")
			require.NotContains(t, outcome.Error(), "synthetic-private")
			if phase == "late cancellation" {
				require.NoError(t, saveErr)
				require.ErrorIs(t, outcome, context.Canceled)
				require.Equal(t, 130, outcome.ExitCode())
				require.ErrorContains(t, outcome, "Candidate saved")
				require.ErrorContains(t, outcome, "schema check")
			} else {
				require.Error(t, saveErr)
				require.ErrorIs(t, err, saveErr)
				if phase == "uncertain link" {
					require.ErrorContains(t, outcome, "Cannot confirm")
				} else {
					require.ErrorContains(t, outcome, "Cannot verify")
				}
				require.ErrorContains(t, outcome, "Inspect the output directory")
				require.NotContains(t, outcome.Error(), "Candidate saved")
			}
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, candidate, string(got))
		})
	}
}

func TestDestinationDetectsLateChanges(t *testing.T) {
	for _, change := range []string{"competing writer", "same-size edit", "extra link", "replacement during cleanup", "uncertain link"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "new.json")
			err := generateFile(t.Context(), path, func() ([]byte, error) { return []byte("{}"), nil },
				func(root *os.Root, old, next string) error {
					if next != filepath.Base(path) {
						return root.Link(old, next)
					}
					if change == "competing writer" {
						require.NoError(t, os.WriteFile(path, []byte("other"), 0o600))
						return root.Link(old, next)
					}
					require.NoError(t, root.Link(old, next))
					switch change {
					case "same-size edit":
						require.NoError(t, os.WriteFile(path, []byte("[]"), 0o600))
					case "extra link":
						require.NoError(t, root.Link(old, "sibling"))
					case "replacement during cleanup":
						require.NoError(t, root.Rename(old, old+".moved"))
						require.NoError(t, root.WriteFile(old, []byte("other"), 0o600))
					case "uncertain link":
						return errors.New("synthetic-private-link-failure")
					}
					return nil
				})
			require.Error(t, err)
			require.NotContains(t, err.Error(), "synthetic-private")
			got, readErr := os.ReadFile(path)
			require.NoError(t, readErr)
			switch change {
			case "competing writer":
				require.Equal(t, "other", string(got))
			case "same-size edit":
				require.ErrorContains(t, err, "Cannot verify")
				require.Equal(t, "[]", string(got))
			case "extra link":
				require.ErrorContains(t, err, "Cannot verify")
				require.Equal(t, "{}", string(got))
				require.FileExists(t, filepath.Join(dir, "sibling"))
			case "replacement during cleanup":
				require.ErrorContains(t, err, "cleanup")
				require.Equal(t, "{}", string(got))
				files, err := os.ReadDir(dir)
				require.NoError(t, err)
				require.Len(t, files, 3)
			case "uncertain link":
				require.ErrorContains(t, err, "Cannot confirm")
				require.Equal(t, "{}", string(got))
			}
		})
	}
}

func TestDestinationPreservesCompetingWriter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private-name")
	err := withDestination(t.Context(), path, func() ([]byte, error) {
		require.NoError(t, os.WriteFile(path, []byte("other"), 0o600))
		return []byte("{}"), nil
	})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private-name")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "other", string(data))
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)
}

func TestDestinationFailureCleanup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.json")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	upstream := errors.New("generation failed")
	require.ErrorIs(t, withDestination(ctx, path, func() ([]byte, error) { return nil, upstream }), upstream)
	require.Error(t, withDestination(ctx, path, func() ([]byte, error) { return make([]byte, maxSchemaBytes+1), nil }))
	require.ErrorIs(t, withDestination(ctx, path, func() ([]byte, error) {
		cancel()
		return []byte("{}"), nil
	}), context.Canceled)
	require.ErrorIs(t, withDestination(ctx, path, nil), context.Canceled)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestDestinationPreservesCompetingLink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "linked.json")
	err := withDestination(t.Context(), path, func() ([]byte, error) {
		files, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Len(t, files, 1)
		if err := os.Link(filepath.Join(dir, files[0].Name()), path); err != nil {
			t.Skipf("cannot link an open stage on this filesystem: %v", err)
		}
		return []byte("{}"), nil
	})
	require.Error(t, err)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Empty(t, data)
}

func TestDestinationRejectsProbeChanges(t *testing.T) {
	for _, change := range []string{"sibling link", "permission drift", "replacement on cancellation"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "new.json")
			sibling := filepath.Join(dir, "sibling")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var original string
			err := withDestination(ctx, path, func() ([]byte, error) {
				files, err := os.ReadDir(dir)
				require.NoError(t, err)
				require.Len(t, files, 1)
				original = filepath.Join(dir, files[0].Name())
				switch change {
				case "sibling link":
					require.NoError(t, os.Link(original, sibling))
				case "permission drift":
					if runtime.GOOS == "windows" {
						t.Skip("Windows uses protected ACLs instead of POSIX permission bits")
					}
					require.NoError(t, os.Chmod(original, 0o644))
				case "replacement on cancellation":
					require.NoError(t, os.Rename(original, sibling))
					require.NoError(t, os.WriteFile(original, []byte("other"), 0o600))
					cancel()
					return nil, ctx.Err()
				}
				return []byte("{}"), nil
			})
			require.Error(t, err)
			require.NoFileExists(t, path)
			if change == "replacement on cancellation" {
				require.ErrorIs(t, err, context.Canceled)
				require.ErrorContains(t, err, "Cleanup failed")
				replacement, err := os.ReadFile(original)
				require.NoError(t, err)
				require.Equal(t, "other", string(replacement))
			}
			if change != "permission drift" {
				data, err := os.ReadFile(sibling)
				require.NoError(t, err)
				require.Empty(t, data)
			}
		})
	}
}

func TestDestinationPreservesReplacements(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows may deny renaming open directories and files")
	}
	for _, change := range []string{"directory", "staging file"} {
		t.Run(change, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "out")
			require.NoError(t, os.Mkdir(dir, 0o700))
			path := filepath.Join(dir, "schema.json")
			var replacement string
			err := withDestination(t.Context(), path, func() ([]byte, error) {
				if change == "directory" {
					require.NoError(t, os.Rename(dir, dir+".moved"))
					require.NoError(t, os.Mkdir(dir, 0o700))
					replacement = filepath.Join(dir, "other")
				} else {
					files, err := os.ReadDir(dir)
					require.NoError(t, err)
					require.Len(t, files, 1)
					replacement = filepath.Join(dir, files[0].Name())
					require.NoError(t, os.Rename(replacement, replacement+".moved"))
				}
				require.NoError(t, os.WriteFile(replacement, []byte("other"), 0o600))
				return []byte("{}"), nil
			})
			require.Error(t, err)
			require.NoFileExists(t, path)
			data, err := os.ReadFile(replacement)
			require.NoError(t, err)
			require.Equal(t, "other", string(data))
			if change == "directory" {
				files, err := os.ReadDir(dir + ".moved")
				require.NoError(t, err)
				require.Empty(t, files)
			}
		})
	}
}

func TestReadSchemaBoundedRegularFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private-name")
	for _, bad := range []string{"", "-", dir, path, os.DevNull} {
		_, err := readSchema(t.Context(), bad)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private-name")
	}
	data := bytes.Repeat([]byte(" "), maxSchemaBytes)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	got, err := readSchema(t.Context(), path)
	require.NoError(t, err)
	require.Equal(t, data, got)
	require.NoError(t, os.WriteFile(path, append(data, ' '), 0o600))
	_, err = readSchema(t.Context(), path)
	require.ErrorContains(t, err, "256 KiB")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = readSchema(ctx, path)
	require.ErrorIs(t, err, context.Canceled)
}
