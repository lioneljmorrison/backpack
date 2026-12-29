package live

import (
	"testing"
	"time"
)

// A program coming or going is announced, once the tracker is free to be
// asked about it.
func TestAProgramComingAndGoingIsAnnounced(t *testing.T) {
	p := NewPrograms(func(string, string) error { return nil }, time.Hour)
	defer p.Close()
	var got []bool
	p.OnChange(func(program string) { got = append(got, p.Connected(program)) })
	first := p.Connect("demo", "prog")
	second := p.Connect("demo", "prog")
	first()
	second()
	second()
	if len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("announced %v, want connected then gone", got)
	}
}
