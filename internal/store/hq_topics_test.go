package store

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestHQTopicPersistenceAndOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "topics.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	at := time.Now().UTC().Truncate(time.Second)
	for i, status := range []core.HQTopicStatus{core.HQTopicParked, core.HQTopicActive, core.HQTopicBlocked, core.HQTopicDone} {
		if err := db.UpsertHQTopic(core.HQTopic{
			ProjectRoot: "/project", Slug: string(status), Title: "Title", Status: status,
			Decisions: []string{"keep one"}, OpenQuestions: []string{"which mode?"},
			Refs: []string{"docs/decision.md"}, Keywords: []string{"import"},
			CreatedAt: at, UpdatedAt: at.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"t-2", "t-1", "t-1"} {
		if err := db.LinkHQTopicTask("/project", "active", id); err != nil {
			t.Fatal(err)
		}
	}
	first, err := db.AddHQEntry(core.HQTopicEntry{ProjectRoot: "/project", TopicSlug: "active", Kind: "note", Summary: "old", CreatedAt: at})
	if err != nil || first.ID == 0 {
		t.Fatal(first, err)
	}
	second, err := db.AddHQEntry(core.HQTopicEntry{ProjectRoot: "/project", TopicSlug: "active", Kind: "milestone", Summary: "new", CreatedAt: at.Add(time.Minute)})
	if err != nil || second.ID <= first.ID {
		t.Fatal(second, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	topics, err := db.ListHQTopics("/project")
	if err != nil || len(topics) != 4 {
		t.Fatal(topics, err)
	}
	for i, slug := range []string{"blocked", "active", "parked", "done"} {
		if topics[i].Slug != slug {
			t.Fatalf("topic %d has slug %q, want %q", i, topics[i].Slug, slug)
		}
	}
	topic, entries, ok, err := db.GetHQTopic("/project", "active")
	if err != nil || !ok || topic.EntryCount != 2 || !reflect.DeepEqual(topic.TaskIDs, []string{"t-1", "t-2"}) ||
		!reflect.DeepEqual(entries, []core.HQTopicEntry{second, first}) || !topic.CreatedAt.Equal(at) ||
		len(topic.Decisions)+len(topic.OpenQuestions)+len(topic.Refs)+len(topic.Keywords) != 4 {
		t.Fatal(topic, entries, ok, err)
	}
	if entries, err := db.ListHQEntries("/project", "active", 1); err != nil || len(entries) != 1 || entries[0] != second {
		t.Fatal(entries, err)
	}
	if root, slug, ok, err := db.HQTopicForTask("t-1"); err != nil || !ok || root != "/project" || slug != "active" {
		t.Fatal(root, slug, ok, err)
	}
	if links, err := db.ListHQTopicTaskLinks("/project"); err != nil || links["t-1"] != "active" || len(links) != 2 {
		t.Fatal(links, err)
	}
	if err := db.DeleteHQTopic("/project", "active"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := db.GetHQTopic("/project", "active"); err != nil || ok {
		t.Fatal(ok, err)
	}
	if _, _, ok, err := db.HQTopicForTask("t-1"); err != nil || ok {
		t.Fatal(ok, err)
	}
	if entries, err := db.ListHQEntries("/project", "active", 0); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestHQSearchPunctuationAndSync(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, root := range []string{"/one", "/two"} {
		if err := db.UpsertHQTopic(core.HQTopic{ProjectRoot: root, Slug: "auth-oauth", Title: "Release",
			Summary: "Review v0.6.12", NextStep: "corvus", Keywords: []string{"zebra"}, Refs: []string{"ref/legacy"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range []core.HQTopicEntry{
		{ProjectRoot: "/one", TopicSlug: "auth-oauth", Kind: "decision", Actor: "Finch", Summary: "Ship v0.6.12", Details: "Run /hq then confirm 100%"},
		{ProjectRoot: "/one", TopicSlug: "auth-oauth", Kind: "note", Summary: "Tag v0.6.12"},
		{ProjectRoot: "/one", Kind: "handoff", Summary: "General v0.6.12 notes"},
	} {
		if _, err := db.AddHQEntry(entry); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		query string
		want  int
	}{{"v0.6.12", 2}, {"/hq", 1}, {"auth-oauth", 1}, {`"auth-oauth"`, 1}, {"auth-oa", 1},
		{"review v0.6.12", 1}, {"Finch", 1}, {"corvus", 1}, {"zebra", 1}, {"ref/legacy", 1},
		{"%", 1}, {"_", 0}, {"- )", 0}, {"missing", 0}} {
		t.Run(tt.query, func(t *testing.T) {
			hits, err := db.SearchHQ("/one", tt.query, 10)
			if err != nil || len(hits) != tt.want {
				t.Fatalf("hits = %#v, err = %v, want %d", hits, err, tt.want)
			}
			for _, hit := range hits {
				if hit.Topic.ProjectRoot != "/one" || hit.MatchNote == "" {
					t.Fatal(hit)
				}
			}
		})
	}
	hits, err := db.SearchHQ("/one", "v0.6.12", 10)
	if err != nil {
		t.Fatal(err)
	}
	counts := make(map[string]int)
	for _, hit := range hits {
		counts[hit.Topic.Slug] = len(hit.Entries)
		if hit.Topic.Slug == "" && hit.Topic.Title != "General" {
			t.Fatal(hit)
		}
	}
	if !reflect.DeepEqual(counts, map[string]int{"auth-oauth": 2, "": 1}) {
		t.Fatal(counts)
	}
	if hits, err := db.SearchHQ("/one", "v0.6.12", 1); err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	if err := db.UpsertHQTopic(core.HQTopic{ProjectRoot: "/one", Slug: "auth-oauth", Title: "Renamed", Summary: "Magpie"}); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]int{"corvus": 0, "magpie": 1, "Finch": 1} {
		if hits, err := db.SearchHQ("/one", query, 10); err != nil || len(hits) != want {
			t.Fatal(query, hits, err)
		}
	}
	if err := db.DeleteHQTopic("/one", "auth-oauth"); err != nil {
		t.Fatal(err)
	}
	if hits, err := db.SearchHQ("/one", "Finch", 10); err != nil || len(hits) != 0 {
		t.Fatal(hits, err)
	}
	if hits, err := db.SearchHQ("/two", "corvus", 10); err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
}

func TestHQTopicAndSearchUpdateAreAtomic(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	topic := core.HQTopic{ProjectRoot: "/project", Slug: "test", Title: "Original"}
	if err := db.UpsertHQTopic(topic); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("DROP TABLE hq_search_fts"); err != nil {
		t.Fatal(err)
	}
	topic.Title = "Changed"
	topic.TaskIDs = []string{"t-1"}
	if err := db.UpsertHQTopic(topic); err == nil {
		t.Fatal("expected index write to fail")
	}
	if topic, ok, err := db.HQTopic("/project", "test"); err != nil || !ok || topic.Title != "Original" || len(topic.TaskIDs) != 0 {
		t.Fatal(topic, ok, err)
	}
	if _, err := db.AddHQEntry(core.HQTopicEntry{ProjectRoot: "/project", TopicSlug: "test", Kind: "note", Summary: "New entry"}); err == nil {
		t.Fatal("expected entry index write to fail")
	}
	if entries, err := db.ListHQEntries("/project", "test", 0); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestHQSearchBoundsEntriesPerTopic(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := 0; i < hqSearchEntriesPerTopic+5; i++ {
		if _, err := db.AddHQEntry(core.HQTopicEntry{ProjectRoot: "/one", Kind: "note", Summary: "common % " + time.Unix(int64(i), 0).String()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []string{"common", "%"} {
		hits, err := db.SearchHQ("/one", query, 1)
		if err != nil || len(hits) != 1 || len(hits[0].Entries) != hqSearchEntriesPerTopic || hits[0].Entries[0].ID != hqSearchEntriesPerTopic+5 {
			t.Fatalf("%s: %v %v", query, hits, err)
		}
	}
}

func TestHQSearchFallsBackOnFTSError(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.UpsertHQTopic(core.HQTopic{ProjectRoot: "/one", Slug: "finch", Title: "Finch"}); err != nil {
		t.Fatal(err)
	}
	// Fail ranked MATCH queries while keeping literal reads of the index usable.
	if _, err := db.db.Exec("INSERT INTO hq_search_fts(hq_search_fts, rank) VALUES('rank', 'missing_rank()')"); err != nil {
		t.Fatal(err)
	}
	hits, err := db.SearchHQ("/one", "Finch", 1)
	if err != nil || len(hits) != 1 || hits[0].Topic.Slug != "finch" {
		t.Fatalf("literal fallback: %+v, %v", hits, err)
	}
}

func TestHQSearchSkipsStaleSlugsBeforeLimit(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.AddHQEntry(core.HQTopicEntry{ProjectRoot: "/one", Kind: "note", Summary: "Finch %"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertHQTopic(core.HQTopic{ProjectRoot: "/two", Slug: "stale", Title: "Finch %"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`INSERT INTO hq_search_fts(project_root, topic_slug, kind, ref_id, text)
		VALUES('/one', 'stale', 'topic', 'stale', 'Finch %')`); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"Finch", "%"} {
		hits, err := db.SearchHQ("/one", query, 1)
		if err != nil || len(hits) != 1 || hits[0].Topic.Slug != "" || hits[0].Topic.Title != "General" || len(hits[0].Entries) != 1 {
			t.Fatalf("%q: %+v, %v", query, hits, err)
		}
	}
}
