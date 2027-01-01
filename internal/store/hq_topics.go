package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dexianta/dxh/internal/core"
)

const hqTopicSelect = `SELECT project_root, slug, title, status, summary, next_step, decisions, open_questions,
	refs, keywords, created_at, updated_at,
	(SELECT count(*) FROM hq_entries e WHERE e.project_root = t.project_root AND e.topic_slug = t.slug),
	(SELECT json_group_array(task_id ORDER BY task_id) FROM hq_topic_tasks l WHERE l.project_root = t.project_root AND l.topic_slug = t.slug)
	FROM hq_topics t`

func scanHQTopic(row interface{ Scan(...any) error }) (core.HQTopic, error) {
	var t core.HQTopic
	var created, updated int64
	var decisions, questions, refs, keywords, tasks string
	err := row.Scan(&t.ProjectRoot, &t.Slug, &t.Title, &t.Status, &t.Summary, &t.NextStep,
		&decisions, &questions, &refs, &keywords, &created, &updated, &t.EntryCount, &tasks)
	if err != nil {
		return t, err
	}
	t.CreatedAt, t.UpdatedAt = time.Unix(0, created).UTC(), time.Unix(0, updated).UTC()
	for _, field := range []struct {
		raw string
		dst *[]string
	}{
		{decisions, &t.Decisions}, {questions, &t.OpenQuestions},
		{refs, &t.Refs}, {keywords, &t.Keywords}, {tasks, &t.TaskIDs},
	} {
		if err := json.Unmarshal([]byte(field.raw), field.dst); err != nil {
			return t, err
		}
	}
	return t, nil
}

func (s *Store) ListHQTopics(projectRoot string) ([]core.HQTopic, error) {
	rows, err := s.db.Query(hqTopicSelect+` WHERE project_root = ?
		ORDER BY CASE status WHEN 'blocked' THEN 0 WHEN 'active' THEN 1 WHEN 'parked' THEN 2 ELSE 3 END,
		updated_at DESC, slug`, projectRoot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	topics := []core.HQTopic{}
	for rows.Next() {
		t, err := scanHQTopic(rows)
		if err != nil {
			return nil, err
		}
		topics = append(topics, t)
	}
	return topics, rows.Err()
}

type hqQuerier interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

// HQTopic returns topic metadata without loading its ledger.
func (s *Store) HQTopic(projectRoot, slug string) (core.HQTopic, bool, error) {
	return getHQTopic(s.db, projectRoot, slug)
}

func getHQTopic(db hqQuerier, projectRoot, slug string) (core.HQTopic, bool, error) {
	t, err := scanHQTopic(db.QueryRow(hqTopicSelect+` WHERE project_root = ? AND slug = ?`, projectRoot, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	return t, err == nil, err
}

func (s *Store) GetHQTopic(projectRoot, slug string) (core.HQTopic, []core.HQTopicEntry, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return core.HQTopic{}, nil, false, err
	}
	defer tx.Rollback()
	t, ok, err := getHQTopic(tx, projectRoot, slug)
	if !ok || err != nil {
		return t, nil, ok, err
	}
	entries, err := listHQEntries(tx, projectRoot, slug, -1)
	return t, entries, true, err
}

func (s *Store) UpsertHQTopic(t core.HQTopic) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := upsertHQTopic(tx, t); err != nil {
		return err
	}
	return tx.Commit()
}

func upsertHQTopic(tx *sql.Tx, t core.HQTopic) error {
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = time.Now().UTC()
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = t.UpdatedAt
	}
	if t.Status == "" {
		t.Status = core.HQTopicActive
	}
	fields := [][]string{t.Decisions, t.OpenQuestions, t.Refs, t.Keywords}
	args := []any{t.ProjectRoot, t.Slug, t.Title, t.Status, t.Summary, t.NextStep}
	for _, values := range fields {
		raw, err := json.Marshal(values)
		if err != nil {
			return err
		}
		args = append(args, string(raw))
	}
	args = append(args, t.CreatedAt.UnixNano(), t.UpdatedAt.UnixNano())
	_, err := tx.Exec(`INSERT INTO hq_topics (project_root, slug, title, status, summary, next_step,
		decisions, open_questions, refs, keywords, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (project_root, slug) DO UPDATE SET title = excluded.title, status = excluded.status,
		summary = excluded.summary, next_step = excluded.next_step, decisions = excluded.decisions,
		open_questions = excluded.open_questions, refs = excluded.refs, keywords = excluded.keywords,
		updated_at = excluded.updated_at`, args...)
	if err != nil {
		return err
	}
	for _, id := range t.TaskIDs {
		if err := linkHQTopicTask(tx, t.ProjectRoot, t.Slug, id); err != nil {
			return err
		}
	}
	index := []string{t.Slug, t.Title, string(t.Status), t.Summary, t.NextStep}
	for _, values := range fields {
		index = append(index, values...)
	}
	return replaceHQSearch(tx, t.ProjectRoot, t.Slug, "topic", "", strings.Join(index, "\n"))
}

func (s *Store) DeleteHQTopic(projectRoot, slug string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`DELETE FROM hq_search_fts WHERE project_root = ? AND topic_slug = ?`,
		`DELETE FROM hq_entries WHERE project_root = ? AND topic_slug = ?`,
		`DELETE FROM hq_topics WHERE project_root = ? AND slug = ?`,
	} {
		if _, err := tx.Exec(stmt, projectRoot, slug); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func linkHQTopicTask(db sqlExecutor, projectRoot, slug, taskID string) error {
	_, err := db.Exec(`INSERT INTO hq_topic_tasks (project_root, topic_slug, task_id) VALUES (?, ?, ?)
		ON CONFLICT (project_root, topic_slug, task_id) DO NOTHING`, projectRoot, slug, taskID)
	return err
}

func (s *Store) LinkHQTopicTask(projectRoot, slug, taskID string) error {
	return linkHQTopicTask(s.db, projectRoot, slug, taskID)
}

func (s *Store) HQTopicForTask(taskID string) (projectRoot, slug string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT project_root, topic_slug FROM hq_topic_tasks WHERE task_id = ? ORDER BY rowid DESC LIMIT 1`, taskID).
		Scan(&projectRoot, &slug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	return projectRoot, slug, err == nil, err
}

func (s *Store) ListHQTopicTaskLinks(projectRoot string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT task_id, topic_slug FROM hq_topic_tasks WHERE project_root = ? ORDER BY rowid`, projectRoot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var taskID, slug string
		if err := rows.Scan(&taskID, &slug); err != nil {
			return nil, err
		}
		out[taskID] = slug
	}
	return out, rows.Err()
}

func replaceHQSearch(tx *sql.Tx, projectRoot, slug, kind string, refID any, text string) error {
	if _, err := tx.Exec(`DELETE FROM hq_search_fts WHERE project_root = ? AND topic_slug = ? AND kind = ? AND ref_id = ?`,
		projectRoot, slug, kind, refID); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO hq_search_fts (project_root, topic_slug, kind, ref_id, text) VALUES (?, ?, ?, ?, ?)`,
		projectRoot, slug, kind, refID, text)
	return err
}

func (s *Store) AddHQEntry(e core.HQTopicEntry) (core.HQTopicEntry, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return e, err
	}
	defer tx.Rollback()
	if e.TopicSlug != "" {
		var exists int
		if err := tx.QueryRow(`SELECT 1 FROM hq_topics WHERE project_root = ? AND slug = ?`, e.ProjectRoot, e.TopicSlug).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return e, fmt.Errorf("HQ topic %q not found", e.TopicSlug)
			}
			return e, err
		}
	}
	// History snapshots can be retried and cleared from more than one window.
	stampedOutcome := !e.CreatedAt.IsZero() && e.TaskID != "" && (e.Kind == "clear" || e.Kind == "worker")
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now()
	}
	e.CreatedAt = e.CreatedAt.UTC()
	if stampedOutcome {
		existing, err := scanHQEntry(tx.QueryRow(`SELECT `+hqEntryColumns+` FROM hq_entries
			WHERE project_root = ? AND task_id = ? AND kind = ? AND created_at = ? AND summary = ? AND details = ? LIMIT 1`,
			e.ProjectRoot, e.TaskID, e.Kind, e.CreatedAt.UnixNano(), e.Summary, e.Details))
		if !errors.Is(err, sql.ErrNoRows) {
			return existing, err
		}
	}
	result, err := tx.Exec(`INSERT INTO hq_entries (project_root, topic_slug, kind, task_id, actor, summary, details, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, e.ProjectRoot, e.TopicSlug, e.Kind, e.TaskID, e.Actor, e.Summary, e.Details, e.CreatedAt.UnixNano())
	if err != nil {
		return e, err
	}
	e.ID, err = result.LastInsertId()
	if err != nil {
		return e, err
	}
	if err := replaceHQSearch(tx, e.ProjectRoot, e.TopicSlug, e.Kind, e.ID, strings.Join([]string{e.Summary, e.Details, e.Actor}, "\n")); err != nil {
		return e, err
	}
	return e, tx.Commit()
}

const hqEntryColumns = `id, project_root, topic_slug, kind, task_id, actor, summary, details, created_at`

func scanHQEntry(row interface{ Scan(...any) error }) (core.HQTopicEntry, error) {
	var e core.HQTopicEntry
	var created int64
	err := row.Scan(&e.ID, &e.ProjectRoot, &e.TopicSlug, &e.Kind, &e.TaskID, &e.Actor, &e.Summary, &e.Details, &created)
	e.CreatedAt = time.Unix(0, created).UTC()
	return e, err
}

// An empty slug selects the general ledger. A non-positive limit reads all entries.
func (s *Store) ListHQEntries(projectRoot, topicSlug string, limit int) ([]core.HQTopicEntry, error) {
	return listHQEntries(s.db, projectRoot, topicSlug, limit)
}

func listHQEntries(db hqQuerier, projectRoot, topicSlug string, limit int) ([]core.HQTopicEntry, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := db.Query(`SELECT `+hqEntryColumns+` FROM hq_entries WHERE project_root = ? AND topic_slug = ?
		ORDER BY created_at DESC, id DESC LIMIT ?`, projectRoot, topicSlug, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []core.HQTopicEntry{}
	for rows.Next() {
		e, err := scanHQEntry(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func hqMatchQuery(query string) string {
	var terms []string
	for _, word := range strings.Fields(query) {
		if strings.ContainsAny(word, "\x00") {
			return ""
		}
		if strings.IndexFunc(word, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) >= 0 {
			terms = append(terms, `"`+strings.ReplaceAll(word, `"`, `""`)+`"*`)
		}
	}
	return strings.Join(terms, " ")
}

func (s *Store) SearchHQ(projectRoot, query string, limit int) ([]core.HQSearchHit, error) {
	if limit <= 0 {
		limit = 20
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return []core.HQSearchHit{}, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if fts := hqMatchQuery(query); fts != "" {
		hits, err := searchHQMatches(tx, projectRoot, fts, limit, true)
		if err == nil && len(hits) > 0 {
			return hits, nil
		}
	}
	literal := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(query)
	return searchHQMatches(tx, projectRoot, "%"+literal+"%", limit, false)
}

const hqSearchEntriesPerTopic = 20

// Rank the topics by their first hit, then return a bounded set of entry
// references in rank order. Keep the topic's own match separate from its entries.
func searchHQMatches(tx *sql.Tx, root, query string, limit int, fts bool) ([]core.HQSearchHit, error) {
	predicate, score := "text LIKE ? ESCAPE '\\'", "0"
	if fts {
		predicate, score = "hq_search_fts MATCH ?", "rank"
	}
	rows, err := tx.Query(`WITH matches AS MATERIALIZED (
        SELECT topic_slug, kind='topic' AS is_topic, ref_id, rowid AS rid, `+score+` AS score
        FROM hq_search_fts WHERE project_root=? AND `+predicate+`
    ), ranked AS (
        SELECT *, row_number() OVER (ORDER BY score,rid DESC) AS pos,
            row_number() OVER (PARTITION BY topic_slug,is_topic ORDER BY score,rid DESC) AS n
        FROM matches
    ), selected AS (
        SELECT topic_slug,min(pos) AS first FROM ranked GROUP BY topic_slug
        HAVING topic_slug='' OR EXISTS (
            SELECT 1 FROM hq_topics t WHERE t.project_root=? AND t.slug=ranked.topic_slug
        )
        ORDER BY first LIMIT ?
    )
    SELECT topic_slug,is_topic,ref_id,n FROM selected JOIN ranked USING(topic_slug)
    WHERE n<=? ORDER BY first,pos`, root, query, root, limit, hqSearchEntriesPerTopic+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits := []core.HQSearchHit{}
	positions := map[string]int{}
	var slugs []string
	var ids []int64
	truncated := map[string]bool{}
	for rows.Next() {
		var slug, ref string
		var topic bool
		var n int
		if err := rows.Scan(&slug, &topic, &ref, &n); err != nil {
			return nil, err
		}
		pos, ok := positions[slug]
		if !ok {
			pos = len(hits)
			positions[slug] = pos
			slugs = append(slugs, slug)
			hits = append(hits, core.HQSearchHit{Topic: core.HQTopic{ProjectRoot: root, Slug: slug, Title: "General"}, MatchNote: "Ledger entries matched"})
		}
		if topic {
			hits[pos].MatchNote = "Topic matched"
			continue
		}
		if n > hqSearchEntriesPerTopic {
			truncated[slug] = true
			continue
		}
		id, err := strconv.ParseInt(ref, 10, 64)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(hits) == 0 {
		return hits, err
	}
	for slug := range truncated {
		hits[positions[slug]].MatchNote += fmt.Sprintf(" (first %d entries)", hqSearchEntriesPerTopic)
	}

	// Two batch reads regardless of the number of topics and matching entries.
	keys, _ := json.Marshal(slugs)
	topics, err := tx.Query(hqTopicSelect+` WHERE project_root=? AND slug IN (SELECT value FROM json_each(?))`, root, string(keys))
	if err != nil {
		return nil, err
	}
	defer topics.Close()
	for topics.Next() {
		t, err := scanHQTopic(topics)
		if err != nil {
			return nil, err
		}
		hits[positions[t.Slug]].Topic = t
	}
	if err := topics.Err(); err != nil || len(ids) == 0 {
		return hits, err
	}
	refs, _ := json.Marshal(ids)
	entries, err := tx.Query(`WITH wanted AS (SELECT key AS ord,value AS entry_id FROM json_each(?))
        SELECT `+hqEntryColumns+` FROM wanted JOIN hq_entries ON id=entry_id WHERE project_root=? ORDER BY ord`, string(refs), root)
	if err != nil {
		return nil, err
	}
	defer entries.Close()
	for entries.Next() {
		e, err := scanHQEntry(entries)
		if err != nil {
			return nil, err
		}
		if pos, ok := positions[e.TopicSlug]; ok {
			hits[pos].Entries = append(hits[pos].Entries, e)
		}
	}
	return hits, entries.Err()
}
