package updatenotice

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"syscall"
	"time"
)

const stateName = "state.json"

var errCache = errors.New("update notice cache is unavailable")
var errCacheBusy = fmt.Errorf("%w: another process holds the lock", errCache)

type cacheState struct {
	Schema   int    `json:"schema"`
	Checked  int64  `json:"checked"`
	Notified int64  `json:"notified"`
	Latest   string `json:"latest"`
}

type cacheRecord struct {
	identity os.FileInfo
	data     []byte
}

type noticeCache struct {
	ctx               context.Context
	directory         string
	directoryIdentity os.FileInfo
	root              *os.Root
	lock              *os.File
	identity          os.FileInfo
	state, mode       cacheRecord
	modeRead          bool
}

// An explicit installation can wait for a running update. Interactive API
// commands still use the nonblocking cache lock.
func openInstallerCache(ctx context.Context, wait bool, status io.Writer, acquire func() (*noticeCache, error)) (*noticeCache, error) {
	cache, err := acquire()
	if !wait || !errors.Is(err, errCacheBusy) {
		return cache, err
	}
	if status != nil {
		fmt.Fprintln(status, "Waiting for the current OpenAI CLI update to finish...")
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			cache, err := acquire()
			if !errors.Is(err, errCacheBusy) {
				return cache, err
			}
		}
	}
}

func openCache(ctx context.Context, directory string) (*noticeCache, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || !privateMode(info) {
		return nil, errCache
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	cache := &noticeCache{ctx: ctx, directory: directory, directoryIdentity: info, root: root}
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(info, actual) || !cache.safeDirectory() {
		cache.close()
		return nil, errCache
	}
	// Permanent kernel locks release on process exit. Contenders never wait.
	lock, err := root.OpenFile(".lock", os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NONBLOCK, 0600)
	if errors.Is(err, os.ErrExist) {
		info, statErr := root.Lstat(".lock")
		if statErr != nil || !privateFile(info) {
			cache.close()
			return nil, errCache
		}
		lock, err = root.OpenFile(".lock", os.O_RDWR|syscall.O_NONBLOCK, 0)
	}
	if err != nil {
		cache.close()
		return nil, err
	}
	cache.lock = lock
	cache.identity, err = lock.Stat()
	if err != nil || !cache.validLock() {
		cache.close()
		return nil, errCache
	}
	locked, err := tryLock(lock)
	if err != nil || !cache.validLock() {
		cache.close()
		return nil, errCache
	}
	if !locked {
		cache.close()
		return nil, errCacheBusy
	}
	return cache, nil
}

func (cache *noticeCache) close() {
	if cache.lock != nil {
		cache.lock.Close()
	}
	cache.root.Close()
}

func (cache *noticeCache) validLock() bool {
	if cache.ctx.Err() != nil || !privateFile(cache.identity) || !cache.safeDirectory() || !safeCacheMember(cache.lock) {
		return false
	}
	directory, err := os.Lstat(cache.directory)
	if err != nil || !directory.IsDir() || !privateMode(directory) || !os.SameFile(cache.directoryIdentity, directory) {
		return false
	}
	info, err := cache.root.Lstat(".lock")
	return err == nil && privateFile(info) && os.SameFile(cache.identity, info)
}

func privateMode(info os.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm()&0077 == 0
}

func privateFile(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && privateMode(info)
}

func privateRecord(name string, info os.FileInfo) bool {
	return privateFile(info) && (name != updateModeName || ownedUpdatePath(info))
}

func (cache *noticeCache) load(now time.Time) (cacheState, error) {
	state := cacheState{Schema: 1}
	data, err := cache.readState()
	if err != nil || data == nil {
		return state, err
	}
	if !decodeState(data, &state) {
		return state, errCache
	}
	if state.Checked <= 0 || state.Checked > now.Unix() || state.Notified < 0 || state.Notified > now.Unix() {
		return state, errCache
	}
	if state.Latest != "" {
		version, ok := stableVersion(state.Latest)
		if !ok || version != state.Latest {
			return state, errCache
		}
	}
	return state, nil
}

func (cache *noticeCache) readState() ([]byte, error) {
	return cache.readRecord(stateName, &cache.state)
}

func (cache *noticeCache) readRecord(name string, record *cacheRecord) ([]byte, error) {
	info, err := cache.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !privateRecord(name, info) {
		return nil, errCache
	}
	file, err := cache.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !privateRecord(name, actual) || !safeCacheMember(file) || !os.SameFile(info, actual) {
		return nil, errCache
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(data) > 4096 {
		return nil, errCache
	}
	record.identity, record.data = actual, data
	return data, nil
}

// Cooperating writers hold the permanent lock. Also preserve distinguishable
// replacements or edits from programs that do not honor that lock.
func (cache *noticeCache) unchangedState() bool {
	return cache.unchangedRecord(stateName, cache.state) && (!cache.modeRead || cache.unchangedRecord(updateModeName, cache.mode))
}

func (cache *noticeCache) unchangedRecord(name string, record cacheRecord) bool {
	info, err := cache.root.Lstat(name)
	if record.identity == nil {
		return errors.Is(err, os.ErrNotExist)
	}
	if err != nil || !privateRecord(name, info) || !os.SameFile(info, record.identity) {
		return false
	}
	file, err := cache.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !privateRecord(name, actual) || !safeCacheMember(file) || !os.SameFile(actual, record.identity) {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	return err == nil && cache.ctx.Err() == nil && bytes.Equal(data, record.data)
}

func decodeState(data []byte, state *cacheState) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || seen[key] {
			return false
		}
		seen[key] = true
		var value json.RawMessage
		if decoder.Decode(&value) != nil || bytes.Equal(value, []byte("null")) {
			return false
		}
		switch key {
		case "schema":
			err = json.Unmarshal(value, &state.Schema)
		case "checked":
			err = json.Unmarshal(value, &state.Checked)
		case "notified":
			err = json.Unmarshal(value, &state.Notified)
		case "latest":
			err = json.Unmarshal(value, &state.Latest)
		default:
			return false
		}
		if err != nil {
			return false
		}
	}
	token, err = decoder.Token()
	return err == nil && token == json.Delim('}') && len(seen) == 4 && state.Schema == 1 && decoder.Decode(new(any)) == io.EOF
}

func (cache *noticeCache) save(state cacheState) error {
	return cache.saveState(state)
}

func (cache *noticeCache) saveState(state any) error {
	return cache.saveRecord(stateName, &cache.state, state)
}

func (cache *noticeCache) saveRecord(destination string, record *cacheRecord, state any) error {
	if !cache.validLock() || !cache.unchangedState() {
		return errCache
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	name := ".state-" + rand.Text()
	file, err := cache.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer cache.root.Remove(name)
	if !safeCacheMember(file) {
		file.Close()
		return errCache
	}
	data = append(data, '\n')
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	identity, statErr := file.Stat()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, statErr, closeErr); err != nil {
		return err
	}
	if !cache.validLock() || !cache.unchangedState() {
		return errCache
	}
	if err := cache.root.Rename(name, destination); err != nil {
		return err
	}
	record.identity, record.data = identity, data
	return nil
}
