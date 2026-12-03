//go:build !linux

package output

import "os"

func canLinkDownload(*os.File) bool { return true }
