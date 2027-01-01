package web

import (
	"strings"

	"github.com/lioneljmorrison/backpack/internal/board"
	"github.com/lioneljmorrison/backpack/internal/live"
)

// alarmItem is one line of the list the header's alarm count opens: who the
// alarm is about, what is wrong, where, and the link that leads there — empty
// when what it would lead to is gone.
type alarmItem struct {
	Who, Text, Where, Href string
}

// alarmItems is the list behind the header's count, one item per alarm it
// counts: the agents' alarms, the sources left idle and the paused programs.
// names are the agents' names by program and roster id, story reads an
// alarm's story and its workspace's name, and services are the sources the
// Services page shows, by program and name.
func alarmItems(raised, idle []live.Alarm, paused []pausedProgram, names map[[2]string]string,
	story func(ws, id string) (board.Story, string, bool), services map[[2]string]bool) []alarmItem {
	out := make([]alarmItem, 0, len(raised)+len(idle)+len(paused))
	for _, al := range raised {
		who := names[[2]string{al.Actor, al.AgentID}]
		if who == "" {
			who = al.AgentID
		}
		it := alarmItem{Where: al.Story}
		it.Who, it.Text = agentSentence(who, al)
		if st, ws, ok := story(al.Workspace, al.Story); ok {
			it.Where = ws + " · " + st.ID + " " + st.Title
			it.Href = "/w/" + al.Workspace + "/stories/" + st.ID
		}
		out = append(out, it)
	}
	for _, al := range idle {
		it := alarmItem{Who: al.Source, Text: "is " + al.Text, Where: "Services"}
		if services[[2]string{al.Actor, al.Source}] {
			it.Href = runnerURL("/services", al.Actor)
		}
		out = append(out, it)
	}
	for _, p := range paused {
		problems := make([]string, len(p.Problems))
		for i, x := range p.Problems {
			problems[i] = x.Text
		}
		out = append(out, alarmItem{Who: p.Actor, Text: "is paused: " + strings.Join(problems, "; "),
			Where: "What to do", Href: "#paused"})
	}
	return out
}

// agentSentence is an agent's alarm as who and what that read as one
// sentence. The alarms' own words are the desk's: the silence alarm names its
// agent already, the others say nothing of who.
func agentSentence(who string, al live.Alarm) (string, string) {
	switch {
	case al.Kind == live.AlarmKindSilent:
		return "", al.Text
	case al.Kind == live.AlarmKindOverrun:
		return who, "— " + al.Text
	case strings.HasPrefix(al.Text, "try "):
		return who, "is on " + al.Text
	}
	return who, "has hit the " + al.Text
}
