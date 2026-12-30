package web

import (
	"cmp"
	"math"
	"slices"
)

// queueShown is how many queued stories the floor lists before counting.
const queueShown = 5

// queuedRow is one story marked to build that no program has taken.
type queuedRow struct {
	WS, WSName, ID, Title string
	// Why says what it is waiting for.
	Why string
	// place is where it stands in its own workspace's line.
	place int
}

// queueOf lists what is queued across the workspaces: each one's next story
// before any second, the blocked ones last, and how many are left out. The
// order a program takes them in is one workspace's, so each has its own next.
func queueOf(open []openWorkspace, serving func(ws string) bool) ([]queuedRow, int) {
	var rows []queuedRow
	for _, ws := range open {
		ahead, place := "", 0
		for _, st := range ws.where.Queued {
			r := queuedRow{WS: ws.Slug, WSName: ws.Name, ID: st.ID, Title: st.Title, Why: "Next in line.", place: place}
			switch {
			case st.Blocked:
				r.Why, r.place = "Waits for "+st.WaitsFor()+".", math.MaxInt
			case ahead != "":
				r.Why = "After " + ahead + "."
			}
			if !st.Blocked {
				ahead, place = st.ID, place+1
			}
			if !serving(ws.Slug) {
				r.Why += " No engine is connected."
			}
			rows = append(rows, r)
		}
	}
	slices.SortStableFunc(rows, func(a, b queuedRow) int { return cmp.Compare(a.place, b.place) })
	n := min(len(rows), queueShown)
	return rows[:n], len(rows) - n
}
