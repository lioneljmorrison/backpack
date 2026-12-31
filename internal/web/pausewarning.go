package web

import (
	"slices"
	"strings"

	"github.com/lioneljmorrison/backpack/internal/board"
)

// pauseWarnings answers, for a program's service, what pausing it would leave
// with no unpaused service: the jobs it has a model in use for and the agents
// that use it, where every other such service is one a person has paused. It
// is empty when nothing would be left. A service on a scorecard but missing
// from the program's list counts as left, since nothing says it is paused.
func (s *site) pauseWarnings(list []board.ProgramSources, choices map[string]map[string]board.SourceChoice) (func(program, source string) string, error) {
	scorecards, err := s.board.ProgramScorecards()
	if err != nil {
		return nil, err
	}
	rosters, err := s.board.ProgramStaff()
	if err != nil {
		return nil, err
	}
	return func(program, source string) string {
		lastOne := func(services []string) bool {
			return slices.Contains(services, source) && !slices.ContainsFunc(services, func(other string) bool {
				return other != source && !choices[program][other].Paused
			})
		}
		var left []string
		for _, p := range scorecards {
			if p.Actor != program {
				continue
			}
			for _, job := range modelJobBlocks(p.Scores) {
				var services []string
				for _, row := range job.Used {
					services = append(services, row.Source)
				}
				if lastOne(services) {
					left = append(left, "the "+job.Name+" job")
				}
			}
		}
		for _, p := range rosters {
			if p.Actor != program {
				continue
			}
			for _, agent := range p.Staff {
				var services []string
				for _, ps := range list {
					if ps.Actor != program {
						continue
					}
					for _, src := range ps.Sources {
						if slices.Contains(src.Agents, agent.ID) {
							services = append(services, src.Name)
						}
					}
				}
				if lastOne(services) {
					left = append(left, agent.Name)
				}
			}
		}
		return joined(left, "or")
	}, nil
}

// joined is names as a sentence lists them, the last one after word.
func joined(names []string, word string) string {
	if n := len(names); n > 1 {
		return strings.Join(names[:n-1], ", ") + " " + word + " " + names[n-1]
	}
	return strings.Join(names, "")
}
