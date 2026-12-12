package board

import (
	"fmt"
	"strings"
)

// MergePullRequest records, as BackpackActor, that the pull request at prURL
// merged into the branch into with merge commit commit: the story of that
// workspace that is in review with that pull request moves to Merged by
// SetStatus, so every rule of a merge applies and it is one query. It
// answers the story's id. When nothing is changed because there is nothing to
// do (no story has that pull request, or it is not in review, as with a
// delivery repeated), it answers the reason in skipped. A merge the rules
// refuse, such as into a branch the story's repository does not have, comes
// back as SetStatus's error, and the story is left as it was.
func (b *Board) MergePullRequest(ws, prURL, commit, into string) (id, skipped string, err error) {
	if err := plainText(prURL); err != nil {
		return "", "", err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return "", "", err
	}
	res, err := g.ROQuery(`
		MATCH (s:Story {pr_url: $pr})
		RETURN s.id AS id, s.status AS status
		ORDER BY CASE WHEN s.status = 'in_review' THEN 0 ELSE 1 END, s.rank LIMIT 1`,
		map[string]any{"pr": prURL}, nil)
	if err != nil {
		return "", "", fmt.Errorf("find pull request: %w", err)
	}
	if !res.Next() {
		return "", "no story has pull request " + prURL, nil
	}
	id, status := str(res.Record(), "id"), str(res.Record(), "status")
	if status != InReview {
		return "", fmt.Sprintf("%s is %s, not in review", id, label(status)), nil
	}
	// The status query checks the story is still in review, so a change in
	// between is refused there, not half applied.
	if _, err := b.SetStatus(ws, BackpackActor, id, StatusChange{To: Merged, Commit: commit, Into: into}); err != nil {
		return "", "", err
	}
	return id, "", nil
}

// NoteFailedRun adds a note, by BackpackActor, to the story of workspace ws
// that is in review on branch in the repository whose address is repoURL: the
// story's repository has that URL, or its pull request is one of that
// repository's. The status is unchanged. The same text is never noted twice
// on a story, so a delivery repeated adds nothing. It is one query. It answers
// the story's id, or in skipped why nothing was added.
func (b *Board) NoteFailedRun(ws, branch, repoURL, text string) (id, skipped string, err error) {
	if branch == "" || repoURL == "" || text == "" {
		return "", "", refuse(Invalid, "a note on a failed run needs a branch, a repository and text")
	}
	if err := plainText(branch, repoURL, text); err != nil {
		return "", "", err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return "", "", err
	}
	url := strings.ToLower(strings.TrimSuffix(repoURL, "/"))
	res, err := g.Query(`
		MATCH (w:Workspace)
		OPTIONAL MATCH (rp:Repo)-[:HOLDS]->(c:Story {status: 'in_review', branch: $branch})
		WITH w, collect(CASE WHEN toLower(rp.url) = $url OR toLower(c.pr_url) STARTS WITH $prefix THEN c END) AS cs
		WITH w, cs[0] AS s
		OPTIONAL MATCH (s)-[:LOGGED]->(d:LogEntry {kind: 'note', text: $text})
		WITH w, s, count(d) AS dup, coalesce(w.next_log, 1) AS n
		FOREACH (_ IN CASE WHEN s IS NOT NULL AND dup = 0 THEN [1] ELSE [] END |
			SET w.next_log = n + 1
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n), at: $now, actor: $actor, kind: 'note', text: $text}))
		RETURN s.id AS id, dup`,
		map[string]any{"branch": branch, "url": url, "prefix": url + "/pull/", "text": text,
			"now": now(), "actor": BackpackActor}, nil)
	if err != nil {
		return "", "", fmt.Errorf("note failed run: %w", err)
	}
	if !res.Next() {
		return "", "", refuse(NotFound, "no workspace %q", ws)
	}
	r := res.Record()
	switch id = str(r, "id"); {
	case id == "":
		return "", fmt.Sprintf("no story in review on branch %s in %s", branch, repoURL), nil
	case num(r, "dup") > 0:
		return "", id + " already has this note", nil
	}
	b.changed(nil, Change{ws, KindStory, id})
	return id, "", nil
}
