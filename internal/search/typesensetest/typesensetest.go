// Package typesensetest gives tests throwaway collections on a real Typesense.
package typesensetest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

// testPrefix starts the name of every collection a test creates.
const testPrefix = "test_"

// onlyTestCollections fails when a server holds a collection no test created:
// it is a stack's search index, and tests must never write to one. A server
// that cannot be listed is refused too.
func onlyTestCollections(baseURL, key string) error {
	names, err := collections(baseURL, key)
	if err != nil {
		return fmt.Errorf("list collections: %w", err)
	}
	others := 0
	for _, name := range names {
		if !strings.HasPrefix(name, testPrefix) {
			others++
		}
	}
	if others > 0 {
		return fmt.Errorf("BACKPACK_TEST_TYPESENSE holds %d collections no test created, so it may be a live search index; run the tests with make test, which starts a server of their own", others)
	}
	return nil
}

// Prefix returns BACKPACK_TEST_TYPESENSE, its API key and a unique
// collection-name prefix, skipping the test when the URL is unset and failing
// it when that server holds anything but test collections. Every collection
// whose name starts with the prefix is dropped when the test ends.
func Prefix(t *testing.T) (baseURL, key, prefix string) {
	t.Helper()
	baseURL = os.Getenv("BACKPACK_TEST_TYPESENSE")
	if baseURL == "" {
		t.Skip("BACKPACK_TEST_TYPESENSE not set")
	}
	key = os.Getenv("BACKPACK_TEST_TYPESENSE_KEY")
	if key == "" {
		t.Fatal("BACKPACK_TEST_TYPESENSE is set but BACKPACK_TEST_TYPESENSE_KEY is not")
	}
	if err := onlyTestCollections(baseURL, key); err != nil {
		t.Fatal(err)
	}
	if err := ensureKeeper(baseURL, key); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	prefix = testPrefix + hex.EncodeToString(b) + "_"
	t.Cleanup(func() {
		names, _ := collections(baseURL, key)
		for _, name := range names {
			if strings.HasPrefix(name, prefix) {
				Do(baseURL, key, http.MethodDelete, "/collections/"+url.PathEscape(name), "")
			}
		}
	})
	return baseURL, key, prefix
}

// Do sends one request with the key, for tests that set up Typesense
// directly, and returns the status code.
func Do(baseURL, key, method, path, body string) int {
	req, err := http.NewRequest(method, baseURL+path, strings.NewReader(body))
	if err != nil {
		return 0
	}
	req.Header.Set("X-TYPESENSE-API-KEY", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	resp.Body.Close()
	return resp.StatusCode
}

func collections(baseURL, key string) ([]string, error) {
	req, err := http.NewRequest(http.MethodGet, baseURL+"/collections", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-TYPESENSE-API-KEY", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("typesense answered %d", resp.StatusCode)
	}
	var cs []struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cs); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(cs))
	for _, c := range cs {
		names = append(names, c.Name)
	}
	return names, nil
}
