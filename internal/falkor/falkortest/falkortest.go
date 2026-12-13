// Package falkortest gives tests throwaway graphs on a real FalkorDB.
package falkortest

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/lioneljmorrison/backpack/internal/falkor"
)

// testPrefix starts the name of every graph a test creates.
const testPrefix = "test_"

// onlyTestGraphs fails when a database holds a graph no test created: it is a
// stack's, and tests must never write to one.
func onlyTestGraphs(names []string) error {
	others := 0
	for _, name := range names {
		if !strings.HasPrefix(name, testPrefix) {
			others++
		}
	}
	if others > 0 {
		return fmt.Errorf("BACKPACK_TEST_FALKORDB holds %d graphs no test created, so it may be a live board; run the tests with make test, which starts a database of their own", others)
	}
	return nil
}

// checkGraphs applies onlyTestGraphs to BACKPACK_TEST_FALKORDB, once per test
// process. A database that cannot be listed is refused too.
var checkGraphs = sync.OnceValue(func() error {
	db, err := falkor.Connect(os.Getenv("BACKPACK_TEST_FALKORDB"))
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer db.Conn.Close()
	names, err := db.ListGraphs()
	if err != nil {
		return fmt.Errorf("list graphs: %w", err)
	}
	return onlyTestGraphs(names)
})

// URL returns BACKPACK_TEST_FALKORDB, skipping the test when it is unset and
// failing it when that database holds anything but test graphs.
func URL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("BACKPACK_TEST_FALKORDB")
	if url == "" {
		t.Skip("BACKPACK_TEST_FALKORDB not set")
	}
	if err := checkGraphs(); err != nil {
		t.Fatal(err)
	}
	return url
}

// Graph returns a uniquely named graph, deleted when the test ends.
func Graph(t *testing.T) *falkordb.Graph {
	t.Helper()
	db, prefix := Prefix(t)
	return db.SelectGraph(prefix + "graph")
}

// Prefix returns a connection and a unique graph-name prefix. Every graph
// whose name starts with the prefix is deleted when the test ends.
func Prefix(t *testing.T) (*falkordb.FalkorDB, string) {
	t.Helper()
	db, err := falkor.Connect(URL(t))
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	prefix := testPrefix + hex.EncodeToString(b) + "_"
	t.Cleanup(func() {
		names, _ := db.ListGraphs()
		for _, name := range names {
			if strings.HasPrefix(name, prefix) {
				_ = db.SelectGraph(name).Delete()
			}
		}
		_ = db.Conn.Close()
	})
	return db, prefix
}

// MarkEntry sets properties on a workspace's registry entry in the system
// graph, as a join would: tests use it to mark a workspace joined or being
// joined without running one.
func MarkEntry(t *testing.T, db *falkordb.FalkorDB, systemGraph, slug string, props map[string]any) {
	t.Helper()
	if _, err := db.SelectGraph(systemGraph).Query("MATCH (e:WorkspaceEntry {slug: $slug}) SET e += $props",
		map[string]any{"slug": slug, "props": props}, nil); err != nil {
		t.Fatalf("mark %s: %v", slug, err)
	}
}
