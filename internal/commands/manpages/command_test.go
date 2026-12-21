package manpages_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	appconfig "github.com/openai/openai-cli/internal/app"
	localcommands "github.com/openai/openai-cli/internal/commands"
	manpagecmd "github.com/openai/openai-cli/internal/commands/manpages"
	"github.com/urfave/cli/v3"
)

func manpageTestCommand(t *testing.T, dir string) (*cli.Command, *cli.Command) {
	t.Helper()
	flag := &cli.StringFlag{Name: "filter", Usage: "Filter documented items"}
	leaf := &cli.Command{Name: "list", Aliases: []string{"ls"}, Usage: "List documented items", Flags: []cli.Flag{flag}}
	group := &cli.Command{Name: "resources", Commands: []*cli.Command{leaf}}
	hidden := &cli.Command{Name: "internal", Hidden: true, Commands: []*cli.Command{{Name: "secret"}}}
	manpages := &cli.Command{
		Name: "@manpages", Hidden: true, HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "output", Value: dir},
			&cli.BoolFlag{Name: "text", Aliases: []string{"z"}, Value: true},
			&cli.BoolFlag{Name: "gzip", Aliases: []string{"z"}, Value: true},
		},
		Action: func(context.Context, *cli.Command) error {
			return errors.New("the generated action must not run")
		},
	}
	root := &cli.Command{
		Name: "openai", HideHelpCommand: true,
		Flags:    []cli.Flag{&cli.BoolFlag{Name: "quiet", Value: true}},
		Commands: []*cli.Command{group, hidden, manpages},
	}
	manpagecmd.Configure(root, func(command *cli.Command, message string) error {
		return appconfig.ReportSaveReceipt(command, os.Stderr, message, nil)
	})
	return root, manpages
}

func TestManpageCommandsPreserveRuntimeTree(t *testing.T) {
	dir := t.TempDir()
	root, manpages := manpageTestCommand(t, dir)
	original := slices.Clone(root.Commands)
	group := original[0]
	leaf := group.Commands[0]
	flag := leaf.Flags[0]
	assertTree := func() {
		t.Helper()
		if !slices.Equal(root.Commands, original) || group.Commands[0] != leaf || leaf.Name != "list" || !slices.Equal(leaf.Aliases, []string{"ls"}) || leaf.Flags[0] != flag {
			t.Fatal("documentation generation changed the runtime command tree")
		}
	}
	if err := root.Run(context.Background(), []string{"openai", "@manpages"}); err != nil {
		t.Fatal(err)
	}
	assertTree()
	text, err := os.ReadFile(filepath.Join(dir, "man1", "openai.1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".SH resources list, resources ls", "List documented items", "Filter documented items"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("manpage lost %q", want)
		}
	}
	if strings.Contains(string(text), "internal") || strings.Contains(string(text), "secret") {
		t.Error("hidden subtree exposed")
	}
	gzipped, err := os.ReadFile(filepath.Join(dir, "man1", "openai.1.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gzipped, manpageTestGzip(t, text)) {
		t.Fatal("gzip output changed from a single write with default gzip headers")
	}
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := manpages.Set("output", blocked); err != nil {
		t.Fatal(err)
	}
	if err := manpages.Action(context.Background(), manpages); err == nil {
		t.Fatal("directory failure returned success")
	}
	assertTree()
	if err := manpages.Set("output", dir); err != nil {
		t.Fatal(err)
	}
	if err := manpages.Action(context.Background(), manpages); err != nil {
		t.Fatal(err)
	}
	assertTree()
	for name, want := range map[string][]byte{"openai.1": text, "openai.1.gz": gzipped} {
		got, err := os.ReadFile(filepath.Join(dir, "man1", name))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("repeated %s changed: %v", name, err)
		}
	}
}

func TestManpageCommandsDisabledFormats(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(map[bool]string{false: "directory created", true: "directory failure"}[blocked], func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "output")
			if blocked {
				if err := os.WriteFile(dir, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			root, _ := manpageTestCommand(t, dir)
			err := root.Run(context.Background(), []string{"openai", "@manpages", "--text=false", "--gzip=false"})
			if blocked {
				if err == nil {
					t.Fatal("disabled formats hid directory failure")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			files, err := os.ReadDir(filepath.Join(dir, "man1"))
			if err != nil || len(files) != 0 {
				t.Fatalf("disabled formats must create an empty directory: files=%v, err=%v", files, err)
			}
		})
	}
}

func TestManpageCommandsKeepTextAfterGzipCreateFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "man1", "openai.1.gz"), 0755); err != nil {
		t.Fatal(err)
	}
	root, manpages := manpageTestCommand(t, dir)
	failure := root.Run(context.Background(), []string{"openai", "@manpages"})
	if failure == nil {
		t.Fatal("gzip create failure returned success")
	}
	var cause *os.PathError
	if !errors.As(failure, &cause) || cause.Op != "open" {
		t.Fatalf("create failure lost its path cause: %v", failure)
	}
	message := manpageErrorMessage(t, root, failure)
	if !strings.Contains(message, "--output") || !strings.Contains(message, "Some manpage files may be incomplete") || strings.Contains(message, dir) {
		t.Fatalf("partial manpage recovery lost its operation or privacy: %q", message)
	}
	text, err := os.ReadFile(filepath.Join(dir, "man1", "openai.1"))
	if err != nil || len(text) == 0 {
		t.Fatalf("completed text was not retained: %v", err)
	}
	if err := manpages.Set("gzip", "false"); err != nil {
		t.Fatal(err)
	}
	if err := manpages.Action(context.Background(), manpages); err != nil {
		t.Fatal(err)
	}
	complete, err := os.ReadFile(filepath.Join(dir, "man1", "openai.1"))
	if err != nil || !bytes.Equal(text, complete) {
		t.Fatalf("partial failure did not retain the complete text: %v", err)
	}
}

func TestManpagePreparationAndCreateErrorsNameOutput(t *testing.T) {
	for _, stage := range []string{"folder", "file"} {
		t.Run(stage, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "synthetic-private-output")
			if stage == "folder" {
				if err := os.WriteFile(dir, []byte("keep original"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.MkdirAll(filepath.Join(dir, "man1", "openai.1"), 0755); err != nil {
				t.Fatal(err)
			}
			root, _ := manpageTestCommand(t, dir)
			failure := root.Run(t.Context(), []string{"openai", "@manpages"})
			var local *localcommands.LocalError
			var cause *os.PathError
			if !errors.As(failure, &local) || !errors.As(failure, &cause) || !errors.Is(failure, cause) {
				t.Fatalf("manpage failure lost classification or cause: %v", failure)
			}
			message := manpageErrorMessage(t, root, failure)
			if !strings.Contains(message, "Could not create a manpage file") && stage == "file" ||
				!strings.Contains(message, "Could not create the manpage folder") && stage == "folder" ||
				!strings.Contains(message, "--output") || strings.Contains(message, "incomplete") || strings.Contains(message, "synthetic-private") {
				t.Fatalf("wrong preparation recovery: %q", message)
			}
		})
	}
}

func manpageTestGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := gzip.NewWriter(&output)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

type manpageTestFile struct {
	write            func([]byte) (int, error)
	closeErr         error
	closeCalls       int
	writesAfterClose int
}

func (file *manpageTestFile) Write(data []byte) (int, error) {
	if file.closeCalls != 0 {
		file.writesAfterClose++
	}
	return file.write(data)
}

func (file *manpageTestFile) Close() error {
	file.closeCalls++
	return file.closeErr
}

func TestWriteManpageFileErrorsAndCleanup(t *testing.T) {
	const manpage = "synthetic manpage\n"
	writeErr := errors.New("synthetic write failure")
	closeErr := errors.New("synthetic file-close failure")
	gzipSize := len(manpageTestGzip(t, []byte(manpage)))
	for _, tc := range []struct {
		name       string
		compressed bool
		limit      int
		writeErr   error
		closeErr   error
		wantErr    error
	}{
		{name: "text success", limit: -1},
		{name: "text short write", limit: 2, wantErr: io.ErrShortWrite},
		{name: "text write failure", limit: 2, writeErr: writeErr, wantErr: writeErr},
		{name: "text close failure", limit: -1, closeErr: closeErr},
		{name: "text joined failures", limit: 2, writeErr: writeErr, closeErr: closeErr, wantErr: writeErr},
		{name: "gzip success", compressed: true, limit: -1},
		{name: "gzip close failure", compressed: true, limit: -1, closeErr: closeErr},
		{name: "gzip header failure", compressed: true, limit: 0, writeErr: writeErr, closeErr: closeErr, wantErr: writeErr},
		{name: "gzip finalization failure", compressed: true, limit: 10, writeErr: writeErr, closeErr: closeErr, wantErr: writeErr},
		{name: "gzip footer failure", compressed: true, limit: gzipSize - 8, writeErr: writeErr, closeErr: closeErr, wantErr: writeErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			file := &manpageTestFile{closeErr: tc.closeErr, write: func(data []byte) (int, error) {
				if tc.limit >= 0 && len(data) > tc.limit-output.Len() {
					n, err := output.Write(data[:tc.limit-output.Len()])
					if err != nil {
						return n, err
					}
					return n, tc.writeErr
				}
				return output.Write(data)
			}}
			err := manpagecmd.WriteFileForTest(file, manpage, tc.compressed)
			if tc.wantErr == nil && tc.closeErr == nil && err != nil {
				t.Fatal(err)
			}
			for _, want := range []error{tc.wantErr, tc.closeErr} {
				if want != nil && !errors.Is(err, want) {
					t.Fatalf("error %v lost %v", err, want)
				}
			}
			if err != nil {
				var local *localcommands.LocalError
				if !errors.As(err, &local) || !strings.Contains(local.Message, "--output") || !strings.Contains(local.Message, "Some files may be incomplete") {
					t.Fatalf("write/finalization failure lost recovery: %v", err)
				}
				var diagnostic bytes.Buffer
				if showErr := appconfig.ShowCommandError(manpageJSONErrorCommand(t), err, &diagnostic); showErr != nil {
					t.Fatal(showErr)
				}
				if strings.Contains(diagnostic.String(), "synthetic") {
					t.Fatalf("manpage diagnostic exposed a raw cause: %q", diagnostic.String())
				}
			}
			if file.closeCalls != 1 || file.writesAfterClose != 0 {
				t.Fatalf("file closes=%d, writes after close=%d", file.closeCalls, file.writesAfterClose)
			}
			if tc.limit >= 0 && output.Len() != tc.limit {
				t.Fatalf("failure boundary: wrote %d bytes, want %d", output.Len(), tc.limit)
			}
			if tc.limit < 0 {
				want := []byte(manpage)
				if tc.compressed {
					want = manpageTestGzip(t, want)
				}
				if !bytes.Equal(output.Bytes(), want) {
					t.Fatal("file closed before all content was written")
				}
			}
		})
	}
}

// Exercise the actual application error presenter through its public boundary.
func manpageErrorMessage(t *testing.T, root *cli.Command, failure error) string {
	t.Helper()
	var diagnostic bytes.Buffer
	if err := appconfig.ShowCommandError(root, failure, &diagnostic); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(diagnostic.String())
}

func manpageJSONErrorCommand(t *testing.T) *cli.Command {
	t.Helper()
	root := &cli.Command{
		Name: "openai", Reader: strings.NewReader(""), Writer: io.Discard, ErrWriter: io.Discard,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "format", Value: "auto"},
			&cli.StringFlag{Name: "format-error", Value: "auto"},
			&cli.StringFlag{Name: "transform-error"},
			&cli.StringFlag{Name: "transform"},
			&cli.BoolFlag{Name: "raw-output"},
		},
		Action: func(context.Context, *cli.Command) error { return nil },
	}
	if err := root.Run(t.Context(), []string{"openai", "--format-error", "json"}); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestManpageOutputLinks(t *testing.T) {
	for _, part := range []string{"man", "man1", "openai.1", "openai.1.gz", "hardlink"} {
		t.Run(part, func(t *testing.T) {
			parent, other := t.TempDir(), t.TempDir()
			dir := filepath.Join(parent, "man")
			section := filepath.Join(dir, "man1")
			dest := filepath.Join(section, part)
			target := filepath.Join(other, "original")
			if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			link := os.Symlink
			switch part {
			case "man":
				dest, target = dir, other
			case "man1":
				dest, target = section, other
			case "hardlink":
				link, dest = os.Link, filepath.Join(section, "openai.1")
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				t.Fatal(err)
			}
			if err := link(target, dest); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("links unavailable: %v", err)
				}
				t.Fatal(err)
			}
			root, _ := manpageTestCommand(t, dir)
			err := root.Run(t.Context(), []string{"openai", "@manpages"})
			if part == "hardlink" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Error("accepted a linked destination")
			}
			got, err := os.ReadFile(filepath.Join(other, "original"))
			if err != nil || string(got) != "keep" {
				t.Errorf("changed an unrelated file: %v", err)
			}
			entries, err := os.ReadDir(other)
			if err != nil || len(entries) != 1 {
				t.Errorf("wrote through a directory link: %v, %v", entries, err)
			}
		})
	}
}

func TestManpageOutputKeepsReadOnlyPage(t *testing.T) {
	dir := t.TempDir()
	section := filepath.Join(dir, "man1")
	if err := os.Mkdir(section, 0755); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(section, "openai.1")
	if err := os.WriteFile(name, []byte("keep"), 0400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(name, 0600)
	root, _ := manpageTestCommand(t, dir)
	if err := root.Run(t.Context(), []string{"openai", "@manpages"}); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected permission error, got %v", err)
	}
	if got, err := os.ReadFile(name); err != nil || string(got) != "keep" {
		t.Fatalf("read-only page changed: %v", err)
	}
}
