package updatenotice

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const updateBundleName = "bundle.jsonl"

func (d *releaseDelivery) prepare(ctx context.Context, cache *noticeCache, selected releaseSelection, current *os.File) (string, error) {
	address := "https://github.com/openai/openai-cli/releases/download/v" + selected.Version + "/" + archiveName(selected.Version)
	response, err := d.request(ctx, address)
	if err != nil {
		return "", err
	}
	archive, err := cache.root.OpenFile("archive", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		response.Body.Close()
		return "", err
	}
	defer archive.Close()
	defer cache.root.Remove("archive")
	if !safeCacheMember(archive) {
		response.Body.Close()
		return "", errCache
	}
	written, copyErr := io.Copy(archive, io.LimitReader(contextReader{ctx, response.Body}, selected.Size+1))
	response.Body.Close()
	if copyErr != nil || written != selected.Size {
		return "", errUpdate
	}
	digest, err := fileDigest(ctx, archive)
	if err != nil || digest != selected.Digest {
		return "", errUpdate
	}
	if err := d.authenticate(ctx, cache, selected); err != nil {
		return "", err
	}
	digest, err = fileDigest(ctx, archive)
	if err != nil || digest != selected.Digest {
		return "", errUpdate
	}
	if !cache.validLock() || !cache.unchangedState() {
		return "", errCache
	}
	// Decode only the authenticated archive. Nothing from it executes here.
	next, err := cache.root.OpenFile("next.tmp", os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer next.Close()
	defer cache.root.Remove("next.tmp")
	if !safeCacheMember(next) {
		return "", errCache
	}
	// Derive the preparation receipt directly from the authenticated stream.
	extracted := sha256.New()
	if err := extractUpdate(ctx, archive, io.MultiWriter(next, extracted)); err != nil {
		return "", err
	}
	if !binaryIdentity(next, selected.Version, selected.Commit) {
		return "", errUpdate
	}
	digest, err = fileDigest(ctx, next)
	if err != nil {
		return "", err
	}
	if digest != hex.EncodeToString(extracted.Sum(nil)) {
		return "", errUpdate
	}
	if err := next.Chmod(0700); err != nil {
		return "", err
	}
	if err := preservePreparedImageTrust(current, next); err != nil {
		return "", err
	}
	if err := next.Sync(); err != nil {
		return "", err
	}
	if !cache.validLock() || !cache.unchangedState() {
		return "", errCache
	}
	if err := cache.root.Rename("next.tmp", "next"); err != nil {
		return "", err
	}
	return digest, nil
}

func extractUpdate(ctx context.Context, archive *os.File, next io.Writer) error {
	info, err := archive.Stat()
	if err != nil {
		return err
	}
	name := "openai"
	if runtime.GOOS == "windows" {
		name = "openai.exe"
	}
	return extractArchiveBinary(ctx, archive, info.Size(), runtime.GOOS == "darwin" || runtime.GOOS == "windows", name, next)
}

// Read only the requested regular file from a verified archive. Reject
// duplicates and bound expansion before publishing any executable.
func extractArchiveBinary(ctx context.Context, archive io.ReaderAt, size int64, isZIP bool, name string, next io.Writer) error {
	found := false
	copyBinary := func(reader io.Reader, size int64) error {
		if found || size <= 0 || size > maxBinaryBytes {
			return errUpdate
		}
		found = true
		written, err := io.Copy(next, io.LimitReader(contextReader{ctx, reader}, size+1))
		if err != nil || written != size {
			return errUpdate
		}
		return nil
	}
	if isZIP {
		reader, err := zip.NewReader(archive, size)
		if err != nil {
			return err
		}
		if len(reader.File) > 4096 {
			return errUpdate
		}
		for _, entry := range reader.File {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if entry.Name != name {
				continue
			}
			if !entry.Mode().IsRegular() || entry.UncompressedSize64 > maxBinaryBytes {
				return errUpdate
			}
			content, err := entry.Open()
			if err != nil {
				return err
			}
			err = copyBinary(content, int64(entry.UncompressedSize64))
			content.Close()
			if err != nil {
				return err
			}
		}
	} else {
		compressed, err := gzip.NewReader(io.NewSectionReader(archive, 0, size))
		if err != nil {
			return err
		}
		defer compressed.Close()
		// This bounds release-archive expansion, not API response payloads.
		reader := tar.NewReader(io.LimitReader(contextReader{ctx, compressed}, maxBinaryBytes+32<<20))
		for count := 0; ; count++ {
			entry, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if count >= 4096 {
				return errUpdate
			}
			if entry.Name != name {
				continue
			}
			if entry.Typeflag != tar.TypeReg {
				return errUpdate
			}
			if err := copyBinary(reader, entry.Size); err != nil {
				return err
			}
		}
	}
	if !found {
		return errUpdate
	}
	return nil
}

func (d *releaseDelivery) authenticate(ctx context.Context, cache *noticeCache, selected releaseSelection) error {
	var response struct {
		Attestations []struct {
			Bundle json.RawMessage `json:"bundle"`
		} `json:"attestations"`
	}
	if err := d.get(ctx, apiRepository+"/attestations/sha256:"+selected.Digest, 4<<20, &response); err != nil {
		return err
	}
	if len(response.Attestations) == 0 || len(response.Attestations) > 30 {
		return errUpdate
	}
	bundle, err := cache.root.OpenFile(updateBundleName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer cache.root.Remove(updateBundleName)
	if !safeCacheMember(bundle) {
		bundle.Close()
		return errCache
	}
	for _, entry := range response.Attestations {
		if _, err := bundle.Write(append(entry.Bundle, '\n')); err != nil {
			bundle.Close()
			return err
		}
	}
	if err := bundle.Close(); err != nil {
		return err
	}
	if !cache.validLock() || !cache.unchangedState() {
		return errCache
	}
	args := []string{"attestation", "verify", filepath.Join(cache.directory, "archive")}
	args = append(args, releaseAttestationFlags(filepath.Join(cache.directory, updateBundleName))...)
	command, err := d.verifierCommand(ctx, cache.directory, args...)
	if err != nil {
		return err
	}
	var output limitedVerification
	command.Stdout = &output
	if err := command.Run(); err != nil {
		return errUpdate
	}
	var verified []verifiedAttestation
	if output.exceeded || json.Unmarshal(output.data.Bytes(), &verified) != nil {
		return errUpdate
	}
	// Rehash the exact descriptor after the verifier accessed its pathname.
	archive, err := openUpdateFile(cache.root, "archive")
	if err != nil {
		return err
	}
	defer archive.Close()
	digest, err := fileDigest(ctx, archive)
	if err != nil || digest != selected.Digest {
		return errUpdate
	}
	return d.completedPublication(ctx, verified, selected)
}

func releaseAttestationFlags(bundle string) []string {
	return []string{
		"--bundle", bundle, "--hostname", "github.com", "--repo", "openai/openai-cli",
		"--cert-identity", workflowIdentity, "--source-ref", "refs/heads/main",
		"--deny-self-hosted-runners", "--format", "json",
	}
}

func (d *releaseDelivery) verifierCommand(ctx context.Context, directory string, args ...string) (*exec.Cmd, error) {
	if err := d.pinVerifier(ctx, directory); err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, d.verifier, args...)
	command.Env = append(updateEnvironment(), "GH_CONFIG_DIR="+filepath.Join(directory, "gh-config"), "GH_NO_UPDATE_NOTIFIER=1", "GH_NO_EXTENSION_UPDATE_NOTIFIER=1", "GH_PROMPT_DISABLED=1")
	command.WaitDelay = time.Second
	isolateVerifier(command)
	return command, nil
}

func archiveVerifierStatus() string {
	verifier := systemUpdateVerifier()
	root, storeErr := openVerifierStore(false)
	if storeErr == nil {
		defer root.Close()
	}
	if runtime.GOOS != "darwin" && verifier == "" && storeErr != nil {
		return "missing"
	}
	directory, err := os.MkdirTemp("", "openai-verifier-*")
	if err != nil {
		return "unavailable"
	}
	defer os.RemoveAll(directory)
	ctx := context.Background()
	d := &releaseDelivery{verifier: verifier}
	defer d.closeVerifier()
	if probeHomebrewVerifier(ctx, d, directory) {
		return "ready"
	}
	if d.verifier != "" && d.checkVerifierCapabilities(ctx, directory) == nil {
		return "ready"
	}
	// A capability probe must never download or install a verifier.
	if storeErr == nil {
		name, pin := privateVerifierAsset()
		if path, err := existingPrivateVerifier(ctx, root, name, pin); err == nil {
			d.verifier = path
			if d.checkVerifierCapabilities(ctx, directory) == nil {
				return "ready"
			}
		}
	}
	if verifier == "" {
		return "missing"
	}
	return "unavailable"
}

func (d *releaseDelivery) closeVerifier() {
	if d.verifierCleanup != nil {
		d.verifierCleanup()
		d.verifierCleanup = nil
		d.verifierSnapshot = nil
	}
}

func (d *releaseDelivery) checkVerifier(ctx context.Context, cache *noticeCache) error {
	if selectEnrolledHomebrewVerifier(ctx, d, cache) {
		return nil
	}
	if !d.privateVerifierEnabled {
		return d.checkVerifierCapabilities(ctx, cache.directory)
	}
	root, err := openVerifierStore(false)
	if err != nil {
		return err
	}
	defer root.Close()
	return d.selectVerifier(ctx, cache.directory, root, false)
}

func (d *releaseDelivery) checkVerifierCapabilities(ctx context.Context, directory string) error {
	timeout := 2 * time.Second
	if runtime.GOOS == "darwin" {
		// macOS can inspect a newly cloned or copied executable on first launch.
		// This probe runs in explicit setup or an already detached worker.
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// GitHub CLI parses flags before displaying help. Use the real flags so
	// setup works when a new GitHub CLI release changes its help text.
	args := append([]string{"attestation", "verify"}, releaseAttestationFlags(filepath.Join(directory, updateBundleName))...)
	probe := func(args []string) error {
		command, err := d.verifierCommand(ctx, directory, args...)
		if err != nil {
			return err
		}
		var output limitedVerification
		command.Stdout = &output
		err = command.Run()
		if output.exceeded {
			return errUpdate
		}
		return err
	}
	if err := probe(append(args, "--help")); err != nil {
		return errUpdate
	}
	// An inert shim can exit successfully without parsing any flags.
	rejected := probe(append(args, "--openai-cli-unsupported-verifier-option", "--help"))
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(rejected, &exit) || exit.ExitCode() <= 0 {
		return errUpdate
	}
	return nil
}

type limitedVerification struct {
	// Keep the buffer private so io.Copy cannot call its ReadFrom directly.
	data     bytes.Buffer
	exceeded bool
}

func (b *limitedVerification) Write(data []byte) (int, error) {
	if b.data.Len()+len(data) > 1<<20 {
		b.exceeded = true
		return 0, errUpdate
	}
	return b.data.Write(data)
}

func updateEnvironment() []string {
	result := []string{}
	// Keep tool lookup and trusted host TLS/proxy settings. Exclude API keys,
	// GitHub tokens, debug settings, and arbitrary process injection variables.
	for _, key := range []string{"HOME", "PATH", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy", "OPENAI_CLI_NO_UPDATE_CHECK", "OPENAI_CLI_NO_AUTO_UPDATE", "OPENAI_CLI_VERSION_PIN"} {
		if value, ok := os.LookupEnv(key); ok {
			result = append(result, key+"="+value)
		}
	}
	if runtime.GOOS == "windows" {
		// Children use the same per-user managed root. Keep the system loader
		// and temporary paths, without inheriting SDK, verifier, or Git tokens.
		for _, key := range []string{"SystemRoot", "WINDIR", "LOCALAPPDATA", "USERPROFILE", "TEMP", "TMP", "PATHEXT"} {
			if value, ok := os.LookupEnv(key); ok {
				result = append(result, key+"="+value)
			}
		}
	}
	return append(result, "LC_ALL=C", "LANG=C")
}

// Keep this package's existing notice behavior for installations whose owner
// must perform upgrades. Pins suppress conflicting manual notices as well.
func CheckOrUpdate(ctx context.Context, current string) string {
	if message, managed := automatic(ctx, current, true); managed {
		return message
	}
	if strings.TrimSpace(os.Getenv("OPENAI_CLI_VERSION_PIN")) != "" {
		return ""
	}
	return Check(ctx, current)
}
