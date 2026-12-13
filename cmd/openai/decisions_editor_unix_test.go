//go:build !windows

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMainDecisionsEditorPTY(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the terminal fixture")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	dir := t.TempDir()
	var data bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	require.NoError(t, png.Encode(&data, img))
	const input = `{"model":"m","input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,..."}]}],"questions":[{"type":"predicate","instructions":"@-"}]}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "draft.json"), []byte(input), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a, b.png"), data.Bytes(), 0600))
	server, requests := globalFlagsServer(t, `{"answers":[{"type":"predicate","name":null,"probability":0.29}]}`)
	for _, mode := range []string{"blank", "cancel", "switch", "submit"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, python, "-I", "-c", decisionsEditorPTY, binary, mode)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "LANG=en_US.UTF-8", "TERM=xterm-256color", "COLORTERM=truecolor", "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=synthetic-editor"}
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
			if mode != "submit" {
				require.Empty(t, requests)
				return
			}
			req := globalFlagsOneRequest(t, requests)
			require.Equal(t, "POST", req.method)
			require.Equal(t, "/decisions", req.path)
			require.Equal(t, "Bearer synthetic-editor", req.header.Get("Authorization"))
			require.Equal(t, "application/json", req.header.Get("Content-Type"))
			want := bytes.Replace([]byte(input), []byte("..."), []byte(base64.StdEncoding.EncodeToString(data.Bytes())), 1)
			require.JSONEq(t, string(want), string(req.body))
		})
	}
	after, err := os.ReadFile(filepath.Join(dir, "draft.json"))
	require.NoError(t, err)
	require.Equal(t, input, string(after))
}

// Drive the public entrypoint. Wait for each visible state before sending its
// next keystroke. Verify both the request snapshot and terminal restoration.
const decisionsEditorPTY = `
import fcntl, os, pty, select, struct, subprocess, sys, termios, time

mode = sys.argv[2]
args = [sys.argv[1], "-test.run=^TestMainDispatchProcess$", "--", "openai", "decisions"]
if mode != "blank":
    args += ["edit", "--request-file", "draft.json", "--playground-image", "a, b.png"]
if mode == "switch":
    args += ["--request-file", "draft.json"]
master, slave = pty.openpty()
fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 28, 100, 0, 0))
original = termios.tcgetattr(slave)
p = subprocess.Popen(args, stdin=slave, stdout=slave, stderr=subprocess.PIPE)

def expect(needle):
    end = time.monotonic() + 6
    seen = bytearray()
    while time.monotonic() < end:
        if select.select([master], [], [], 0.1)[0]:
            seen.extend(os.read(master, 65536))
            if needle in seen:
                return seen
        elif p.poll() is not None:
            break
    raise AssertionError((needle, seen[-350:], p.poll()))

try:
    expect(b"Ctrl+R")
    if mode == "blank":
        os.write(master, b"q")
    elif mode == "switch":
        os.write(master, b"2")
        expect(b"Choose PNG file")
        os.write(master, b"i")
        expect(b"base64,...")
        os.write(master, b"b")
        expect(b"Ctrl+R")
        os.write(master, b"1")
        expect(b"a, b.png")
        os.write(master, b"q")
    else:
        os.write(master, b"p")
        expect(b"Picture")
        os.write(master, b"b")
        expect(b"Ctrl+R")
        os.write(master, b"\t\x12y" if mode == "cancel" else b"\x12\r")
        expect(b"y send")
        if mode == "cancel":
            os.write(master, b"q")
        else:
            with open("a, b.png", "wb") as f:
                f.write(b"replacement")
            os.write(master, b"yy")
            expect(b"29% probability true")
            os.write(master, b"\r")
            expect(b"0.29")
            os.write(master, b"b")
            expect(b"29% probability true")
            os.write(master, b"q")
    deadline = time.monotonic() + 5
    while p.poll() is None and time.monotonic() < deadline:
        if select.select([master], [], [], 0.05)[0]:
            os.read(master, 65536)
    assert p.wait(timeout=1) == 0
    assert p.stderr.read() == b""
    final = termios.tcgetattr(slave)
    # Darwin sets PENDIN when the kernel restores canonical input.
    for attributes in (original, final):
        attributes[3] &= ~getattr(termios, "PENDIN", 0)
    assert final == original
finally:
    if p.poll() is None:
        p.kill()
        p.wait()
    os.close(master)
    os.close(slave)
`
