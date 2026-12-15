package files

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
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
