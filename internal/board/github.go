package board

import (
	"errors"
	"fmt"
	"strings"
)

// MergePullRequest records, as BackpackActor, that the pull request at prURL
// merged into the branch into with merge commit commit. A pull request can
// carry several stories, so every story of workspace ws that is in review
// with that pull request moves to Merged, each by SetStatus (so every rule
// of a merge applies, one query for each story). It answers the ids merged
// and, in skipped, why each other story was left: not in review (as with a
// delivery repeated), or a merge the rules refuse, such as into a branch its
// repository does not have, which does not stop the rest. With no story at
// all, skipped says so. A failing database stops the work and is the error;
// the ids merged so far are still answered, and a redelivery finishes the
// rest, since it skips the stories already merged.
func (b *Board) MergePullRequest(ws, prURL, commit, into string) (ids, skipped []string, err error) {
	if err := plainText(prURL); err != nil {
		return nil, nil, err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return nil, nil, err
	}
	res, err := g.ROQuery(`
		MATCH (s:Story {pr_url: $pr})
		RETURN s.id AS id, s.status AS status ORDER BY s.rank, s.id`,
		map[string]any{"pr": prURL}, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("find pull request: %w", err)
	}
	type found struct{ id, status string }
	var all []found
	for res.Next() {
		all = append(all, found{str(res.Record(), "id"), str(res.Record(), "status")})
	}
	if len(all) == 0 {
		return nil, []string{"no story has pull request " + prURL}, nil
	}
	for _, f := range all {
		if f.status != InReview {
			skipped = append(skipped, fmt.Sprintf("%s is %s, not in review", f.id, label(f.status)))
			continue
		}
		// The status query checks the story is still in review with this
		// pull request, so a change since the lookup is refused there, not
		// half applied.
		_, err := b.SetStatus(ws, BackpackActor, f.id, StatusChange{To: Merged, Commit: commit, Into: into, expectPR: prURL})
		var be *Error
		switch {
		case errors.As(err, &be) && (be.Kind == Invalid || be.Kind == Conflict):
			skipped = append(skipped, f.id+": "+be.Msg)
		case err != nil:
			return ids, skipped, err
		default:
			ids = append(ids, f.id)
		}
	}
	return ids, skipped, nil
}

// NoteFailedRun adds a note, by BackpackActor, to every story of workspace ws
// that is in review on branch in the repository whose address is repoURL: the
// story's repository has that URL, or its pull request is one of that
// repository's. Each new note also becomes the story's current checks failure.
// A story never gets the same text twice, so a repeated delivery changes
// nothing. It is one query, so every note is written or none is. It answers
// the ids of the stories noted, and in skipped why no story was noted.
func (b *Board) NoteFailedRun(ws, branch, repoURL, text string) (ids []string, skipped string, err error) {
	if branch == "" || repoURL == "" || text == "" {
		return nil, "", refuse(Invalid, "a note on a failed run needs a branch, a repository and text")
	}
	if err := plainText(branch, repoURL, text); err != nil {
		return nil, "", err
	}
	g, err := b.workspace(ws)
	if err != nil {
		return nil, "", err
	}
	// A stored address may carry a trailing slash or .git and any case, as a
	// person typed it: the query compares against each form of the same
	// address (the payload's own is the plain one).
	url := strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(repoURL), "/"), ".git")
	url = strings.TrimSuffix(url, "/")
	forms := []string{url, url + "/", url + ".git", url + ".git/"}
	res, err := g.Query(`
		MATCH (w:Workspace)
		OPTIONAL MATCH (rp:Repo)-[:HOLDS]->(c:Story {status: 'in_review', branch: $branch})
		WITH w, collect(CASE WHEN toLower(rp.url) IN $forms OR toLower(c.pr_url) STARTS WITH $prefix THEN c END) AS cs
		UNWIND CASE WHEN size(cs) = 0 THEN [null] ELSE cs END AS s
		OPTIONAL MATCH (s)-[:LOGGED]->(d:LogEntry {kind: 'note', text: $text})
		WITH w, s, count(d) AS dup ORDER BY s.rank, s.id
		WITH w, collect(CASE WHEN s IS NOT NULL AND dup = 0 THEN s END) AS fresh,
			collect(s.id) AS matched, coalesce(w.next_log, 1) AS n
		FOREACH (_ IN CASE WHEN size(fresh) > 0 THEN [1] ELSE [] END |
			SET w.next_log = n + size(fresh))
		FOREACH (i IN range(0, size(fresh) - 1) | FOREACH (s IN [fresh[i]] |
			SET s.checks_failed = $text
			CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n + i), at: $now, actor: $actor, kind: 'note', text: $text})))
		RETURN [s IN fresh | s.id] AS ids, matched`,
		map[string]any{"branch": branch, "forms": forms, "prefix": url + "/pull/", "text": text,
			"now": now(), "actor": BackpackActor}, nil)
	if err != nil {
		return nil, "", fmt.Errorf("note failed run: %w", err)
	}
	if !res.Next() {
		return nil, "", refuse(NotFound, "no workspace %q", ws)
	}
	r := res.Record()
	ids = strs(r, "ids")
	for _, id := range ids {
		b.changed(nil, Change{ws, KindStory, id})
	}
	switch {
	case len(ids) > 0:
	case len(strs(r, "matched")) == 0:
		skipped = fmt.Sprintf("no story in review on branch %s in %s", branch, repoURL)
	default:
		skipped = strings.Join(strs(r, "matched"), ", ") + " already has this note"
	}
	return ids, skipped, nil
}
