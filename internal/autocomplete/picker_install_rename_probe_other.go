//go:build !linux

package autocomplete

import (
	"context"
	"os"
)

func writePickerScriptForProfile(ctx context.Context, root *os.Root, name string, data []byte, _ bool) (pickerFileSnapshot, error) {
	return writePickerScript(ctx, root, name, data)
}

func resumePickerScriptRepair(context.Context, *os.Root, PickerInstallation, pickerInstalledBlock) (bool, error) {
	return false, nil
}
