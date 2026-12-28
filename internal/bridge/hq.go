package bridge

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

func hqError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// hqProject resolves the project a request is about, and the session making it, if any.
func (s *Server) hqProject(w http.ResponseWriter, r *http.Request, project string) (string, core.Task, bool) {
	dir, caller, ok := s.requestDir(w, r, project)
	if !ok {
		return "", caller, false
	}
	return hq.ProjectRoot(dir), caller, true
}

// requestDir is the directory a request is about: project, else the calling session's, else
// where the client runs.
func (s *Server) requestDir(w http.ResponseWriter, r *http.Request, project string) (string, core.Task, bool) {
	caller, identified, err := s.callerTask(r)
	if err != nil {
		hqError(w, http.StatusForbidden, err.Error())
		return "", caller, false
	}
	if project == "" {
		project = r.URL.Query().Get("project")
	}
	if project == "" && identified {
		project = caller.Cwd
	}
	if project == "" {
		project = r.Header.Get("X-Dxh-Cwd")
	}
	if project == "" {
		project, _ = os.Getwd()
	}
	abs, err := filepath.Abs(core.ExpandHome(strings.TrimSpace(project)))
	if err != nil {
		hqError(w, http.StatusBadRequest, err.Error())
		return "", caller, false
	}
	return abs, caller, true
}

func (s *Server) handleHQIndex(w http.ResponseWriter, r *http.Request) {
	if project, _, ok := s.hqProject(w, r, ""); ok {
		writeJSON(w, http.StatusOK, HQIndexResponse{ProjectRoot: project, Index: s.mgr.BuildHQIndex(project)})
	}
}

func (s *Server) handleHQTopics(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.hqProject(w, r, "")
	if !ok {
		return
	}
	var filter core.HQTopicStatus
	status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	if status != "" && status != "all" {
		filter, ok = core.ParseHQTopicStatus(status)
		if !ok {
			hqError(w, http.StatusBadRequest, "invalid HQ topic status")
			return
		}
	}
	topics := []core.HQTopic{}
	for _, topic := range s.mgr.ListHQTopics(project) {
		if filter == "" || topic.Status == filter {
			topics = append(topics, topic)
		}
	}
	writeJSON(w, http.StatusOK, topics)
}

func (s *Server) handleHQTopicSet(w http.ResponseWriter, r *http.Request) {
	var patch core.HQTopicPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		hqError(w, http.StatusBadRequest, err.Error())
		return
	}
	project, _, ok := s.hqProject(w, r, patch.ProjectRoot)
	if !ok {
		return
	}
	patch.ProjectRoot = project
	topic, err := s.mgr.UpsertHQTopic(patch)
	if err != nil {
		hqError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, topic)
}

func (s *Server) handleHQTopic(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.hqProject(w, r, "")
	if !ok {
		return
	}
	slug := r.URL.Query().Get("slug")
	if core.NormalizeHQTopicSlug(slug) == "" {
		hqError(w, http.StatusBadRequest, "HQ topic slug is required")
		return
	}
	topic, entries, ok := s.mgr.GetHQTopic(project, slug)
	if !ok {
		hqError(w, http.StatusNotFound, "HQ topic not found")
		return
	}
	writeJSON(w, http.StatusOK, HQTopicResponse{Topic: topic, Entries: entries})
}

func (s *Server) handleHQSearch(w http.ResponseWriter, r *http.Request) {
	project, _, ok := s.hqProject(w, r, "")
	if !ok {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		hqError(w, http.StatusBadRequest, "HQ search query is required")
		return
	}
	var limit int
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 0 {
			hqError(w, http.StatusBadRequest, "HQ search limit must be a nonnegative integer")
			return
		}
	}
	hits := s.mgr.SearchHQ(project, query, limit)
	if hits == nil {
		hits = []core.HQSearchHit{}
	}
	writeJSON(w, http.StatusOK, hits)
}

func (s *Server) handleHQLog(w http.ResponseWriter, r *http.Request) {
	var entry core.HQTopicEntry
	if err := json.NewDecoder(r.Body).Decode(&entry); err != nil {
		hqError(w, http.StatusBadRequest, err.Error())
		return
	}
	project, caller, ok := s.hqProject(w, r, entry.ProjectRoot)
	if !ok {
		return
	}
	entry.ProjectRoot = project
	if caller.ID != "" {
		entry.Actor, entry.TaskID = caller.Name, caller.ID
	}
	entry, err := s.mgr.AddHQEntry(entry)
	if err != nil {
		hqError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleHQTopicsAuto(w http.ResponseWriter, r *http.Request) {
	var req HQTopicsAutoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		hqError(w, http.StatusBadRequest, err.Error())
		return
	}
	project, _, ok := s.hqProject(w, r, req.ProjectRoot)
	if !ok {
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "status"
	}
	resp := HQTopicsAutoResponse{
		ProjectRoot: project,
		Enabled:     s.mgr.TopicMonitorEnabled(),
		Provider:    s.mgr.TopicMonitorProvider(),
	}
	switch action {
	case "status":
		state := "on"
		if !resp.Enabled {
			state = "off"
		}
		resp.Message = "Background topic monitor is " + state + " (" + resp.Provider + ")"
	case "on", "off":
		if err := s.mgr.SaveSetting(manager.TopicsAutoMonitorSetting, action); err != nil {
			hqError(w, http.StatusInternalServerError, err.Error())
			return
		}
		resp.Enabled = action == "on"
		resp.Message = "Background topic monitor turned " + action + " (" + resp.Provider + ")"
	case "run", "now", "refresh":
		n, err := s.mgr.RefreshHQTopics(project)
		if err != nil {
			hqError(w, http.StatusBadRequest, err.Error())
			return
		}
		resp.Updated = n
		if n == 0 {
			resp.Message = "No substantial sessions to summarize yet"
		} else if n == 1 {
			resp.Message = "Updated 1 topic (" + resp.Provider + ")"
		} else {
			resp.Message = "Updated " + strconv.Itoa(n) + " topics (" + resp.Provider + ")"
		}
	default:
		hqError(w, http.StatusBadRequest, "invalid topics auto action; use status, on, off, or run")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func hqMCPTools() []map[string]any {
	prop := func(kind, description string) map[string]any {
		return map[string]any{"type": kind, "description": description}
	}
	enum := func(values ...string) map[string]any {
		return map[string]any{"type": "string", "enum": values}
	}
	tool := func(name, description string, properties map[string]any, required ...string) map[string]any {
		properties["project"] = prop("string", "Project directory. Defaults to the calling session's project or the current directory.")
		schema := map[string]any{"type": "object", "properties": properties}
		if len(required) > 0 {
			schema["required"] = required
		}
		return map[string]any{"name": name, "description": description, "inputSchema": schema}
	}
	slug := prop("string", "HQ topic slug")
	patch := map[string]any{
		"slug": slug, "title": prop("string", "Topic title"),
		"status":  enum("active", "blocked", "parked", "done"),
		"summary": prop("string", "Current summary"), "next_step": prop("string", "Next step"),
	}
	array := map[string]any{"type": "array", "items": map[string]string{"type": "string"}}
	for _, field := range []string{"decisions", "questions", "refs", "keywords"} {
		patch["add_"+field] = array
		patch["set_"+field] = array
		patch["replace_"+field] = prop("boolean", "Replace this list with the supplied set before appending")
	}
	patch["link_task_ids"] = array
	return []map[string]any{
		tool("dxh_hq_index", "Read the compact HQ topic index and live worker states.", map[string]any{}),
		tool("dxh_hq_topic_set", "Create a topic or patch selected fields.", patch, "slug"),
		tool("dxh_hq_show", "Read a topic and its ledger entries.", map[string]any{"slug": slug}, "slug"),
		tool("dxh_hq_search", "Search topics and ledger entries in the project.", map[string]any{
			"q": prop("string", "Search query"), "limit": prop("integer", "Maximum topic hits (default 20)"),
		}, "q"),
		tool("dxh_hq_log", "Append an entry to the HQ ledger.", map[string]any{
			"topic_slug": prop("string", "Topic slug. Omit for a general entry."),
			"summary":    prop("string", "Entry summary"), "details": prop("string", "Additional details"),
			"kind": enum("milestone", "decision", "note", "handoff"),
		}, "summary"),
	}
}
