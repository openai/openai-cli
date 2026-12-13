package terminal

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// ClipboardWriter writes explicitly requested text. Only a local pasteboard can confirm success.
func ClipboardWriter(control func(string)) func(context.Context, string) (bool, error) {
	if runtime.GOOS == "darwin" && os.Getenv("SSH_TTY") == "" && os.Getenv("SSH_CONNECTION") == "" &&
		os.Getenv("SSH_CLIENT") == "" && os.Getenv("TMUX") == "" && os.Getenv("STY") == "" && os.Getenv("ZELLIJ") == "" {
		// Terminal.app does not require OSC 52 support when the pasteboard is local.
		return func(ctx context.Context, text string) (bool, error) {
			ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/usr/bin/pbcopy")
			cmd.Env = []string{"LC_ALL=en_US.UTF-8"}
			cmd.Stdin = strings.NewReader(text)
			err := cmd.Run()
			return err == nil, err
		}
	}
	// A remote terminal can deny clipboard writes without acknowledgement.
	return func(ctx context.Context, text string) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		control(ansi.SetSystemClipboard(text))
		return false, nil
	}
}
