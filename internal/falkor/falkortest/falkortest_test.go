package falkortest

import (
	"strings"
	"testing"
)

func TestOnlyTestGraphsAcceptsADatabaseHoldingOnlyTestData(t *testing.T) {
	for _, names := range [][]string{nil, {"test_0a1b_graph", "test_0a1b_ws:demo"}} {
		if err := onlyTestGraphs(names); err != nil {
			t.Errorf("%v refused: %v", names, err)
		}
	}
}

func TestOnlyTestGraphsRefusesADatabaseHoldingABoard(t *testing.T) {
	for _, live := range []string{"backpack", "ws:demo"} {
		err := onlyTestGraphs([]string{"test_0a1b_graph", live})
		if err == nil {
			t.Errorf("a database holding %q was accepted", live)
			continue
		}
		if !strings.Contains(err.Error(), "make test") || strings.Contains(err.Error(), live) {
			t.Errorf("error %q should point to make test and not name the board", err)
		}
	}
}
