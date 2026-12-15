package files

import (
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

// AppendWorkLines appends data to a story's work-lines file in one write, so
// two batches at once are each kept whole. A file whose last line a failed
// write left half-written gets a newline before the new data, so the batch is
// never glued to it.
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
	return nil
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
