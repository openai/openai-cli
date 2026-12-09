package terminal

import (
	"os"
	"strconv"
)

func ParentProcessName() (string, error) {
	return os.Readlink("/proc/" + strconv.Itoa(os.Getppid()) + "/exe")
}
