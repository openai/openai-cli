//go:build !darwin

package updatenotice

import "os"

func (*noticeCache) safeDirectory() bool                            { return true }
func safeCacheMember(*os.File) bool                                 { return true }
func (*updateInstallation) recordPreparation(*preparedUpdate) error { return nil }
func (*updateInstallation) matchesPreparation(*preparedUpdate) bool { return true }
