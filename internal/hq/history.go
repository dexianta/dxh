package hq

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

type Record struct {
	ID, Name, Request, Result string
	At                        time.Time
}

func recordPrefix(root string) string { return "hq.history." + root + "." }

const historyPreviousPrefix = "hq.history.previous."

type TopicStore interface {
	AddHQEntry(core.HQTopicEntry) (core.HQTopicEntry, error)
	ListHQTopics(projectRoot string) []core.HQTopic
}

func excerpt(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, core.OneLine(s, 320))
}

func CanClear(s manager.TaskSnapshot) bool {
	return s.HQTurnComplete()
}

// Clear saves completed work before returning view-local cutoffs. The original
// transcript and pending decisions are never changed.
func Clear(m Store, snap manager.TaskSnapshot, workers []manager.TaskSnapshot, previous map[string]time.Time) (map[string]time.Time, error) {
	if snap.Task.ParentTaskID != "" {
		return nil, fmt.Errorf("clear from the top-level thread")
	}
	return saveClear(m, snap, workers, previous, CanClear(snap))
}

func saveClear(m Store, snap manager.TaskSnapshot, workers []manager.TaskSnapshot, previous map[string]time.Time, saveThread bool) (map[string]time.Time, error) {
	root := snap.Task.ID
	now := time.Now().UTC()
	var records []Record
	hidden := map[string]time.Time{}
	if saveThread {
		// Cut at the snapshot boundary. New messages may already have arrived
		// by the time the client saves these excerpts.
		cutoff := snap.LastMessageAt
		var turn *Record
		for _, item := range snap.Timeline {
			if !item.Timestamp.After(previous[root]) {
				continue
			}
			if item.Timestamp.After(cutoff) {
				cutoff = item.Timestamp
			}
			switch item.Kind {
			case "user":
				request := excerpt(discover.CleanUserPrompt(item.Text))
				turn = nil
				if request == "" {
					continue
				}
				records = append(records, Record{ID: root, Name: excerpt(snap.Task.Name), At: item.Timestamp, Request: request})
				turn = &records[len(records)-1]
			case "assistant":
				if turn != nil {
					turn.Result = excerpt(item.Text)
				}
			}
		}
		hidden[root] = cutoff
	}
	for _, s := range workers {
		if s.Task.Archived || !CanClear(s) {
			continue
		}
		if at, ok := previous[s.Task.ID]; ok && !s.LastMessageAt.After(at) {
			continue
		}
		result := s.LastAssistant
		if result == "" {
			result = s.Summary
		}
		records = append(records, Record{ID: s.Task.ID, Name: excerpt(s.Task.Name), At: s.LastMessageAt, Request: excerpt(discover.CleanUserPrompt(s.LastUser)), Result: excerpt(result)})
		hidden[s.Task.ID] = s.LastMessageAt
	}
	if len(records) == 0 {
		return nil, nil
	}
	if topics, ok := m.(TopicStore); ok && strings.TrimSpace(snap.Task.Cwd) != "" {
		if err := recordTopicOutcomes(topics, ProjectRoot(snap.Task.Cwd), root, records); err != nil {
			return nil, fmt.Errorf("could not save Topic history: %w", err)
		}
	}
	raw, err := json.Marshal(records)
	if err == nil {
		err = m.SaveSetting(fmt.Sprintf("%s%d", recordPrefix(root), now.UnixNano()), string(raw))
	}
	if err != nil {
		return nil, fmt.Errorf("could not save thread history: %w", err)
	}
	return hidden, nil
}

func recordTopicOutcomes(m TopicStore, root, rootID string, records []Record) error {
	links := make(map[string]string)
	for _, topic := range m.ListHQTopics(root) {
		for _, id := range topic.TaskIDs {
			links[id] = topic.Slug
		}
	}
	lookup, hasLookup := m.(interface {
		HQTopicForTask(taskID string) (projectRoot, slug string, ok bool)
	})
	type topicLink struct{ project, slug string }
	byTask := make(map[string]topicLink)
	for _, record := range records {
		link, checked := byTask[record.ID]
		if !checked {
			link = topicLink{project: root, slug: links[record.ID]}
			if hasLookup {
				if project, slug, ok := lookup.HQTopicForTask(record.ID); ok {
					link = topicLink{project: project, slug: slug}
				}
			}
			byTask[record.ID] = link
		}
		if link.slug == "" {
			continue
		}
		summary, details := record.Result, record.Request
		if summary == "" {
			summary, details = details, ""
		}
		if summary == "" {
			continue
		}
		entry := core.HQTopicEntry{ProjectRoot: link.project, TopicSlug: link.slug, Kind: "clear", TaskID: record.ID,
			Actor: record.Name, Summary: summary, Details: details, CreatedAt: record.At}
		if record.ID != rootID {
			entry.Kind = "worker"
		}
		if _, err := m.AddHQEntry(entry); err != nil {
			return err
		}
	}
	return nil
}

func historyKeys(m Store, root string) []string {
	var keys []string
	seen := make(map[string]bool)
	for root != "" && !seen[root] {
		seen[root] = true
		keys = append(keys, m.SettingKeysWithPrefix(recordPrefix(root))...)
		keys = append(keys, m.SettingKeysWithPrefix("desk.history."+root+".")...)
		root = m.Setting(historyPreviousPrefix + root)
	}
	return keys
}

func HasHistory(m Store, root string) bool {
	return len(historyKeys(m, root)) > 0
}

func History(m Store, root string) ([]Record, error) {
	var records []Record
	seen := make(map[Record]bool)
	keys := historyKeys(m, root)
	for _, key := range keys {
		var batch []Record
		if err := json.Unmarshal([]byte(m.Setting(key)), &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			r.At = r.At.UTC()
			if !seen[r] {
				records = append(records, r)
				seen[r] = true
			}
		}
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].At.After(records[j].At) })
	return records, nil
}

func Search(records []Record, query string) []Record {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return records
	}
	var hits []Record
	for _, r := range records {
		if strings.Contains(strings.ToLower(r.Name+" "+r.Request+" "+r.Result), q) {
			hits = append(hits, r)
		}
	}
	return hits
}
