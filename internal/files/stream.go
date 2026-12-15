package files

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// Work-line files are the one exception to random names: a story's lines are
// a single file that grows, read and trimmed by the workspace and the story
// it belongs to. The package still knows nothing of the lines themselves.

var (
	streamWSPattern    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	streamStoryPattern = regexp.MustCompile(`^S-[0-9]+$`)
)

// streamPath is the path of a story's work-lines file. The workspace slug and
// the story id are checked here too: a name that could escape the directory
// is refused, never resolved.
func (s *Store) streamPath(ws, story string) (string, error) {
	if len(ws) > 64 || !streamWSPattern.MatchString(ws) || !streamStoryPattern.MatchString(story) {
		return "", errors.New("not a workspace and story that work lines can be kept for")
	}
	return filepath.Join(s.dir, "stream-"+ws+"-"+story), nil
}

// MaxStreamFile is the most bytes a story's work-lines file holds: when a
// batch pushes the file past it, the oldest whole lines are dropped first, so
// the newest 1 MiB always fits.
const MaxStreamFile = 1 << 20

// AppendWorkLines appends data to a story's work-lines file in one write, so
// two batches at once are each kept whole. A file whose last line a failed
// write left half-written gets a newline before the new data, so the batch is
// never glued to it. When the file passes MaxStreamFile it is trimmed to the
// newest whole lines that fit; a trim that fails is the append's error, and
// the old file is left whole.
func (s *Store) AppendWorkLines(ws, story string, data []byte) error {
	path, err := s.streamPath(ws, story)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("append work lines: %w", err)
	}
	defer func() { _ = f.Close() }() // the write below is what matters; a close error loses nothing
	data, err = apart(f, data)
	if err != nil {
		return fmt.Errorf("append work lines: %w", err)
	}
	if err := writeAll(f, data); err != nil {
		return fmt.Errorf("append work lines: %w", err)
	}
	if err := s.trimStream(path); err != nil {
		return err
	}
	return nil
}

// trimStream keeps only a story's newest whole lines that fit
// MaxStreamFile. A file at or under the limit is left untouched. The kept
// lines are written to a new temporary file in the same directory and renamed
// over the old one, so the file is whole whatever happens part-way, and the
// trimmed file never starts with a partial line.
func (s *Store) trimStream(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("trim work lines: %w", err)
	}
	if len(data) <= MaxStreamFile {
		return nil
	}
	kept := keepLatestLines(data, MaxStreamFile)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".stream-trim-*")
	if err != nil {
		return fmt.Errorf("trim work lines: %w", err)
	}
	name := tmp.Name()
	_, werr := tmp.Write(kept)
	if serr := tmp.Sync(); werr == nil {
		werr = serr
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(name) // best effort: the trim error is what is returned
		return fmt.Errorf("trim work lines: %w", werr)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name) // best effort: a failed rename leaves the old file whole
		return fmt.Errorf("trim work lines: %w", err)
	}
	return nil
}

// keepLatestLines answers the newest whole lines of data that fit limit bytes,
// each ending in a newline. The last piece after the final newline is never
// kept: empty when the file ends whole, half-written when it does not.
func keepLatestLines(data []byte, limit int) []byte {
	lines := bytes.Split(data, []byte("\n"))
	lines = lines[:len(lines)-1]
	total := 0
	start := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		n := len(lines[i]) + 1 // the newline that follows the line
		if total+n > limit {
			break
		}
		total += n
		start = i
	}
	kept := make([]byte, 0, total)
	for _, l := range lines[start:] {
		kept = append(kept, l...)
		kept = append(kept, '\n')
	}
	return kept
}

// ReadWorkLines answers the bytes of a story's work-lines file. A story with
// no file has no lines, which is not an error.
func (s *Store) ReadWorkLines(ws, story string) ([]byte, error) {
	path, err := s.streamPath(ws, story)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read work lines: %w", err)
	}
	return data, nil
}

// apart answers data with a leading newline when the file's last line was
// left half-written, so the new data starts its own line.
func apart(f *os.File, data []byte) ([]byte, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() == 0 {
		return data, nil
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, st.Size()-1); err != nil {
		return nil, err
	}
	if last[0] == '\n' {
		return data, nil
	}
	return append([]byte("\n"), data...), nil
}

// writeAll writes data in one call, so a batch is never split between two
// writers. A write that lands only part-way leaves a half line behind; that
// is an error, and the half line is skipped when the lines are read.
func writeAll(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}
