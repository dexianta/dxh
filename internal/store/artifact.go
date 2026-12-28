package store

import (
	"crypto/sha256"
	"encoding/json"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// StoredUserAttachments records the captured artifact attachments for one sent user prompt so
// subsequent native transcript re-hydrations preserve the user's images and original names.
type StoredUserAttachments struct {
	CreatedAt   time.Time
	Attachments []core.Attachment
}

func (s *Store) SaveArtifact(taskID, id string, a core.Artifact) error {
	_, err := s.db.Exec("INSERT INTO session_artifacts(task_id,id,name,mime,data) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING", taskID, id, a.Name, a.MIME, a.Data)
	return err
}

func (s *Store) ReadArtifact(taskID, id, name string) (core.Artifact, error) {
	var a core.Artifact
	err := s.db.QueryRow("SELECT name,mime,data FROM session_artifacts WHERE task_id=? AND id=? AND name=?", taskID, id, name).Scan(&a.Name, &a.MIME, &a.Data)
	return a, err
}

func (s *Store) RememberArtifactMessage(taskID, text, linked string, at time.Time) error {
	key := sha256.Sum256([]byte(text))
	_, err := s.db.Exec("INSERT INTO artifact_messages (task_id,original_hash,created_ms,linked_text) VALUES(?,?,?,?) ON CONFLICT DO NOTHING", taskID, key[:], at.UnixMilli(), linked)
	return err
}

// Native histories keep the original Markdown. Match its contents and use the
// nearest message timestamp to distinguish repeated replies with the same path.
func (s *Store) ArtifactMessage(taskID, text string, at time.Time) (string, time.Time, bool) {
	key := sha256.Sum256([]byte(text))
	var linked string
	var millis int64
	err := s.db.QueryRow("SELECT linked_text,created_ms FROM artifact_messages WHERE task_id=? AND original_hash=? ORDER BY ABS(created_ms-?) LIMIT 1", taskID, key[:], at.UnixMilli()).Scan(&linked, &millis)
	return linked, time.UnixMilli(millis), err == nil
}

func (s *Store) RememberUserAttachments(taskID, promptKey string, atts []core.Attachment, at time.Time) error {
	if len(atts) == 0 {
		return nil
	}
	b, err := json.Marshal(atts)
	if err != nil {
		return err
	}
	key := sha256.Sum256([]byte(promptKey))
	_, err = s.db.Exec(
		"INSERT INTO user_attachments (task_id, prompt_hash, created_ms, attachments) VALUES(?,?,?,?) ON CONFLICT DO NOTHING",
		taskID, key[:], at.UnixMilli(), string(b),
	)
	return err
}

func (s *Store) ListUserAttachments(taskID, promptKey string) ([]StoredUserAttachments, error) {
	key := sha256.Sum256([]byte(promptKey))
	rows, err := s.db.Query(
		"SELECT created_ms, attachments FROM user_attachments WHERE task_id=? AND prompt_hash=? ORDER BY created_ms ASC",
		taskID, key[:],
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StoredUserAttachments
	for rows.Next() {
		var ms int64
		var raw string
		if err := rows.Scan(&ms, &raw); err != nil {
			return nil, err
		}
		var atts []core.Attachment
		if json.Unmarshal([]byte(raw), &atts) != nil || len(atts) == 0 {
			continue
		}
		out = append(out, StoredUserAttachments{
			CreatedAt:   time.UnixMilli(ms),
			Attachments: atts,
		})
	}
	return out, rows.Err()
}
