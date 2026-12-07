//go:build !darwin && !linux && !windows

package terminal

import "errors"

func ParentProcessName() (string, error) {
	return "", errors.New("parent shell detection is unavailable on this platform")
}
