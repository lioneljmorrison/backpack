package files

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// shortWriter writes only part of what it is given, and says nothing is wrong.
type shortWriter struct{}

func (shortWriter) Write(data []byte) (int, error) { return len(data) / 2, nil }

// failWriter writes part of what it is given, then fails.
type failWriter struct{}

func (failWriter) Write(data []byte) (int, error) { return 3, errors.New("disk gone") }

func TestAWriteThatLandsHalfWayIsAnError(t *testing.T) {
	data := []byte("0123456789")
	if err := writeAll(failWriter{}, data); err == nil || err.Error() != "disk gone" {
		t.Fatalf("writeAll over a failing writer = %v, want its error", err)
	}
	if err := writeAll(shortWriter{}, data); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("writeAll over a short write = %v, want ErrShortWrite", err)
	}
	if err := writeAll(nopWriter{}, data); err != nil {
		t.Fatalf("writeAll over a whole write = %v, want none", err)
	}
}

type nopWriter struct{}

func (nopWriter) Write(data []byte) (int, error) { return len(data), nil }

func TestWorkLinesAreAppendedAndRead(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil || len(data) != 0 {
		t.Fatalf("read of a story with no file = %q, %v; want empty, no error", data, err)
	}
	if err := s.AppendWorkLines("demo", "S-1", []byte("{\"a\":1}\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendWorkLines("demo", "S-1", []byte("{\"a\":2}\n")); err != nil {
		t.Fatal(err)
	}
	data, err = s.ReadWorkLines("demo", "S-1")
	if err != nil || string(data) != "{\"a\":1}\n{\"a\":2}\n" {
		t.Fatalf("read = %q, %v", data, err)
	}
	// Another story's file is its own.
	if err := s.AppendWorkLines("demo", "S-2", []byte("{\"b\":1}\n")); err != nil {
		t.Fatal(err)
	}
	data, err = s.ReadWorkLines("demo", "S-2")
	if err != nil || string(data) != "{\"b\":1}\n" {
		t.Fatalf("read of S-2 = %q, %v", data, err)
	}
}

func TestWorkLineNamesAreChecked(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{"DEMO", "S-1"}, {"demo/../x", "S-1"}, {"", "S-1"},
		{"demo", "../S-1"}, {"demo", "S-1/.."}, {"demo", "I-1"},
	} {
		if err := s.AppendWorkLines(c[0], c[1], []byte("x\n")); err == nil {
			t.Fatalf("append for %q/%q was accepted", c[0], c[1])
		}
		if _, err := s.ReadWorkLines(c[0], c[1]); err == nil {
			t.Fatalf("read for %q/%q was accepted", c[0], c[1])
		}
	}
	es, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 0 {
		t.Fatalf("%d files were made by refused appends", len(es))
	}
}

func TestAnAppendAfterATornLineStaysSeparate(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendWorkLines("demo", "S-1", []byte("{\"a\":1")); err != nil { // torn: no newline
		t.Fatal(err)
	}
	if err := s.AppendWorkLines("demo", "S-1", []byte("{\"a\":2}\n")); err != nil {
		t.Fatal(err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "{\"a\":1\n"+("{\"a\":2}\n") {
		t.Fatalf("read = %q, want the torn line on its own", data)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatal("the file does not end with a newline")
	}
}

// --- S-124: a story keeps only its latest 1 MiB of work lines ---

// streamLineOf answers a work line of exactly size bytes, newline included:
// its index padded to 8 digits, filled with "x". Invented bytes, not a real
// line's shape.
func streamLineOf(size, i int) []byte {
	head := []byte(fmt.Sprintf("%08d", i))
	b := make([]byte, 0, size)
	b = append(b, head...)
	b = append(b, bytes.Repeat([]byte("x"), size-len(head)-1)...)
	return append(b, '\n')
}

// streamBatchOf answers count work lines, starting at index from.
func streamBatchOf(size, from, count int) []byte {
	var b []byte
	for i := from; i < from+count; i++ {
		b = append(b, streamLineOf(size, i)...)
	}
	return b
}

func TestAFileAtTheLimitIsUntouchedAndATrimFillsItExactly(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const size = MaxStreamFile / 1024 // 1024 lines of 1024 bytes fill exactly 1 MiB
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 0, 1024)); err != nil {
		t.Fatal(err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != MaxStreamFile {
		t.Fatalf("the file holds %d bytes at the limit, want it untouched at %d", len(data), MaxStreamFile)
	}
	if !bytes.HasPrefix(data, streamLineOf(size, 0)) {
		t.Fatal("a file at the limit was trimmed")
	}
	// One more line pushes the file over: the oldest line goes, and the newest
	// whole lines that fit are kept.
	if err := s.AppendWorkLines("demo", "S-1", streamLineOf(size, 1024)); err != nil {
		t.Fatal(err)
	}
	data, err = s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != MaxStreamFile {
		t.Fatalf("the trimmed file holds %d bytes, want %d", len(data), MaxStreamFile)
	}
	if !bytes.HasPrefix(data, streamLineOf(size, 1)) {
		t.Fatal("the file does not start at the oldest line the trim kept")
	}
	if !bytes.HasSuffix(data, streamLineOf(size, 1024)) {
		t.Fatal("the file does not end at the newest line")
	}
}

func TestTheOldestWholeLinesGoFirst(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const size = 1024
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 0, 2000)); err != nil {
		t.Fatal(err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != MaxStreamFile {
		t.Fatalf("the file holds %d bytes, want %d", len(data), MaxStreamFile)
	}
	ls := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	if len(ls) != 1024 {
		t.Fatalf("the file holds %d lines, want the 1024 that fit", len(ls))
	}
	for k, l := range ls {
		if len(l) != size-1 { // the line's bytes without the newline the split dropped
			t.Fatalf("line %d holds %d bytes, want %d: a partial line was kept", k, len(l), size-1)
		}
		if got, want := string(l[:8]), fmt.Sprintf("%08d", 976+k); got != want {
			t.Fatalf("line %d is index %s, want %s: the oldest lines must go first", k, got, want)
		}
	}
}

func TestAHalfWrittenLastLineIsNotKeptByTheTrim(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const size = 1024
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 0, 500)); err != nil {
		t.Fatal(err)
	}
	// A batch that pushes the file over the limit and ends half-written: 525
	// whole lines take the file to 1025 lines, then the half line follows.
	over := streamBatchOf(size, 500, 525)
	over = append(over, `{"agent_id": "a1", "kin`...)
	if err := s.AppendWorkLines("demo", "S-1", over); err != nil {
		t.Fatal(err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != MaxStreamFile {
		t.Fatalf("the file holds %d bytes, want %d", len(data), MaxStreamFile)
	}
	if bytes.Contains(data, []byte("kin")) {
		t.Fatal("the half-written line was kept")
	}
	if !bytes.HasPrefix(data, streamLineOf(size, 1)) {
		t.Fatal("the file does not start at a whole line")
	}
	if !bytes.HasSuffix(data, streamLineOf(size, 1024)) {
		t.Fatal("the file does not end at the newest whole line")
	}
}

func TestAFailedTrimLeavesTheOldFileWhole(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const size = 1024
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 0, 10)); err != nil {
		t.Fatal(err)
	}
	// The directory can take no new file, so the trim's temporary copy cannot
	// be made. The story's own file can still be appended to.
	if err := os.Chmod(s.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.dir, 0o700) }) // let the temp dir be removed
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 10, 2000)); err == nil {
		t.Fatal("a trim that failed was answered as kept")
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	want := append(streamBatchOf(size, 0, 10), streamBatchOf(size, 10, 2000)...)
	if !bytes.Equal(data, want) {
		t.Fatal("the failed trim changed the old file: it must stay whole")
	}
	// The directory holds exactly the story's two files — its lines and the
	// record beside them — so a failed trim left no temporary copy behind.
	es, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 {
		t.Fatalf("%d files in the directory, want the story's lines and its record: a failed trim left one behind", len(es))
	}
}

// --- S-127: a small record of the work is kept beside the lines ---

func TestTheRecordCountsEveryLineEverAppended(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadStreamRecord("demo", "S-1"); err == nil {
		t.Fatal("a story with no record answered a count")
	}
	if err := s.AppendWorkLines("demo", "S-1", []byte("{\"a\":1}\n{\"a\":2}\n")); err != nil {
		t.Fatal(err)
	}
	if n, err := s.ReadStreamRecord("demo", "S-1"); err != nil || n != 2 {
		t.Fatalf("record = %d, %v; want 2", n, err)
	}
	// The record survives a restart: a new store over the same directory
	// reads it and adds to it.
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.AppendWorkLines("demo", "S-1", []byte("{\"a\":3}\n")); err != nil {
		t.Fatal(err)
	}
	if n, err := s2.ReadStreamRecord("demo", "S-1"); err != nil || n != 3 {
		t.Fatalf("record after a restart = %d, %v; want 3", n, err)
	}
}

func TestABrokenRecordIsAnError(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendWorkLines("demo", "S-1", []byte("{\"a\":1}\n")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "streamrec-demo-S-1"), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadStreamRecord("demo", "S-1"); err == nil {
		t.Fatal("a broken record answered a count")
	}
}

// --- S-150: a batch posted at the same time as a trim is never lost ---

// trimWait bounds how long a test waits for a second append that must be
// held: with the lock in place the second poster provably cannot finish
// until the paused append is released, so the wait is structural.
const trimWait = 500 * time.Millisecond

// pauseAt answers a hook that blocks its FIRST caller until release is
// closed: it closes paused when it arrives, then waits. Later callers pass
// straight through — including ones that arrive while the first is still
// blocked — so only one append is held at the hook's moment. (sync.Once
// would not do: its Do blocks concurrent callers until the first returns.)
func pauseAt(paused, release chan struct{}) func() {
	var mu sync.Mutex
	first := true
	return func() {
		mu.Lock()
		if !first {
			mu.Unlock()
			return
		}
		first = false
		mu.Unlock()
		close(paused)
		<-release
	}
}

// doneWithin answers whether done was closed within d.
func doneWithin(done <-chan struct{}, d time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

func TestABatchPostedDuringATrimIsNeverLost(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const size = 1024
	// 1023 lines sit under the cap; the first append's two lines push the
	// file past it, so its trim reads the file and decides to trim.
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 0, 1023)); err != nil {
		t.Fatal(err)
	}
	paused := make(chan struct{})
	release := make(chan struct{})
	s.trimHook = pauseAt(paused, release)

	errA := make(chan error, 1)
	go func() { errA <- s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 1023, 2)) }()
	<-paused // the trim has read the file and pauses before writing anything

	// A second batch is posted while the trim is in flight.
	done := make(chan struct{})
	errB := make(chan error, 1)
	go func() {
		defer close(done)
		errB <- s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 1025, 3))
	}()
	blocked := doneWithin(done, trimWait)
	close(release)
	if blocked {
		t.Fatal("the second batch finished during the paused trim: appends are not serialised")
	}
	if err := <-errA; err != nil {
		t.Fatalf("the first append failed: %v", err)
	}
	<-done
	if err := <-errB; err != nil {
		t.Fatalf("the second append failed: %v", err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, streamBatchOf(size, 1025, 3)) {
		t.Fatal("the batch posted during the trim was lost")
	}
	if len(data) > MaxStreamFile {
		t.Fatalf("the file holds %d bytes, over the cap of %d", len(data), MaxStreamFile)
	}
	if n, err := s.ReadStreamRecord("demo", "S-1"); err != nil || n != 1028 {
		t.Fatalf("record = %d, %v; want 1028: every line ever posted", n, err)
	}
}

func TestTwoBatchesAtOnceBothCountInTheRecord(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Small lines: no trim anywhere, so only the record's read-add-write is
	// under test. The first append's record update pauses after reading the
	// count, before writing.
	if err := s.AppendWorkLines("demo", "S-1", []byte("{\"a\":1}\n{\"a\":2}\n")); err != nil {
		t.Fatal(err)
	}
	paused := make(chan struct{})
	release := make(chan struct{})
	s.recordHook = pauseAt(paused, release)

	errA := make(chan error, 1)
	go func() { errA <- s.AppendWorkLines("demo", "S-1", []byte("{\"a\":3}\n")) }()
	<-paused // the record has been read; the total is computed but not written

	done := make(chan struct{})
	errB := make(chan error, 1)
	go func() {
		defer close(done)
		errB <- s.AppendWorkLines("demo", "S-1", []byte("{\"a\":4}\n"))
	}()
	blocked := doneWithin(done, trimWait)
	close(release)
	if blocked {
		t.Fatal("the second batch finished during the paused record update: appends are not serialised")
	}
	if err := <-errA; err != nil {
		t.Fatalf("the first append failed: %v", err)
	}
	<-done
	if err := <-errB; err != nil {
		t.Fatalf("the second append failed: %v", err)
	}
	if n, err := s.ReadStreamRecord("demo", "S-1"); err != nil || n != 4 {
		t.Fatalf("record = %d, %v; want 4: one batch's count was lost", n, err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))); got != 4 {
		t.Fatalf("the file holds %d lines, want 4", got)
	}
}

func TestAnAppendAfterAFailedTrimIsKept(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const size = 1024
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 0, 10)); err != nil {
		t.Fatal(err)
	}
	// The directory can take no new file, so the trim's temporary copy
	// cannot be made: the append fails and the lock it holds must be given
	// back, or the next append would wait forever.
	if err := os.Chmod(s.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.dir, 0o700) }) // let the temp dir be removed
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 10, 2000)); err == nil {
		t.Fatal("a trim that failed was answered as kept")
	}
	if err := os.Chmod(s.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The next append works: the failed one did not wedge the store, and its
	// lines and record grow as ever.
	if err := s.AppendWorkLines("demo", "S-1", streamBatchOf(size, 2010, 5)); err != nil {
		t.Fatalf("an append after a failed trim failed, as if the store were wedged: %v", err)
	}
	if n, err := s.ReadStreamRecord("demo", "S-1"); err != nil || n != 15 {
		t.Fatalf("record = %d, %v; want 15: the failed append counts nothing, the last counts its five", n, err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(data, streamBatchOf(size, 2010, 5)) {
		t.Fatal("the file does not end at the newest line after the failed trim")
	}
}

func TestDeleteWorkLinesRemovesTheFileAndTheRecord(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendWorkLines("demo", "S-1", []byte("{\"a\":1}\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkLines("demo", "S-1"); err != nil {
		t.Fatal(err)
	}
	data, err := s.ReadWorkLines("demo", "S-1")
	if err != nil || len(data) != 0 {
		t.Fatalf("read after delete = %q, %v; want empty, no error", data, err)
	}
	if _, err := s.ReadStreamRecord("demo", "S-1"); err == nil {
		t.Fatal("the record survived the delete")
	}
	if err := s.DeleteWorkLines("demo", "S-1"); err != nil {
		t.Fatalf("a delete of what is already gone is an error: %v", err)
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 0 {
		t.Fatalf("%d files left, want none", len(es))
	}
}
