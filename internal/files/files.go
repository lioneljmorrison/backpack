// Package files keeps attachment bytes on disk, one file per attachment under
// a random 128-bit key. It knows nothing of names, types or workspaces: the
// graph holds those, and the key links the two. Work-line files (stream.go)
// are the exception: one file per story, named after the workspace and the
// story, with a small summary record beside it, still knowing nothing of the
// lines themselves.
package files

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

var keyPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Store is a directory of files.
type Store struct {
	dir string

	// streamMu serialises work-line appends: one append — the write, the
	// trim and the record update together — runs at a time per store, so a
	// batch posted while another append trims is appended to the trimmed
	// file and never lost. Reads stay lock-free: a trim's rename is atomic.
	streamMu sync.Mutex

	// Test-only hooks, nil in production. trimHook is called when a trim has
	// read its file and decided to trim, before any byte is written;
	// recordHook is called after the record has been read, before the record
	// is written. They let a test hold an append at the exact moment where
	// concurrency could lose data.
	trimHook   func()
	recordHook func()
}

// New uses dir, creating it when it is missing.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("files directory: %w", err)
	}
	return &Store{dir: dir}, nil
}

// Save writes data under a new random key and answers the key. The file
// appears whole or not at all.
func (s *Store) Save(data []byte) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key := hex.EncodeToString(raw)
	tmp, err := os.CreateTemp(s.dir, "incoming-*")
	if err != nil {
		return "", fmt.Errorf("save file: %w", err)
	}
	_, werr := tmp.Write(data)
	if serr := tmp.Sync(); werr == nil {
		werr = serr
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), filepath.Join(s.dir, key))
	}
	if werr != nil {
		_ = os.Remove(tmp.Name()) // best effort: the save error is what is returned
		return "", fmt.Errorf("save file: %w", werr)
	}
	return key, nil
}

// Open opens the file saved under key.
func (s *Store) Open(key string) (*os.File, error) {
	if !keyPattern.MatchString(key) {
		return nil, errors.New("not a file key")
	}
	return os.Open(filepath.Join(s.dir, key))
}

// Delete removes the file saved under key; one already gone is not an error.
func (s *Store) Delete(key string) error {
	if !keyPattern.MatchString(key) {
		return errors.New("not a file key")
	}
	if err := os.Remove(filepath.Join(s.dir, key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
