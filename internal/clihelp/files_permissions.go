package clihelp

// filesPermissionNote gives static guidance, not a live authorization result.
func filesPermissionNote(path string) string {
	const check = "For restricted keys, check permissions on both the key and your project role. "
	const upload = "Uploads require Files Write. "
	switch path {
	case "files":
		return check + upload + "Listing, inspecting, and downloading files require Files Read."
	case "files create", "files upload":
		return check + upload + "Batch Write includes Files Write."
	case "files delete":
		return check + "Both must allow file deletion."
	case "files get", "files retrieve", "files list", "files content", "files download":
		return check + "You need Files Read."
	default:
		return ""
	}
}
