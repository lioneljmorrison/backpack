package web

import (
	"testing"
	"time"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// A model whose service refused the program needs a person (S-203).

const needsYou = `<span class="tag warn">Needs you</span>`

func TestAModelOfARefusedSourceNeedsYou(t *testing.T) {
	refused := sentSource("s", "closed", "Signed <b>out</b>.", used(90, 80, time.Hour))
	refused.Refused = true
	page := modelsPageWith(t, []board.Source{refused}, untried("decide", "s", "m", "ok"))
	wantAll(t, page,
		`<span class="score-away">`+needsYou+` <span class="muted">Signed &lt;b&gt;out&lt;/b&gt;.</span></span>`,
		`<span class="score-when"></span>`)
	wantNone(t, page, usedUp, closedTag, notReachable, "Asked first", "<b>out")

	silent := sentSource("s", "closed", "")
	silent.Refused = true
	wantAll(t, modelsPageWith(t, []board.Source{silent}, tried("decide", "s", "m")),
		`<span class="score-away">`+needsYou+`</span>`)
}
