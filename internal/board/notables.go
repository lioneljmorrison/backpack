package board

import "fmt"

// NotableEntry is one log entry that could be notable — the company feed's
// closed list: a status entry moving the story to review or merging it, the
// status entry a question writes (told from an ordinary hold by its carried
// text), or a decision entry that is not a new story's placement decision —
// with the story it belongs to, by id and title. The tracker decides which of
// them are notable and words them; this read only narrows the shapes.
type NotableEntry struct {
	LogEntry
	StoryID    string
	StoryTitle string
}

// notableQuery is the read behind NotableEntries: one query. The placement
// exclusion mirrors the events read's — a decision written at the story's own
// instant saying where it was placed — and the entry number is extracted base-
// independently, so the order is newest first by time then by entry number.
const notableQuery = `
	MATCH (s:Story%s)-[:LOGGED]->(e:LogEntry)
	WHERE (e.kind = 'status' AND e.to IN ['in_review', 'merged'])
		OR (e.kind = 'status' AND e.to = 'on_hold' AND e.text IS NOT NULL)
		OR (e.kind = 'decision' AND NOT (e.at = s.created_at AND
			(coalesce(e.text, '') STARTS WITH 'Proposed' OR coalesce(e.text, '') STARTS WITH 'Straight into the backlog')))
	RETURN e.id AS id, e.at AS at, e.actor AS actor, e.kind AS kind, e.text AS text, e.reason AS reason,
		e.commit AS commit, e.into AS into, e.from AS from, e.to AS to, s.id AS story, s.title AS title
	ORDER BY e.at DESC, toInteger(replace(e.id, 'L-', '')) DESC
	LIMIT $lim`

// NotableEntries reads a workspace's — or, with story, one story's — latest
// log entries that could be notable, newest first, at most limit of them,
// each with its story's id and title, in one query. A workspace the token may
// not use refuses as every read refuses it.
func (b *Board) NotableEntries(ws, story string, limit int) ([]NotableEntry, error) {
	g, err := b.workspace(ws)
	if err != nil {
		return nil, err
	}
	pattern, params := "", map[string]any{"lim": limit}
	if story != "" {
		pattern, params["story"] = " {id: $story}", story
	}
	res, err := g.ROQuery(fmt.Sprintf(notableQuery, pattern), params, nil)
	if err != nil {
		return nil, fmt.Errorf("read notable entries: %w", err)
	}
	out := []NotableEntry{}
	for res.Next() {
		r := res.Record()
		out = append(out, NotableEntry{
			LogEntry: LogEntry{
				ID: str(r, "id"), At: str(r, "at"), Actor: str(r, "actor"), Kind: str(r, "kind"),
				Text: str(r, "text"), Reason: str(r, "reason"), Commit: str(r, "commit"),
				Into: str(r, "into"), From: str(r, "from"), To: str(r, "to"),
			},
			StoryID: str(r, "story"), StoryTitle: str(r, "title"),
		})
	}
	return out, nil
}
