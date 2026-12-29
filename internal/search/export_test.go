package search

import (
	"context"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// Damaged says whether anything still waits for repair.
func (x *Index) Damaged() bool { return x.damaged() }

// RepairOne repairs one item the way Run does.
func (x *Index) RepairOne(ctx context.Context, c board.Change) error { return x.repairOne(ctx, c) }

// Waiting is how many changes wait for a workspace's rebuild to end.
func (x *Index) Waiting(ws string) int {
	x.mu.Lock()
	defer x.mu.Unlock()
	if r := x.rebuilds[ws]; r != nil {
		return len(r.pending)
	}
	return 0
}
