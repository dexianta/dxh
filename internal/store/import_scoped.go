package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

// Before 0.3.0 a `dxh .` window kept its own database under <db dir>/scoped/<name>/. The dxh
// server brings those over into the main database once (docs/server.md §9). The transcripts
// on disk stay the truth for what a session said; what comes over is what only dxh knew:
// sessions the main database never saw, their parent links, what was last seen and pinned, and
// notes. Settings, the phone link, peers and interrupted work stay behind.

// scopedImportKey is the app_settings key that marks a scoped database as brought over.
const scopedImportKey = "scoped_import:"

// ScopedImport is what ImportScoped did with one scoped database.
type ScopedImport struct {
	Merged  int `json:"merged"`  // sessions the main database already had, by harness and native id
	Added   int `json:"added"`   // sessions it didn't, brought over with their runs
	Skipped int `json:"skipped"` // never-started sessions with nothing to keep
	Meta    int `json:"meta"`    // seen, pinned and archived marks
	Notes   int `json:"notes"`   // notes and parked discussions, and a note for each other name
	Paused  int `json:"paused"`  // turns and background work it had paused or lost, to pick back up
	Revived int `json:"revived"` // sessions killed here but used in the `dxh .` window since, brought back
}

// scopedMark is what the mark records about a brought-over scoped database.
type scopedMark struct {
	At    string `json:"at"`
	Files string `json:"files"` // the scoped database's files as they were (ImportScoped's sig)
	ScopedImport
	// Journal lists, per journal setting, the entries seen in the scoped database so far (see
	// journalEntry), so an import run again doesn't bring back work picked up since.
	Journal map[string][]string `json:"journal,omitempty"`
}

// ScopedImported reports whether the scoped database called name has been brought over as its
// files are now (sig, as given to ImportScoped). Files changed since, by an older dxh that
// still opens it, mean it should come over again.
func (s *Store) ScopedImported(name, sig string) (bool, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, scopedImportKey+name).Scan(&raw)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var m scopedMark
	_ = json.Unmarshal([]byte(raw), &m)
	return m.Files == sig, nil
}

// journalKeys are the settings holding work a dxh paused (a reload, a quit) or lost (a crash)
// and picks back up at its next start, as JSON objects keyed by session id. They come over
// keyed by where each session ends up.
var journalKeys = []string{"interrupted_work", "inflight_work"}

// SnapshotFile copies the SQLite database at src to dst (which must not exist) through a
// read-only connection, with what its write-ahead log holds and nothing migrated or changed in
// src. VACUUM INTO reads a consistent snapshot even while another process writes.
func SnapshotFile(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: src}).EscapedPath()+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(`VACUUM INTO ?`, dst); err != nil {
		return fmt.Errorf("snapshot %s: %w", src, err)
	}
	return nil
}

// Snapshot copies this database to dst (which must not exist), as SnapshotFile does.
func (s *Store) Snapshot(dst string) error {
	if _, err := s.db.Exec(`VACUUM INTO ?`, dst); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	return nil
}

// ImportScoped merges the scoped database copy at path, already opened once with Open so its
// schema is current, into this one, and marks name as brought over with sig (describing the
// scoped database's files), all in one transaction: a failure leaves this database as it was.
// A name already marked with the same sig is left alone; running again is harmless.
//
//   - A session this database already has (any of its runs matches by harness and native id)
//     keeps everything here; when the scoped one had another name the user gave it, a note says
//     so.
//   - Any other session comes over with its runs, its parent link mapped to whichever session
//     here it now is. Its events don't: opening it reads its transcript. A session that never
//     started comes over only if it holds a handoff waiting for its first turn.
//   - Seen and pinned marks merge by session key, keeping the latest seen and either pin.
//   - Notes and parked discussions come over, pointing at the sessions here.
//   - Work it had paused or lost, to pick back up at the next start, joins this database's
//     (what this one already has for a session wins).
func (s *Store) ImportScoped(path, name, sig string, now time.Time) (ScopedImport, error) {
	var out ScopedImport
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return out, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS sc`, path); err != nil {
		return out, fmt.Errorf("attach %s: %w", path, err)
	}
	defer conn.ExecContext(ctx, `DETACH DATABASE sc`)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()

	var raw string
	var prev scopedMark
	switch err := tx.QueryRow(`SELECT value FROM main.app_settings WHERE key = ?`, scopedImportKey+name).Scan(&raw); {
	case err == sql.ErrNoRows:
	case err != nil:
		return out, err
	default:
		if json.Unmarshal([]byte(raw), &prev) == nil && prev.Files == sig {
			return out, nil
		}
	}
	cols := map[string][]string{}
	for _, table := range []string{"tasks", "runs", "parked_items"} {
		if cols[table], err = sharedColumns(tx, table); err != nil {
			return out, err
		}
	}

	type scopedTask struct {
		id, parent, name, harness, handoff string
		custom, archived                   bool
		updated                            int64       // unix nanoseconds
		natives                            [][2]string // harness, native id
	}
	var tasks []*scopedTask
	rows, err := tx.Query(`SELECT id, parent_task_id, name, custom_name, active_harness, pending_handoff, archived, updated_at FROM sc.tasks ORDER BY created_at`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		t := &scopedTask{}
		var custom, archived int
		if err := rows.Scan(&t.id, &t.parent, &t.name, &custom, &t.harness, &t.handoff, &archived, &t.updated); err != nil {
			rows.Close()
			return out, err
		}
		t.custom, t.archived = custom != 0, archived != 0
		tasks = append(tasks, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	for _, t := range tasks {
		rs, err := tx.Query(`SELECT harness, native_session_id FROM sc.runs WHERE task_id = ? AND native_session_id <> '' ORDER BY updated_at DESC`, t.id)
		if err != nil {
			return out, err
		}
		for rs.Next() {
			var h, n string
			if err := rs.Scan(&h, &n); err != nil {
				rs.Close()
				return out, err
			}
			t.natives = append(t.natives, [2]string{h, n})
		}
		rs.Close()
	}

	// Where each scoped session ends up here: an existing one, or itself under a free id.
	mapped := map[string]string{}
	var added []*scopedTask
	for _, t := range tasks {
		match := ""
		// The same id is the same session: brought over before, if this runs again.
		if err := tx.QueryRow(`SELECT id FROM main.tasks WHERE id = ?`, t.id).Scan(&match); err != nil && err != sql.ErrNoRows {
			return out, err
		}
		for _, hn := range t.natives {
			if match != "" {
				break
			}
			err := tx.QueryRow(`SELECT task_id FROM main.runs WHERE harness = ? AND native_session_id = ? ORDER BY updated_at DESC LIMIT 1`, hn[0], hn[1]).Scan(&match)
			if err == nil {
				break
			}
			if err != sql.ErrNoRows {
				return out, err
			}
		}
		switch {
		case match != "":
			mapped[t.id] = match
			out.Merged++
			// Killed here, then used in the `dxh .` window: as discovery shows a killed session
			// again once it has news, it comes back, or its paused work, notes and sub-agents
			// would land on a session nothing shows. Killed after, it stays killed.
			if !t.archived {
				res, err := tx.Exec(`UPDATE main.tasks SET archived = 0 WHERE id = ? AND archived = 1 AND updated_at < ?`, match, t.updated)
				if err != nil {
					return out, err
				}
				out.Revived += affected(res)
			}
			var here string
			var hereCustom int
			var cwd, harness, native string
			if err := tx.QueryRow(`SELECT t.name, t.custom_name, t.cwd, t.active_harness, COALESCE(r.native_session_id, '')
				FROM main.tasks t LEFT JOIN main.runs r ON r.id = t.active_run_id WHERE t.id = ?`, match).
				Scan(&here, &hereCustom, &cwd, &harness, &native); err != nil {
				return out, err
			}
			if t.custom && strings.TrimSpace(t.name) != "" && t.name != here {
				text := fmt.Sprintf("In a `dxh .` window this session was named “%s”.", t.name)
				res, err := tx.Exec(`INSERT INTO main.parked_items
					(id, kind, title, note, cwd, source_harness, source_task_id, source_native_id, source_title, content, created_at, updated_at)
					VALUES (?, 'note', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
					"nt-scoped-"+name+"-"+t.id, "Also named “"+t.name+"”", text, cwd, harness, match, native, here, text,
					now.UnixNano(), now.UnixNano())
				if err != nil {
					return out, err
				}
				out.Notes += affected(res)
			}
		case len(t.natives) == 0 && strings.TrimSpace(t.handoff) == "":
			out.Skipped++
		default:
			id, err := freeID(tx, "tasks", t.id, "t")
			if err != nil {
				return out, err
			}
			mapped[t.id] = id
			added = append(added, t)
		}
	}
	for _, t := range added {
		id := mapped[t.id]
		if _, err := copyRows(tx, "tasks", cols["tasks"], false, map[string]any{"id": id, "parent_task_id": ""}, "id = ?", t.id); err != nil {
			return out, fmt.Errorf("bring over session %s: %w", t.id, err)
		}
		rs, err := tx.Query(`SELECT id FROM sc.runs WHERE task_id = ?`, t.id)
		if err != nil {
			return out, err
		}
		var runIDs []string
		for rs.Next() {
			var r string
			if err := rs.Scan(&r); err != nil {
				rs.Close()
				return out, err
			}
			runIDs = append(runIDs, r)
		}
		rs.Close()
		for _, r := range runIDs {
			rid, err := freeID(tx, "runs", r, "r")
			if err != nil {
				return out, err
			}
			if _, err := copyRows(tx, "runs", cols["runs"], false, map[string]any{"id": rid, "task_id": id}, "id = ?", r); err != nil {
				return out, fmt.Errorf("bring over run %s: %w", r, err)
			}
			if rid != r {
				if _, err := tx.Exec(`UPDATE main.tasks SET active_run_id = ? WHERE id = ? AND active_run_id = ?`, rid, id, r); err != nil {
					return out, err
				}
			}
		}
		parent := ""
		if t.parent != "" {
			if p, ok := mapped[t.parent]; ok {
				parent = p
			} else if err := tx.QueryRow(`SELECT id FROM main.tasks WHERE id = ?`, t.parent).Scan(&parent); err != nil && err != sql.ErrNoRows {
				return out, err
			}
		}
		if parent != "" {
			if _, err := tx.Exec(`UPDATE main.tasks SET parent_task_id = ? WHERE id = ?`, parent, id); err != nil {
				return out, err
			}
		}
		out.Added++
	}

	res, err := tx.Exec(`INSERT INTO main.session_meta (session_key, last_seen_at, pinned, archived_at, marked_unread, question_dismissed_at)
		SELECT session_key, last_seen_at, pinned, archived_at, marked_unread, question_dismissed_at FROM sc.session_meta WHERE true
		ON CONFLICT(session_key) DO UPDATE SET
			last_seen_at = max(last_seen_at, excluded.last_seen_at),
			pinned = max(pinned, excluded.pinned),
			question_dismissed_at = max(question_dismissed_at, excluded.question_dismissed_at)`)
	if err != nil {
		return out, fmt.Errorf("merge seen and pinned marks: %w", err)
	}
	out.Meta = affected(res)

	type parked struct{ id, source string }
	var items []parked
	ps, err := tx.Query(`SELECT id, source_task_id FROM sc.parked_items`)
	if err != nil {
		return out, err
	}
	for ps.Next() {
		var p parked
		if err := ps.Scan(&p.id, &p.source); err != nil {
			ps.Close()
			return out, err
		}
		items = append(items, p)
	}
	ps.Close()
	for _, p := range items {
		n, err := copyRows(tx, "parked_items", cols["parked_items"], true, map[string]any{"source_task_id": mapped[p.source]}, "id = ?", p.id)
		if err != nil {
			return out, fmt.Errorf("bring over note %s: %w", p.id, err)
		}
		out.Notes += n
	}

	seen := map[string][]string{}
	for _, key := range journalKeys {
		n, all, err := mergeJournal(tx, key, mapped, prev.Journal[key], now)
		if err != nil {
			return out, fmt.Errorf("bring over %s: %w", key, err)
		}
		out.Paused += n
		if len(all) > 0 {
			seen[key] = all
		}
	}

	summary, _ := json.Marshal(scopedMark{At: now.UTC().Format(time.RFC3339), Files: sig, ScopedImport: out, Journal: seen})
	if err := setSetting(tx, scopedImportKey+name, string(summary), now); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// journalEntry names one entry of a journal setting by its session and contents.
func journalEntry(id string, rec json.RawMessage) string {
	sum := sha256.Sum256(append([]byte(id+"\x00"), rec...))
	return hex.EncodeToString(sum[:8])
}

// mergeJournal adds sc's entries of the journal setting key, for the sessions that came over or
// were matched (mapped), to main's under their ids here. An entry main has for a session wins,
// and one an earlier import saw (seen) is left: main has picked it back up since, and the
// scoped database, which nothing writes now, still has it. It returns how many it added, and
// every entry seen so far.
func mergeJournal(tx *sql.Tx, key string, mapped map[string]string, seen []string, now time.Time) (int, []string, error) {
	read := func(schema string) (map[string]json.RawMessage, error) {
		var raw string
		err := tx.QueryRow(`SELECT value FROM `+schema+`.app_settings WHERE key = ?`, key).Scan(&raw)
		if err == sql.ErrNoRows || err == nil && strings.TrimSpace(raw) == "" {
			return map[string]json.RawMessage{}, nil
		}
		if err != nil {
			return nil, err
		}
		recs := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(raw), &recs); err != nil {
			return nil, err
		}
		return recs, nil
	}
	from, err := read("sc")
	if err != nil || len(from) == 0 {
		return 0, seen, err
	}
	into, err := read("main")
	if err != nil {
		return 0, nil, err
	}
	all := slices.Clone(seen)
	added := 0
	for id, rec := range from {
		entry := journalEntry(id, rec)
		if slices.Contains(seen, entry) {
			continue
		}
		all = append(all, entry)
		here, ok := mapped[id]
		if !ok {
			continue // a session left behind
		}
		if _, has := into[here]; has {
			continue
		}
		into[here] = rec
		added++
	}
	slices.Sort(all)
	if added == 0 {
		return 0, all, nil
	}
	b, err := json.Marshal(into)
	if err != nil {
		return 0, nil, err
	}
	return added, all, setSetting(tx, key, string(b), now)
}

func setSetting(tx *sql.Tx, key, value string, now time.Time) error {
	_, err := tx.Exec(`INSERT INTO main.app_settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, value, now.UnixNano())
	return err
}

// sharedColumns lists the columns table has in both main and sc, in main's order.
func sharedColumns(tx *sql.Tx, table string) ([]string, error) {
	list := func(schema string) ([]string, error) {
		rows, err := tx.Query(`SELECT name FROM pragma_table_info(?, ?)`, table, schema)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, rows.Err()
	}
	mainCols, err := list("main")
	if err != nil {
		return nil, err
	}
	scCols, err := list("sc")
	if err != nil {
		return nil, err
	}
	in := map[string]bool{}
	for _, c := range scCols {
		in[c] = true
	}
	var out []string
	for _, c := range mainCols {
		if in[c] {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no columns in common", table)
	}
	return out, nil
}

// copyRows inserts sc.table's rows matching where into main.table by column name, with the
// columns in set given those values instead. ignore skips rows whose key is already here.
func copyRows(tx *sql.Tx, table string, cols []string, ignore bool, set map[string]any, where string, whereArgs ...any) (int, error) {
	names := make([]string, len(cols))
	exprs := make([]string, len(cols))
	var args []any
	for i, c := range cols {
		names[i] = `"` + c + `"`
		if v, ok := set[c]; ok {
			exprs[i] = "?"
			args = append(args, v)
		} else {
			exprs[i] = names[i]
		}
	}
	verb := "INSERT"
	if ignore {
		verb = "INSERT OR IGNORE"
	}
	q := fmt.Sprintf(`%s INTO main.%s (%s) SELECT %s FROM sc.%s WHERE %s`,
		verb, table, strings.Join(names, ", "), strings.Join(exprs, ", "), table, where)
	res, err := tx.Exec(q, append(args, whereArgs...)...)
	if err != nil {
		return 0, err
	}
	return affected(res), nil
}

// freeID is id if main.table doesn't have it yet, else a new one with prefix.
func freeID(tx *sql.Tx, table, id, prefix string) (string, error) {
	for {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM main.`+table+` WHERE id = ?`, id).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return id, nil
		}
		var b [6]byte
		_, _ = rand.Read(b[:])
		id = fmt.Sprintf("%s_%x", prefix, b)
	}
}

func affected(res sql.Result) int {
	n, _ := res.RowsAffected()
	return int(n)
}
