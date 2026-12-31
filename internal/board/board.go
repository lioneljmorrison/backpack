package board

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/lioneljmorrison/backpack/internal/falkor"
	"github.com/lioneljmorrison/backpack/internal/files"
)

// migrations for every workspace graph. Append only. Story.rank is not
// indexed: FalkorDB 4.20 answers a range comparison on an indexed string
// property (rank > $r) with no rows; Idea.rank likewise.

// Query-shape notes. A few board queries carry odd shapes — a count wrapped
// in an aggregation step, a found/not-found boolean projected before the
// rule reads it — that keep the rule checks honest rather than serving the
// query. Verified against FalkorDB v4.20.7, the version pinned in
// deploy/docker-compose.yml (the test databases use the same image). Three
// rules bite, and all are invisible at the call site:
//
//  1. After a write, rows cannot be expanded (UNWIND) — or matched — without
//     a counting step in between. The store refuses an expansion directly
//     after a writing clause ("A WITH clause is required to introduce UNWIND
//     after an updating clause"); the aggregation step is what makes the
//     following expansion legal at all.
//  2. An expansion runs once per row that reaches it. Two expansions in a
//     row multiply the rows (three become nine) unless a counting step
//     collapses them to one in between.
//  3. "Found nothing" must become a value the rule can compare. An optional
//     match that finds nothing carries null, and a comparison against null
//     is "unknown", not true — the rule then silently fails: a freeze or
//     switch-over refuses without saying why, an unfreeze unfreezes nothing.
//     Counting the optional match turns "found nothing" into a 0 the rule
//     can compare; projecting found/not-found into a true/false value keeps
//     the rule and the Go-side check (which compares against true) reading
//     the same safe value.
//
// The families: the join queries count their optional matches to get
// comparable zeros (freeze, unfreeze, switch-over — rule 3); the
// single-query registrations project a found/not-found boolean (AddRepo,
// CreateWorkspace — rule 3); the chat test seed collapses rows between two
// expansions (rules 1 and 2). Each site carries a note naming its rule.

var migrations = []string{
	"CREATE INDEX FOR (s:Story) ON (s.id)",
	"CREATE INDEX FOR (p:Phase) ON (p.number)",
	"CREATE INDEX FOR (g:Goal) ON (g.id)",
	"CREATE INDEX FOR (l:LogEntry) ON (l.id)",
	"CREATE INDEX FOR (i:Idea) ON (i.id)",
	// Ideas lose their approval step and gain context: notes and any
	// reasoning become the context, proposed ideas become open.
	`MATCH (i:Idea) SET
		i.context = CASE
			WHEN i.reasoning IS NULL THEN coalesce(i.notes, '')
			WHEN coalesce(i.notes, '') = '' THEN i.reasoning
			ELSE i.notes + '\n\n' + i.reasoning END,
		i.state = CASE i.state WHEN 'proposed' THEN 'open' ELSE i.state END,
		i.notes = NULL, i.reasoning = NULL, i.approved_by = NULL, i.approved_at = NULL`,
	// Branches replace the release-stage flag: a flag set gives dev merging
	// into main, otherwise main alone. MERGE makes a repeat harmless. A graph
	// with no Workspace node yet is seeded by CreateWorkspace instead.
	`MATCH (w:Workspace)
		WITH w, coalesce(w.has_release_stage, false) AS release
		MERGE (m:Branch {name: 'main'})
			ON CREATE SET m.created_by = 'migration', m.created_at = toString(localdatetime()) + 'Z'
		FOREACH (_ IN CASE WHEN release THEN [1] ELSE [] END |
			MERGE (d:Branch {name: 'dev'})
				ON CREATE SET d.into = 'main', d.created_by = 'migration', d.created_at = toString(localdatetime()) + 'Z')
		SET w.has_release_stage = NULL`,
	// Every complete story names the branch it reached: merged is in the first
	// branch (the one no branch merges into), released was a merge into the
	// release branch (the one that merges nowhere) and becomes merged there,
	// deployed stays deployed in the release branch (until the next migration). A story that already
	// has a branch is left alone, so a repeat changes nothing.
	`MATCH (b:Branch)
		WITH collect(b.name) AS names, collect(b.into) AS intos,
			collect(CASE WHEN b.into IS NULL THEN b.name END) AS releases
		WITH [x IN names WHERE NOT x IN intos][0] AS first, releases[0] AS release
		MATCH (s:Story) WHERE s.status IN ['merged', 'released', 'deployed'] AND s.into IS NULL
		WITH s, s.status AS old, first, release
		SET s.into = CASE old WHEN 'merged' THEN first ELSE release END,
			s.status = CASE old WHEN 'released' THEN 'merged' ELSE old END`,
	// Released replaces deployed as the last step: a deployed story reads as
	// released, still in the branch it reached, with no release record. A
	// repeat finds no deployed story.
	"MATCH (s:Story {status: 'deployed'}) SET s.status = 'released'",
	// Every released story belongs to a release. Those released before
	// releases existed go in R-0, "Before releases", with no tag, each with a
	// log entry (a block of ids from next_log). next_release is untouched, so
	// cutting still starts at R-1. A workspace with none gets no R-0, and a
	// repeat finds none left over.
	`MATCH (w:Workspace)
		OPTIONAL MATCH (s:Story {status: 'released'}) WHERE NOT (s)-[:IN_RELEASE]->()
		WITH w, coalesce(w.next_log, 1) AS n, s ORDER BY s.rank, s.id
		WITH w, n, collect(s) AS ss, toString(localdatetime()) + 'Z' AS at
		FOREACH (_ IN CASE WHEN size(ss) > 0 THEN [1] ELSE [] END |
			SET w.next_log = n + size(ss)
			MERGE (r:Release {id: 'R-0'})
				ON CREATE SET r.version = 'Before releases', r.created_by = 'migration', r.created_at = at
			FOREACH (i IN range(0, size(ss) - 1) | FOREACH (s IN [ss[i]] |
				CREATE (s)-[:IN_RELEASE]->(r)
				CREATE (s)-[:LOGGED]->(:LogEntry {id: 'L-' + toString(n + i), at: at, actor: 'migration', kind: 'note',
					text: 'Released before releases were recorded; placed in R-0 (Before releases)'}))))`,
	// Every workspace has a repository, named after its slug ($repo) with the
	// registry's URL ($url), that holds its branches, stories and releases.
	// MERGE and the unlinked tests make a repeat link nothing. A graph with no
	// Workspace node yet is seeded by CreateWorkspace instead.
	`MATCH (w:Workspace)
		MERGE (r:Repo {name: $repo})
			ON CREATE SET r.url = $url, r.created_by = 'migration', r.created_at = toString(localdatetime()) + 'Z'
		WITH r
		OPTIONAL MATCH (b:Branch) WHERE NOT ()-[:HAS_BRANCH]->(b)
		WITH r, collect(b) AS bs
		OPTIONAL MATCH (s:Story) WHERE NOT ()-[:HOLDS]->(s)
		WITH r, bs, collect(s) AS ss
		OPTIONAL MATCH (x:Release) WHERE NOT ()-[:HAS_RELEASE]->(x)
		WITH r, bs, ss, collect(x) AS xs
		FOREACH (b IN bs | CREATE (r)-[:HAS_BRANCH]->(b))
		FOREACH (s IN ss | CREATE (r)-[:HOLDS]->(s))
		FOREACH (x IN xs | CREATE (r)-[:HAS_RELEASE]->(x))`,
	// In review, moved_by and moved_at identify the move into review.
	`MATCH (s:Story {status: 'in_review'})
		MATCH (s)-[:LOGGED]->(l:LogEntry {kind: 'status', to: 'in_review'})
		WITH s, l ORDER BY toInteger(substring(l.id, 2)) DESC
		WITH s, collect(l)[0] AS review
		SET s.moved_by = review.actor, s.moved_at = review.at`,
}

// Kind says why the board refused a request.
type Kind int

const (
	Invalid     Kind = iota + 1 // the request itself is malformed
	NotFound                    // a workspace, phase or story does not exist
	Conflict                    // the change would break a board rule
	TooLarge                    // a file is over the size limit
	Unsupported                 // a file is of a type that is not accepted
)

// Error is a refusal, with a reason fit to show the caller.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func refuse(k Kind, format string, args ...any) error {
	return &Error{Kind: k, Msg: fmt.Sprintf(format, args...)}
}

// Board is every workspace: a registry in the system graph, and one graph
// per workspace named by its slug after a fixed prefix.
type Board struct {
	db            *falkordb.FalkorDB
	system        *falkordb.Graph
	prefix        string
	onChange      func(Change)
	onAgents      func(AgentState)
	onWorkLines   func(ws, id string, lines []WorkLine)
	onSources     func(actor string, sources []Source)
	onRefusal     func(actor string, s Source)
	onChat        func(ChatEntry)
	onPause       func(actor string)
	files         *files.Store
	telegramToken string
	// heartbeats is what every agent last said, in memory only: written from
	// request handlers, read from the live feed and the pages.
	heartbeatsMu sync.Mutex
	heartbeats   map[heartbeatKey]Heartbeat
	// sending holds the program's stories whose try has only the send left,
	// under heartbeatsMu.
	sending map[[2]string]bool
	// heartbeatSeq counts the kept lines, under heartbeatsMu.
	heartbeatSeq uint64
	// finishing is held while a story finishes, from reading its lines to
	// removing them, and shared by each batch from its check to its append:
	// a batch is in what the finished story keeps, or refused.
	finishing sync.RWMutex
}

// New opens the board and brings every registered workspace's graph up to
// the current migration.
func New(db *falkordb.FalkorDB, systemGraph, workspacePrefix string) (*Board, error) {
	b := &Board{db: db, system: db.SelectGraph(systemGraph), prefix: workspacePrefix,
		heartbeats: map[heartbeatKey]Heartbeat{}}
	// A read-only query on a graph that does not exist yet is an error.
	if _, err := b.system.Query("RETURN 1", nil, nil); err != nil {
		return nil, fmt.Errorf("open system graph: %w", err)
	}
	ws, err := b.entries()
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		if err := falkor.Migrate(b.graph(w.Slug), migrations, repoParams(w.Slug, w.RepoURL)); err != nil {
			return nil, fmt.Errorf("workspace %s: %w", w.Slug, err)
		}
	}
	return b, nil
}

func (b *Board) graph(slug string) *falkordb.Graph {
	return b.db.SelectGraph(b.prefix + slug)
}

// workspace returns the graph of a registered workspace. A workspace that
// was joined into another refuses with a pointer to where its work went,
// and one being joined asks the caller to try again.
func (b *Board) workspace(slug string) (*falkordb.Graph, error) {
	res, err := b.system.ROQuery(`MATCH (e:WorkspaceEntry {slug: $slug})
		RETURN e.joined_into AS into, e.joined_repos AS repos, e.joining AS joining`,
		map[string]any{"slug": slug}, nil)
	if err != nil {
		return nil, fmt.Errorf("look up workspace: %w", err)
	}
	if !res.Next() {
		return nil, refuse(NotFound, "no workspace %q", slug)
	}
	r := res.Record()
	if into := str(r, "into"); into != "" {
		msg := fmt.Sprintf("%s was joined into %s; use workspace %s", slug, into, into)
		if rs := strs(r, "repos"); len(rs) > 0 {
			msg += " with repo " + strings.Join(rs, " or ")
		}
		return nil, &Error{Kind: NotFound, Msg: msg}
	}
	if into := str(r, "joining"); into != "" {
		return nil, refuse(Conflict, "%s is being joined into %s; try again shortly", slug, into)
	}
	return b.graph(slug), nil
}

// plainText refuses text that would not be stored exactly. The FalkorDB
// client inlines values into the query as Go-quoted literals, and FalkorDB
// does not read Go's \x and \u escapes. Only newlines, carriage returns and
// tabs, among the characters Go escapes, come back unchanged.
func plainText(fields ...string) error {
	for _, f := range fields {
		if !utf8.ValidString(f) || strings.ContainsFunc(f, escaped) {
			return refuse(Invalid, "text cannot contain control or invisible formatting characters")
		}
	}
	return nil
}

func escaped(r rune) bool {
	return !strconv.IsPrint(r) && r != '\n' && r != '\r' && r != '\t'
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// str reads an optional string column; a null reads as "".
func str(r *falkordb.Record, key string) string {
	v, _ := r.Get(key)
	s, _ := v.(string)
	return s
}

func num(r *falkordb.Record, key string) int {
	v, _ := r.Get(key)
	n, _ := v.(int64)
	return int(n)
}

func flag(r *falkordb.Record, key string) bool {
	v, _ := r.Get(key)
	b, _ := v.(bool)
	return b
}

func strs(r *falkordb.Record, key string) []string {
	v, _ := r.Get(key)
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// repoParams are what the repository migration needs: the repository's name
// and URL, which only the registry holds.
func repoParams(name, url string) map[string]any {
	return map[string]any{"repo": name, "url": orNull(url)}
}
