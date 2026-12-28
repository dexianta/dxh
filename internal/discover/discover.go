package discover

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// Session represents an existing native session discovered from agy, codex, or claude.
type Session struct {
	Harness      core.Harness `json:"harness"`
	SessionID    string       `json:"session_id"`
	Title        string       `json:"title"`
	Cwd          string       `json:"cwd"`
	Status           string              `json:"status"` // needs_input | running | idle | archived
	Model            string              `json:"model,omitempty"`
	Effort           string              `json:"effort,omitempty"`
	Summary          string              `json:"summary,omitempty"`
	PromptPreview    string              `json:"prompt_preview,omitempty"`
	NeedsReply       bool                `json:"needs_reply,omitempty"`
	RunningSubagents int                 `json:"running_subagents,omitempty"`
	Subagents        []core.SubagentInfo `json:"subagents,omitempty"`
	UpdatedAt        time.Time           `json:"updated_at"`
	Source       string       `json:"source,omitempty"`
	Transcript   string       `json:"transcript_path,omitempty"`
	Imported     bool         `json:"imported,omitempty"`
	DxhTaskID    string       `json:"dxh_task_id,omitempty"`
	DxhTaskName  string       `json:"dxh_task_name,omitempty"`

	// probedModTime is the transcript mtime RefreshSessionsFromDisk last read it at.
	probedModTime time.Time
}

const promptPreviewLimit = 160

// Options controls multi-provider session discovery.
type Options struct {
	Harnesses     []core.Harness      // empty = all (agy, codex, claude)
	CwdFilter     string              // optional prefix/substring directory filter
	ScopeDir      string              // optional directory root for fast provider-side pre-filtering
	CwdMatch      func(string) bool   `json:"-"` // optional authoritative directory predicate applied before reading transcripts; not sent over the wire (the server rebuilds it from ScopeDir)
	LimitPerProv  int                 // default 25
	MaxAge        time.Duration       // if > 0, skip idle sessions older than MaxAge without reading transcripts
	// DetailLimit, if > 0, caps how many of each provider's most recent sessions get
	// transcript-derived detail (tail peeks, activity probes, subagents). Older ones keep the
	// cheap list metadata (title, cwd, time), which is all a deep search scan needs.
	DetailLimit   int
	ClaudeRootDir string              // optional override for tests (~/.claude/projects)
	AgyBinary     string              // optional override for tests
	CodexBinary   string              // optional override for tests
}

func (o Options) hasCwdScope() bool {
	return o.CwdMatch != nil || strings.TrimSpace(o.ScopeDir) != ""
}

func (o Options) matchesCwd(cwd string) bool {
	if o.CwdMatch != nil {
		if !o.CwdMatch(cwd) {
			return false
		}
	} else if scope := strings.TrimSpace(o.ScopeDir); scope != "" {
		if !pathWithinScope(scope, cwd) {
			return false
		}
	}
	if o.CwdFilter != "" && !strings.Contains(strings.ToLower(cwd), strings.ToLower(o.CwdFilter)) {
		return false
	}
	return true
}

func pathWithinScope(scope, cand string) bool {
	if strings.TrimSpace(cand) == "" {
		return false
	}
	root := filepath.Clean(core.ExpandHome(scope))
	p := filepath.Clean(core.ExpandHome(cand))
	if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
		return true
	}
	if rootReal, err := filepath.EvalSymlinks(root); err == nil {
		rootReal = filepath.Clean(rootReal)
		if p == rootReal || strings.HasPrefix(p, rootReal+string(filepath.Separator)) {
			return true
		}
		if pReal, err := filepath.EvalSymlinks(p); err == nil {
			pReal = filepath.Clean(pReal)
			if pReal == rootReal || strings.HasPrefix(pReal, rootReal+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

// encodeClaudeProjectDir mirrors Claude Code's ~/.claude/projects/<encoded-cwd> directory naming.
func encodeClaudeProjectDir(p string) string {
	var b strings.Builder
	b.Grow(len(p))
	for _, r := range filepath.Clean(p) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// claudeProjectDirCouldMatch cheaply skips unrelated ~/.claude/projects/* directories before
// reading any JSONL files. It is a deliberate superset (keeping hyphenated sibling repos and
// ~/.dxh/worktrees/*); authoritative filtering happens via opts.matchesCwd on parsed cwd.
func claudeProjectDirCouldMatch(dirName, scopeDir string) bool {
	scope := strings.TrimSpace(scopeDir)
	if scope == "" || !strings.HasPrefix(dirName, "-") {
		return true
	}
	roots := []string{filepath.Clean(core.ExpandHome(scope))}
	if realRoot, err := filepath.EvalSymlinks(roots[0]); err == nil {
		realRoot = filepath.Clean(realRoot)
		if realRoot != roots[0] {
			roots = append(roots, realRoot)
		}
	}
	for _, r := range roots {
		enc := encodeClaudeProjectDir(r)
		if dirName == enc || strings.HasPrefix(dirName, enc+"-") {
			return true
		}
	}
	// Outside fork worktrees live under ~/.dxh/worktrees/... and resolve back to their project root.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		wtRoots := []string{filepath.Join(home, ".dxh", "worktrees")}
		if realHome, err := filepath.EvalSymlinks(home); err == nil && realHome != home {
			wtRoots = append(wtRoots, filepath.Join(realHome, ".dxh", "worktrees"))
		}
		for _, wt := range wtRoots {
			encWT := encodeClaudeProjectDir(wt)
			if strings.HasPrefix(dirName, encWT+"-") {
				return true
			}
		}
	}
	return false
}

// Result contains merged discovered sessions plus any non-fatal per-provider warnings.
type Result struct {
	Sessions []Session               `json:"sessions"`
	Errors   map[core.Harness]string `json:"errors,omitempty"`
}

// HistoryImage is a raw image reference or inline payload extracted from a native user turn
// during transcript hydration, later imported into session_artifacts by the manager.
type HistoryImage struct {
	Path     string
	Name     string
	MimeType string
	Data     []byte
}

// HistoryMessage is a lightweight turn, tool, thinking, or plan item extracted when hydrating a session.
type HistoryMessage struct {
	Role        string // "user" | "assistant" | "tool" | "thinking" | "plan"
	Text        string
	Images      []HistoryImage
	Attachments []core.Attachment
	ToolName    string
	ToolInfo    string
	ToolState   core.ToolStatus
	Steps       []core.StepItem
	Timestamp   time.Time
}

// One discovers sessions for a single provider harness.
func One(ctx context.Context, h core.Harness, opts Options) ([]Session, error) {
	if opts.LimitPerProv <= 0 {
		opts.LimitPerProv = 25
	}
	pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var (
		list []Session
		err  error
	)
	switch h {
	case core.HarnessAgy:
		list, err = discoverAgy(pCtx, opts)
	case core.HarnessCodex:
		list, err = discoverCodex(pCtx, opts)
	case core.HarnessClaude:
		list, err = discoverClaude(pCtx, opts)
	default:
		return nil, fmt.Errorf("unknown harness: %q", h)
	}
	if err != nil {
		if isMissingBinaryErr(err) {
			return nil, nil
		}
		return nil, err
	}

	out := make([]Session, 0, len(list))
	for _, s := range list {
		if !opts.matchesCwd(s.Cwd) {
			continue
		}
		if s.Status == "" {
			s.Status = "idle"
		}
		if s.Title == "" {
			s.Title = shortID(s.SessionID)
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// All runs discovery in parallel across all requested harnesses and returns sessions sorted by recency.
func All(ctx context.Context, opts Options) Result {
	if opts.LimitPerProv <= 0 {
		opts.LimitPerProv = 25
	}
	harnesses := opts.Harnesses
	if len(harnesses) == 0 {
		harnesses = []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude}
	}

	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		res = Result{Errors: make(map[core.Harness]string)}
	)

	for _, h := range harnesses {
		wg.Add(1)
		go func(h core.Harness) {
			defer wg.Done()
			list, err := One(ctx, h, opts)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				res.Errors[h] = err.Error()
			}
			res.Sessions = append(res.Sessions, list...)
		}(h)
	}
	wg.Wait()

	sort.Slice(res.Sessions, func(i, j int) bool {
		return res.Sessions[i].UpdatedAt.After(res.Sessions[j].UpdatedAt)
	})
	return res
}

// GroupKey defines how discovered sessions are grouped for display.
type GroupKey string

const (
	GroupByProvider GroupKey = "provider"
	GroupByStatus   GroupKey = "status"
	GroupByFolder   GroupKey = "folder"
)

// Group organizes sessions into ordered named buckets.
type Group struct {
	Label    string
	Sessions []Session
}

func Organize(sessions []Session, by GroupKey) []Group {
	buckets := make(map[string][]Session)
	var keys []string

	for _, s := range sessions {
		var k string
		switch by {
		case GroupByStatus:
			k = s.Status
			if k == "" {
				k = "idle"
			}
		case GroupByFolder:
			k = s.Cwd
			if k == "" {
				k = "(no folder)"
			}
		default:
			k = string(s.Harness)
		}
		if _, exists := buckets[k]; !exists {
			keys = append(keys, k)
		}
		buckets[k] = append(buckets[k], s)
	}

	sort.Slice(keys, func(i, j int) bool {
		switch by {
		case GroupByStatus:
			return statusRank(keys[i]) < statusRank(keys[j])
		case GroupByProvider:
			return providerRank(keys[i]) < providerRank(keys[j])
		default:
			// Folders ordered by most recently active session in that folder.
			ti := buckets[keys[i]][0].UpdatedAt
			tj := buckets[keys[j]][0].UpdatedAt
			if !ti.Equal(tj) {
				return ti.After(tj)
			}
			return keys[i] < keys[j]
		}
	})

	out := make([]Group, 0, len(keys))
	for _, k := range keys {
		list := buckets[k]
		sort.Slice(list, func(i, j int) bool {
			return list[i].UpdatedAt.After(list[j].UpdatedAt)
		})
		out = append(out, Group{Label: k, Sessions: list})
	}
	return out
}

func statusRank(s string) int {
	switch s {
	case "needs_input":
		return 0
	case "running":
		return 1
	case "idle":
		return 2
	case "archived":
		return 3
	default:
		return 4
	}
}

func providerRank(p string) int {
	switch core.Harness(p) {
	case core.HarnessAgy:
		return 0
	case core.HarnessCodex:
		return 1
	case core.HarnessClaude:
		return 2
	default:
		return 3
	}
}

// --- Provider 1: agy (`agy acp` session/list) ---

func discoverAgy(ctx context.Context, opts Options) ([]Session, error) {
	bin := opts.AgyBinary
	if bin == "" {
		bin = resolveBin("agy")
	}
	raw, err := rpcOneShot(ctx, bin, []string{"acp", "--stdio"}, []any{
		map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params": map[string]any{
				"protocolVersion":    1,
				"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}},
				"clientInfo":         map[string]any{"name": "dxh", "version": core.Version},
			},
		},
		map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "session/list",
			"params":  map[string]any{},
		},
	}, 2)
	if err != nil {
		if isMissingBinaryErr(err) {
			return nil, nil
		}
		return nil, err
	}

	var resp struct {
		Sessions []struct {
			SessionID string          `json:"sessionId"`
			ID        string          `json:"id"`
			Cwd       string          `json:"cwd"`
			Title     string          `json:"title"`
			Summary   string          `json:"summary"`
			Status    json.RawMessage `json:"status"`
			RunState  string          `json:"runState"`
			UpdatedAt json.RawMessage `json:"updatedAt"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("parse agy session/list: %w", err)
	}

	// Pass 1 (cheap): identity, list metadata and transcript mtime for ordering and the age cap.
	type agyCandidate struct {
		id, title, cwd, summary, status, tPath string
		updatedAt, fresh                       time.Time
	}
	cands := make([]agyCandidate, 0, len(resp.Sessions))
	for _, s := range resp.Sessions {
		id := s.SessionID
		if id == "" {
			id = s.ID
		}
		if id == "" {
			continue
		}
		if !opts.matchesCwd(s.Cwd) {
			continue
		}
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = strings.TrimSpace(s.Summary)
		}
		c := agyCandidate{id: id, title: title, cwd: s.Cwd, summary: s.Summary,
			status: normalizeStatus(s.RunState, s.Status), tPath: LocateTranscript(core.HarnessAgy, id),
			updatedAt: parseFlexibleTime(s.UpdatedAt)}
		c.fresh = c.updatedAt
		if c.tPath != "" {
			if st, statErr := os.Stat(c.tPath); statErr == nil && st.ModTime().After(c.fresh) {
				c.fresh = st.ModTime()
			}
		}
		if opts.MaxAge > 0 && c.status == "idle" && !c.fresh.IsZero() && time.Since(c.fresh) > opts.MaxAge {
			continue
		}
		cands = append(cands, c)
	}
	// Keep the most recently touched sessions (running ones first) before any transcript reads.
	sort.SliceStable(cands, func(i, j int) bool {
		active := func(st string) bool { return st == "running" || st == "needs_input" }
		if ri, rj := active(cands[i].status), active(cands[j].status); ri != rj {
			return ri
		}
		return cands[i].fresh.After(cands[j].fresh)
	})
	if len(cands) > opts.LimitPerProv {
		cands = cands[:opts.LimitPerProv]
	}

	// Pass 2: transcript-derived detail for the most recent DetailLimit sessions.
	out := make([]Session, 0, len(cands))
	for i, c := range cands {
		id, title, status, tPath, updatedAt := c.id, c.title, c.status, c.tPath, c.updatedAt
		detailed := (opts.DetailLimit <= 0 || i < opts.DetailLimit) && ctx.Err() == nil
		if !detailed && tPath != "" {
			if lastMsg := lastAgyMessageTime(tPath); !lastMsg.IsZero() {
				updatedAt = lastMsg
			}
		}
		var modelName, effortName, summary, promptPreview string
		var needsReply bool
		var runningSubs int
		var subagents []core.SubagentInfo
		if tPath != "" && detailed {
			var bgNote string
			if status == "idle" {
				if active, note := ProbeTranscriptActivity(core.HarnessAgy, tPath); active {
					status = "running"
					if strings.HasPrefix(note, "Bg · ") {
						bgNote = note
					}
				}
			}
			if lastMsg := lastAgyMessageTime(tPath); !lastMsg.IsZero() {
				updatedAt = lastMsg
			}
			peek := QuickTailPeek(core.HarnessAgy, tPath)
			modelName = peek.Model
			promptPreview = previewPrompt(core.HarnessAgy, tPath, peek.LastUser)
			// Probe child subagents for recent sessions so parent-idle/subagent-running shows accurately as running!
			if updatedAt.IsZero() || time.Since(updatedAt) <= 48*time.Hour {
				subagents = DiscoverAgySubagents(tPath)
				if n, subLine := FormatSubagentsOneLine(subagents); n > 0 {
					runningSubs = n
					status = "running"
					summary = subLine
					// Advance UpdatedAt if a child subagent was active more recently than the parent.
					for _, sa := range subagents {
						if sa.Status == "running" && sa.UpdatedAt.After(updatedAt) {
							updatedAt = sa.UpdatedAt
						}
					}
				}
			}
			if summary == "" {
				if bgNote != "" {
					summary = bgNote
				} else {
					summary = BuildOneLineSummary(peek.Steps, subagents, peek.LastAssistant, status == "running")
				}
			}
			needsReply = status == "idle" && peek.NeedsReply
		}
		if summary == "" && strings.TrimSpace(c.summary) != title {
			summary = core.OneLine(c.summary, 96)
		}
		out = append(out, Session{
			Harness:          core.HarnessAgy,
			SessionID:        id,
			Title:            core.OneLine(title, 80),
			Cwd:              c.cwd,
			Status:           status,
			Model:            modelName,
			Effort:           effortName,
			Summary:          summary,
			PromptPreview:    promptPreview,
			NeedsReply:       needsReply,
			RunningSubagents: runningSubs,
			Subagents:        subagents,
			UpdatedAt:        updatedAt,
			Source:           "agy acp",
			Transcript:       tPath,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > opts.LimitPerProv {
		out = out[:opts.LimitPerProv]
	}
	return out, nil
}

// --- Provider 2: codex (`codex app-server` thread/list) ---

// codexOneShot prefers reusing Codex's shared background app-server daemon via `app-server proxy`,
// falling back seamlessly to standalone `app-server --listen stdio://`.
func codexOneShot(ctx context.Context, bin string, customBin bool, msgs []any, targetID int) (json.RawMessage, error) {
	if !customBin {
		pCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		raw, err := rpcOneShot(pCtx, bin, []string{"app-server", "proxy"}, msgs, targetID)
		cancel()
		if err == nil {
			return raw, nil
		}
	}
	return rpcOneShot(ctx, bin, []string{"app-server", "--listen", "stdio://"}, msgs, targetID)
}

// codexSafePageLimit is the thread/list page size dxh has always used; deep scans fall back to
// it (and paginate) if the server rejects a larger limit.
const codexSafePageLimit = 40

func discoverCodex(ctx context.Context, opts Options) ([]Session, error) {
	bin := opts.CodexBinary
	customBin := bin != ""
	if bin == "" {
		bin = resolveBin("codex")
	}
	type codexThread struct {
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Preview   string          `json:"preview"`
		Cwd       string          `json:"cwd"`
		Status    json.RawMessage `json:"status"`
		UpdatedAt json.RawMessage `json:"updatedAt"`
		CreatedAt json.RawMessage `json:"createdAt"`
	}
	var threads []codexThread
	// The server may cap a page below LimitPerProv (deep search scans ask for hundreds), so
	// follow nextCursor until we have enough.
	cursor := ""
	pageCap := opts.LimitPerProv
	scoped := opts.hasCwdScope()
	if scoped && pageCap < codexSafePageLimit {
		pageCap = codexSafePageLimit
	}
	for page := 0; page < 20 && len(threads) < opts.LimitPerProv; page++ {
		reqLimit := min(pageCap, opts.LimitPerProv-len(threads))
		if scoped {
			reqLimit = pageCap
		}
		params := map[string]any{
			"limit":    reqLimit,
			"archived": false,
		}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, err := codexOneShot(ctx, bin, customBin, []any{
			map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "initialize",
				"params": map[string]any{
					"clientInfo":   map[string]any{"name": "dxh", "title": "Dexian Harness", "version": core.Version},
					"capabilities": map[string]any{"experimentalApi": true},
				},
			},
			map[string]any{
				"jsonrpc": "2.0",
				"method":  "initialized",
			},
			map[string]any{
				"jsonrpc": "2.0",
				"id":      2,
				"method":  "thread/list",
				"params":  params,
			},
		}, 2)
		if err != nil {
			if page > 0 {
				break // keep the pages we already have
			}
			if isMissingBinaryErr(err) {
				return nil, nil
			}
			if pageCap > codexSafePageLimit && ctx.Err() == nil {
				// A server that rejects large pages still serves the inbox-sized ones.
				pageCap = codexSafePageLimit
				page--
				continue
			}
			return nil, err
		}
		var resp struct {
			Data       []codexThread `json:"data"`
			NextCursor string        `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			if page > 0 {
				break
			}
			return nil, fmt.Errorf("parse codex thread/list: %w", err)
		}
		for _, th := range resp.Data {
			if !opts.matchesCwd(th.Cwd) {
				continue
			}
			threads = append(threads, th)
			if len(threads) >= opts.LimitPerProv {
				break
			}
		}
		if resp.NextCursor == "" || resp.NextCursor == cursor || len(resp.Data) == 0 {
			break
		}
		cursor = resp.NextCursor
	}
	if len(threads) > opts.LimitPerProv {
		threads = threads[:opts.LimitPerProv]
	}

	out := make([]Session, 0, len(threads))
	detailed := 0
	for _, th := range threads {
		if th.ID == "" {
			continue
		}
		title := strings.TrimSpace(th.Name)
		if title == "" {
			title = strings.TrimSpace(th.Preview)
		}
		ts := parseFlexibleTime(th.UpdatedAt)
		if ts.IsZero() {
			ts = parseFlexibleTime(th.CreatedAt)
		}
		status := normalizeStatus("", th.Status)
		if opts.MaxAge > 0 && status == "idle" && !ts.IsZero() && time.Since(ts) > opts.MaxAge {
			continue
		}
		// Older threads beyond DetailLimit keep list metadata only (thread/list is recency
		// ordered); Peek locates their rollout on demand.
		var transcript, promptPreview string
		var peek PeekData
		if (opts.DetailLimit <= 0 || detailed < opts.DetailLimit) && ctx.Err() == nil {
			detailed++
			transcript = LocateTranscript(core.HarnessCodex, th.ID)
			peek = QuickTailPeek(core.HarnessCodex, transcript)
			promptPreview = previewPrompt(core.HarnessCodex, transcript, peek.LastUser)
		}
		summary := peek.Summary
		if summary == "" && strings.TrimSpace(th.Preview) != title {
			summary = core.OneLine(th.Preview, 96)
		}
		out = append(out, Session{
			Harness:       core.HarnessCodex,
			SessionID:     th.ID,
			Title:         core.OneLine(title, 80),
			Cwd:           th.Cwd,
			Status:        status,
			Summary:       summary,
			PromptPreview: promptPreview,
			UpdatedAt:     ts,
			Source:        "codex app-server",
			Transcript:    transcript,
		})
	}
	return out, nil
}

// --- Provider 3: claude (~/.claude/projects/*/*.jsonl) ---

type fileEntry struct {
	path    string
	modTime time.Time
	size    int64
}

func discoverClaude(ctx context.Context, opts Options) ([]Session, error) {
	root := opts.ClaudeRootDir
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		root = filepath.Join(home, ".claude", "projects")
	}
	projDirs, err := os.ReadDir(root)
	if err != nil {
		if opts.ClaudeRootDir == "" && errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", root, err)
	}

	var files []fileEntry
	for _, d := range projDirs {
		if !d.IsDir() {
			continue
		}
		if !claudeProjectDirCouldMatch(d.Name(), opts.ScopeDir) {
			continue
		}
		sub := filepath.Join(root, d.Name())
		entries, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			// Skip internal subagent transcripts.
			if strings.HasPrefix(e.Name(), "agent-") {
				continue
			}
			info, err := e.Info()
			if err != nil || info.Size() == 0 {
				continue
			}
			if opts.MaxAge > 0 && time.Since(info.ModTime()) > opts.MaxAge {
				continue
			}
			files = append(files, fileEntry{
				path:    filepath.Join(sub, e.Name()),
				modTime: info.ModTime(),
				size:    info.Size(),
			})
		}
	}

	sort.Slice(files, func(i, j int) bool { return files[i].modTime.After(files[j].modTime) })
	scoped := opts.hasCwdScope()
	if !scoped && len(files) > opts.LimitPerProv {
		files = files[:opts.LimitPerProv]
	}

	out := make([]Session, 0, min(len(files), opts.LimitPerProv))
	for _, f := range files {
		if ctx.Err() != nil {
			break
		}
		sess, ok := parseClaudeSessionFile(f.path, f.modTime, f.size)
		if !ok {
			continue
		}
		if !opts.matchesCwd(sess.Cwd) {
			continue
		}
		out = append(out, sess)
		if len(out) >= opts.LimitPerProv {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

const (
	// DefaultHydrateTurns is the default minimum number of user turns loaded when hydrating
	// a native transcript. Tool-heavy turns never push earlier conversation turns out of view.
	DefaultHydrateTurns = 50
	// DefaultHydrateMaxItems is the safety ceiling on total timeline items per hydration window.
	DefaultHydrateMaxItems = 4000
)

// HydrateResult holds hydrated timeline items along with whether older visible items
// exist earlier in the native transcript.
type HydrateResult struct {
	Messages []HistoryMessage
	HasMore  bool
}

// HydrateHistory fetches up to maxMsgs recent user/assistant/tool items for an imported session.
func HydrateHistory(ctx context.Context, s Session, maxMsgs int) []HistoryMessage {
	if maxMsgs <= 0 {
		maxMsgs = 120
	}
	hCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	switch s.Harness {
	case core.HarnessClaude:
		return hydrateClaude(hCtx, s, maxMsgs)
	case core.HarnessCodex:
		return hydrateCodex(hCtx, s, maxMsgs)
	case core.HarnessAgy:
		return hydrateAgy(hCtx, s, maxMsgs)
	default:
		return nil
	}
}

// HydrateHistoryTurns fetches at least the last minTurns user turns (up to maxItems total
// items) from a native transcript, snapping to a clean user-turn boundary when truncated,
// and reports HasMore when earlier visible items remain in the transcript.
func HydrateHistoryTurns(ctx context.Context, s Session, minTurns, maxItems int) HydrateResult {
	if minTurns <= 0 {
		minTurns = DefaultHydrateTurns
	}
	if maxItems <= 0 {
		maxItems = DefaultHydrateMaxItems
	}
	hCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	switch s.Harness {
	case core.HarnessClaude:
		path := claudeTranscriptPath(s)
		if path == "" {
			return HydrateResult{}
		}
		return hydrateTailTurns(hCtx, path, minTurns, maxItems, claudeHistoryItems)
	case core.HarnessCodex:
		return hydrateCodexTurns(hCtx, s, minTurns, maxItems)
	case core.HarnessAgy:
		path := agyTranscriptPath(s)
		if path == "" {
			return HydrateResult{}
		}
		return hydrateTailTurns(hCtx, path, minTurns, maxItems, agyHistoryItems)
	default:
		return HydrateResult{}
	}
}

func claudeTranscriptPath(s Session) string {
	if s.Transcript != "" {
		return s.Transcript
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", s.SessionID+".jsonl"))
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}

func hydrateClaude(ctx context.Context, s Session, maxMsgs int) []HistoryMessage {
	path := claudeTranscriptPath(s)
	if path == "" {
		return nil
	}
	return hydrateTail(ctx, path, maxMsgs, claudeHistoryItems)
}

// hydrateTailTurns walks a transcript backwards until it has collected at least minTurns
// user prompts or reached maxItems total items, then peeks backwards for one more visible
// item to determine HasMore accurately without false positives from header/meta rows.
// Returns an empty result if ctx ends first, so callers never replace a timeline with a partial one.
func hydrateTailTurns(ctx context.Context, path string, minTurns, maxItems int, parse func(line []byte) []HistoryMessage) HydrateResult {
	var groups [][]HistoryMessage // newest line first
	n := 0
	turns := 0
	done := false
	hasMore := false

	_, err := scanLinesReverse(ctx, path, 0, 0, func(line []byte) bool {
		items := parse(line)
		if len(items) == 0 {
			return true
		}
		if done {
			hasMore = true
			return false
		}
		groups = append(groups, items)
		n += len(items)
		for _, it := range items {
			if it.Role == "user" {
				turns++
			}
		}
		if turns >= minTurns || n >= maxItems {
			done = true
		}
		return true
	})
	if err != nil {
		return HydrateResult{}
	}

	msgs := make([]HistoryMessage, 0, n)
	for i := len(groups) - 1; i >= 0; i-- {
		msgs = append(msgs, groups[i]...)
	}
	return finalizeHydrateTurns(msgs, maxItems, hasMore)
}

func finalizeHydrateTurns(msgs []HistoryMessage, maxItems int, hasMore bool) HydrateResult {
	if len(msgs) > maxItems {
		msgs = msgs[len(msgs)-maxItems:]
		hasMore = true
	}
	// When we truncated mid-turn, snap to the first user message so the top of scrollback
	// begins cleanly on a turn header (unless the entire window has no user message at all).
	if hasMore && len(msgs) > 0 && msgs[0].Role != "user" {
		for i, m := range msgs {
			if m.Role == "user" {
				msgs = msgs[i:]
				break
			}
		}
	}
	return HydrateResult{Messages: msgs, HasMore: hasMore}
}

// hydrateTail returns the last maxMsgs history items of a transcript, walking it backwards
// only as far as needed (transcripts reach 100+ MB). parse converts one line into items.
// Returns nil if ctx ends first, so callers never replace a timeline with a partial one.
func hydrateTail(ctx context.Context, path string, maxMsgs int, parse func(line []byte) []HistoryMessage) []HistoryMessage {
	var groups [][]HistoryMessage // newest line first
	n := 0
	_, err := scanLinesReverse(ctx, path, 0, 0, func(line []byte) bool {
		if items := parse(line); len(items) > 0 {
			groups = append(groups, items)
			n += len(items)
		}
		return n < maxMsgs
	})
	if err != nil {
		return nil
	}
	msgs := make([]HistoryMessage, 0, n)
	for i := len(groups) - 1; i >= 0; i-- {
		msgs = append(msgs, groups[i]...)
	}
	if len(msgs) > maxMsgs {
		msgs = msgs[len(msgs)-maxMsgs:]
	}
	return msgs
}

// claudeHistoryItems converts one Claude transcript line into history items, skipping
// internal rows (meta, sidechain, compaction summaries, task notifications, command echoes).
func claudeHistoryItems(line []byte) []HistoryMessage {
	var row struct {
		Type                      string          `json:"type"`
		IsMeta                    bool            `json:"isMeta"`
		IsSidechain               bool            `json:"isSidechain"`
		IsCompactSummary          bool            `json:"isCompactSummary"`
		IsVisibleInTranscriptOnly bool            `json:"isVisibleInTranscriptOnly"`
		Timestamp                 string          `json:"timestamp"`
		Message                   json.RawMessage `json:"message"`
	}
	if json.Unmarshal(line, &row) != nil || claudeRowHidden(row.IsMeta, row.IsSidechain, row.IsCompactSummary, row.IsVisibleInTranscriptOnly) {
		return nil
	}
	ts, _ := time.Parse(time.RFC3339, row.Timestamp)
	switch row.Type {
	case "user":
		rawTxt, imgs := extractClaudeUserContent(row.Message)
		txt := CleanUserPrompt(rawTxt)
		if len(imgs) > 0 {
			badge := fmt.Sprintf("▸ 📎 %d image(s)", len(imgs))
			if txt == "" {
				txt = badge
			} else if !strings.HasPrefix(txt, "▸ 📎") {
				txt = badge + "\n" + txt
			}
		}
		if txt != "" {
			return []HistoryMessage{{Role: "user", Text: txt, Images: imgs, Timestamp: ts}}
		}
	case "assistant":
		return extractClaudeAssistantItems(row.Message, ts)
	}
	return nil
}

func extractClaudeAssistantItems(raw json.RawMessage, ts time.Time) []HistoryMessage {
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &m) != nil || len(m.Content) == 0 {
		return nil
	}
	var str string
	if json.Unmarshal(m.Content, &str) == nil {
		if str = strings.TrimSpace(str); str != "" {
			return []HistoryMessage{{Role: "assistant", Text: str, Timestamp: ts}}
		}
		return nil
	}
	var blocks []struct {
		Type  string          `json:"type"`
		Text  string          `json:"text"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(m.Content, &blocks) != nil {
		return nil
	}
	var out []HistoryMessage
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if t := strings.TrimSpace(b.Text); t != "" {
				out = append(out, HistoryMessage{Role: "assistant", Text: t, Timestamp: ts})
			}
		case "tool_use":
			if b.Name == "TodoWrite" {
				if steps := ParseStepsFromArgs(b.Input); len(steps) > 0 {
					out = append(out, HistoryMessage{Role: "plan", Steps: steps, Timestamp: ts})
				}
				continue
			}
			if b.Name != "" {
				out = append(out, HistoryMessage{
					Role:      "tool",
					ToolName:  b.Name,
					ToolInfo:  summarizeToolArgs(b.Input),
					ToolState: core.ToolCompleted,
					Timestamp: ts,
				})
			}
		}
	}
	return out
}

func hydrateCodex(ctx context.Context, s Session, maxMsgs int) []HistoryMessage {
	msgs := fetchCodexHistory(ctx, s)
	if len(msgs) > maxMsgs {
		msgs = msgs[len(msgs)-maxMsgs:]
	}
	return msgs
}

func hydrateCodexTurns(ctx context.Context, s Session, minTurns, maxItems int) HydrateResult {
	msgs := fetchCodexHistory(ctx, s)
	if len(msgs) == 0 {
		return HydrateResult{}
	}
	turns := 0
	count := 0
	start := 0
	hasMore := false
	for i := len(msgs) - 1; i >= 0; i-- {
		count++
		if msgs[i].Role == "user" {
			turns++
		}
		if turns >= minTurns || count >= maxItems {
			start = i
			if start > 0 {
				hasMore = true
			}
			break
		}
	}
	return finalizeHydrateTurns(msgs[start:], maxItems, hasMore)
}

func fetchCodexHistory(ctx context.Context, s Session) []HistoryMessage {
	bin := resolveBin("codex")
	raw, err := codexOneShot(ctx, bin, false, []any{
		map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params": map[string]any{
				"clientInfo":   map[string]any{"name": "dxh", "title": "Dexian Harness", "version": core.Version},
				"capabilities": map[string]any{"experimentalApi": true},
			},
		},
		map[string]any{"jsonrpc": "2.0", "method": "initialized"},
		map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "thread/read",
			"params":  map[string]any{"threadId": s.SessionID, "includeTurns": true},
		},
	}, 2)
	if err != nil {
		return nil
	}

	var resp struct {
		Thread struct {
			Turns []struct {
				Items []struct {
					Type    string          `json:"type"`
					Text    string          `json:"text"`
					Command string          `json:"command"`
					Status  string          `json:"status"`
					Content json.RawMessage `json:"content"`
				} `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return nil
	}

	var msgs []HistoryMessage
	for _, turn := range resp.Thread.Turns {
		for _, item := range turn.Items {
			switch item.Type {
			case "userMessage":
				txt := item.Text
				var imgs []HistoryImage
				if len(item.Content) > 0 {
					cTxt, cImgs := extractCodexUserContent(item.Content)
					if txt == "" {
						txt = cTxt
					}
					imgs = cImgs
				}
				if len(imgs) > 0 {
					badge := fmt.Sprintf("▸ 📎 %d image(s)", len(imgs))
					if strings.TrimSpace(txt) == "" {
						txt = badge
					} else if !strings.HasPrefix(strings.TrimSpace(txt), "▸ 📎") {
						txt = badge + "\n" + strings.TrimSpace(txt)
					}
				}
				if txt != "" {
					msgs = append(msgs, HistoryMessage{Role: "user", Text: txt, Images: imgs})
				}
			case "agentMessage":
				txt := item.Text
				if txt == "" {
					txt = extractTextArray(item.Content)
				}
				if txt != "" {
					msgs = append(msgs, HistoryMessage{Role: "assistant", Text: txt})
				}
			case "commandExecution":
				st := core.ToolCompleted
				if strings.EqualFold(item.Status, "failed") || strings.EqualFold(item.Status, "declined") {
					st = core.ToolFailed
				}
				msgs = append(msgs, HistoryMessage{Role: "tool", ToolName: "shell", ToolInfo: item.Command, ToolState: st})
			case "fileChange":
				st := core.ToolCompleted
				if strings.EqualFold(item.Status, "failed") || strings.EqualFold(item.Status, "declined") {
					st = core.ToolFailed
				}
				msgs = append(msgs, HistoryMessage{Role: "tool", ToolName: "file_change", ToolInfo: "edited files", ToolState: st})
			}
		}
	}
	return msgs
}

// LocateTranscript finds the native on-disk transcript/rollout file for a session if present.
func LocateTranscript(h core.Harness, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	switch h {
	case core.HarnessAgy:
		candidates := []string{
			filepath.Join(home, ".gemini", "antigravity-cli", "brain", sessionID, ".system_generated", "logs", "transcript_full.jsonl"),
			filepath.Join(home, ".gemini", "antigravity-cli", "brain", sessionID, ".system_generated", "logs", "transcript.jsonl"),
			filepath.Join(home, ".gemini", "antigravity", "brain", sessionID, ".system_generated", "logs", "transcript_full.jsonl"),
			filepath.Join(home, ".gemini", "antigravity", "brain", sessionID, ".system_generated", "logs", "transcript.jsonl"),
		}
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
	case core.HarnessClaude:
		matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", sessionID+".jsonl"))
		if len(matches) > 0 {
			return matches[0]
		}
	case core.HarnessCodex:
		// Codex stores rollouts under ~/.codex/sessions/YYYY/MM/DD/rollout-...-<threadID>.jsonl
		matches, _ := filepath.Glob(filepath.Join(home, ".codex", "sessions", "*", "*", "*", "*"+sessionID+"*.jsonl"))
		if len(matches) > 0 {
			return matches[len(matches)-1]
		}
	}
	return ""
}

// ProbeSessionModelEffort reads the tail of a native transcript file to extract
// the most recent model (and embedded effort tier, if present) used in the session.
func ProbeSessionModelEffort(h core.Harness, path string) (model, effort string) {
	r := ProbeLastReply(h, path)
	return r.Model, r.Effort
}

// Reply is the most recent reply in a native transcript that names its model.
type Reply struct {
	Model, Effort string
	// ID tells one reply from another: the row's uuid where the harness writes one, or else
	// the row itself. The transcript also changes for bookkeeping (Claude appends cost-state
	// and last-prompt rows when a process exits or resumes); the ID shows whether a new reply
	// actually arrived.
	ID string
}

// ProbeLastReply finds the most recent reply in a native transcript that names its model.
// Rows Claude writes for itself (API errors and the like, model "<synthetic>") are skipped:
// no turn ran on that.
func ProbeLastReply(h core.Harness, path string) Reply {
	if path == "" {
		return Reply{}
	}
	lines := readTailLines(path, 65536, 30)
	for i := len(lines) - 1; i >= 0; i-- {
		switch h {
		case core.HarnessAgy:
			var row struct {
				Type  string `json:"type"`
				Model string `json:"model"`
			}
			if json.Unmarshal(lines[i], &row) == nil && row.Type == "PLANNER_RESPONSE" && realModel(row.Model) {
				return Reply{Model: strings.TrimSpace(row.Model), ID: string(lines[i])}
			}
		case core.HarnessClaude:
			var row struct {
				Type    string `json:"type"`
				UUID    string `json:"uuid"`
				Message struct {
					Model string `json:"model"`
				} `json:"message"`
			}
			if json.Unmarshal(lines[i], &row) == nil && row.Type == "assistant" && realModel(row.Message.Model) {
				id := row.UUID
				if id == "" {
					id = string(lines[i])
				}
				return Reply{Model: strings.TrimSpace(row.Message.Model), ID: id}
			}
		}
	}
	return Reply{}
}

func realModel(m string) bool {
	m = strings.TrimSpace(m)
	return m != "" && !strings.HasPrefix(m, "<")
}

// SplitModelEffort splits an encoded effort suffix (e.g. "gemini-4-neon-high" -> "gemini-4-neon", "high")
// when effort isn't already specified separately.
func SplitModelEffort(model, effort string) (string, string) {
	model = strings.TrimSpace(model)
	effort = strings.TrimSpace(effort)
	if model == "" {
		return "", effort
	}
	low := strings.ToLower(model)
	for _, tier := range []string{"xhigh", "medium", "high", "low", "max"} {
		suffix := "-" + tier
		if strings.HasSuffix(low, suffix) {
			base := model[:len(model)-len(suffix)]
			if effort == "" {
				return base, tier
			}
			if strings.EqualFold(effort, tier) {
				return base, effort
			}
			return model, effort
		}
	}
	return model, effort
}

func lastAgyMessageTime(path string) time.Time {
	lines := readTailLines(path, 65536, 24)
	var latest time.Time
	for _, ln := range lines {
		var row struct {
			Type      string `json:"type"`
			CreatedAt string `json:"created_at"`
		}
		if json.Unmarshal(ln, &row) == nil && (row.Type == "USER_INPUT" || row.Type == "PLANNER_RESPONSE") && row.CreatedAt != "" {
			if ts, err := time.Parse(time.RFC3339Nano, row.CreatedAt); err == nil && ts.After(latest) {
				latest = ts
			} else if ts, err := time.Parse(time.RFC3339, row.CreatedAt); err == nil && ts.After(latest) {
				latest = ts
			}
		}
	}
	return latest
}

func agyTranscriptPath(s Session) string {
	if s.Transcript != "" {
		return s.Transcript
	}
	return LocateTranscript(core.HarnessAgy, s.SessionID)
}

func hydrateAgy(ctx context.Context, s Session, maxMsgs int) []HistoryMessage {
	path := agyTranscriptPath(s)
	if path == "" {
		return nil
	}
	return hydrateTail(ctx, path, maxMsgs, agyHistoryItems)
}

// agyHistoryItems converts one agy transcript line into history items.
func agyHistoryItems(line []byte) []HistoryMessage {
	var row struct {
		Type      string `json:"type"`
		Source    string `json:"source"`
		Content   string `json:"content"`
		Thinking  string `json:"thinking"`
		CreatedAt string `json:"created_at"`
		ToolCalls []struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"tool_calls"`
	}
	if json.Unmarshal(line, &row) != nil {
		return nil
	}
	ts, _ := time.Parse(time.RFC3339, row.CreatedAt)
	var msgs []HistoryMessage
	switch row.Type {
	case "USER_INPUT":
		if txt := CleanUserPrompt(row.Content); txt != "" {
			msgs = append(msgs, HistoryMessage{
				Role:      "user",
				Text:      txt,
				Images:    extractUploadedImagePaths(row.Content),
				Timestamp: ts,
			})
		}
	case "PLANNER_RESPONSE":
		if th := strings.TrimSpace(row.Thinking); th != "" {
			msgs = append(msgs, HistoryMessage{Role: "thinking", Text: th, Timestamp: ts})
		}
		for _, tc := range row.ToolCalls {
			if tc.Name == "update_steps" {
				if steps := ParseStepsFromArgs(tc.Args); len(steps) > 0 {
					msgs = append(msgs, HistoryMessage{Role: "plan", Steps: steps, Timestamp: ts})
				}
				continue
			}
			if tc.Name != "" {
				msgs = append(msgs, HistoryMessage{
					Role:      "tool",
					ToolName:  tc.Name,
					ToolInfo:  summarizeToolArgs(tc.Args),
					ToolState: core.ToolCompleted,
					Timestamp: ts,
				})
			}
		}
		if txt := strings.TrimSpace(row.Content); txt != "" {
			msgs = append(msgs, HistoryMessage{Role: "assistant", Text: txt, Timestamp: ts})
		}
	}
	return msgs
}

// ParseStepsFromArgs extracts checklist items from agy `update_steps` or Claude `TodoWrite` args
// (handling both JSON array and JSON-encoded string formats).
func ParseStepsFromArgs(raw json.RawMessage) []core.StepItem {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var wrapper struct {
		Steps json.RawMessage `json:"steps"`
		Todos json.RawMessage `json:"todos"`
	}
	if json.Unmarshal(raw, &wrapper) != nil {
		return nil
	}
	listRaw := wrapper.Steps
	if len(listRaw) == 0 {
		listRaw = wrapper.Todos
	}
	if len(listRaw) == 0 {
		return nil
	}
	// Handle JSON-encoded string (e.g. agy transcript.jsonl encodes args.steps as a JSON string).
	var encodedStr string
	if json.Unmarshal(listRaw, &encodedStr) == nil && strings.HasPrefix(strings.TrimSpace(encodedStr), "[") {
		listRaw = []byte(encodedStr)
	}
	var items []struct {
		Title   string `json:"title"`
		Content string `json:"content"`
		Step    string `json:"step"`
		Status  string `json:"status"`
	}
	if json.Unmarshal(listRaw, &items) != nil || len(items) == 0 {
		return nil
	}
	out := make([]core.StepItem, 0, len(items))
	for _, it := range items {
		title := strings.TrimSpace(it.Title)
		if title == "" {
			title = strings.TrimSpace(it.Content)
		}
		if title == "" {
			title = strings.TrimSpace(it.Step)
		}
		if title == "" {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(it.Status))
		switch st {
		case "completed", "done":
			st = "done"
		case "in_progress", "running", "active":
			st = "in_progress"
		case "failed", "error":
			st = "failed"
		case "skipped":
			st = "skipped"
		default:
			st = "pending"
		}
		out = append(out, core.StepItem{Title: title, Status: st})
	}
	return out
}

// CleanUserPrompt strips harness-injected XML envelopes (such as agy's
// <USER_REQUEST> / <ADDITIONAL_METADATA> / <CONTEXT_SUMMARY> wrappers and
// Claude/Codex metadata tags) so only the user's actual message is shown.
func CleanUserPrompt(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// If <USER_REQUEST>...</USER_REQUEST> is present, extract its inner content directly.
	if start := strings.Index(s, "<USER_REQUEST>"); start >= 0 {
		inner := s[start+len("<USER_REQUEST>"):]
		if end := strings.Index(inner, "</USER_REQUEST>"); end >= 0 {
			inner = strings.TrimSpace(core.StripAgentMessageMeta(inner[:end]))
			imgNote := extractUploadedImageNote(s)
			if inner != "" && imgNote != "" {
				return imgNote + "\n" + inner
			}
			if inner != "" {
				return inner
			}
			return imgNote
		}
	}
	// Claude Code records its own bookkeeping (background-task notifications, slash-command
	// echoes and their local output) as "user" rows; a message that starts with one of those
	// envelopes is not something the user typed.
	if s = stripLeadingClaudeEnvelopes(s); s == "" {
		return ""
	}
	if strings.HasPrefix(s, "Caveat: The messages below were generated by the user while running local commands") {
		return ""
	}
	// Otherwise strip known harness metadata blocks.
	for _, tag := range []string{
		"ADDITIONAL_METADATA",
		"CONTEXT_SUMMARY",
		"system-reminder",
		"environment_context",
	} {
		openTag := "<" + tag + ">"
		closeTag := "</" + tag + ">"
		for {
			start := strings.Index(s, openTag)
			if start < 0 {
				break
			}
			end := strings.Index(s[start:], closeTag)
			if end < 0 {
				s = strings.TrimSpace(s[:start])
				break
			}
			s = strings.TrimSpace(s[:start] + "\n" + s[start+end+len(closeTag):])
		}
	}
	return strings.TrimSpace(core.StripAgentMessageMeta(s))
}

// claudeEnvelopeTags wrap rows Claude Code writes as type "user" that are not user prompts.
var claudeEnvelopeTags = []string{
	"task-notification",
	"command-name",
	"command-message",
	"command-args",
	"local-command-stdout",
	"local-command-stderr",
	"local-command-caveat",
	"user-prompt-submit-hook",
	// The user's own `!` shell commands and their output: shown in Claude's transcript as
	// user rows, but not a prompt (or a reply to the agent's question).
	"bash-input",
	"bash-stdout",
	"bash-stderr",
}

// stripLeadingClaudeEnvelopes removes Claude bookkeeping envelopes from the start of s. Only
// leading envelopes count, so a real prompt that quotes such a tag mid-text is kept intact.
func stripLeadingClaudeEnvelopes(s string) string {
	for strings.HasPrefix(s, "<") {
		matched := false
		for _, tag := range claudeEnvelopeTags {
			openTag := "<" + tag + ">"
			if !strings.HasPrefix(s, openTag) {
				continue
			}
			closeTag := "</" + tag + ">"
			end := strings.Index(s, closeTag)
			if end < 0 {
				return ""
			}
			s = strings.TrimSpace(s[end+len(closeTag):])
			matched = true
			break
		}
		if !matched {
			break
		}
	}
	return s
}

// claudeRowHidden reports whether a Claude transcript row is internal (meta, sidechain,
// compaction summary, transcript-only) rather than part of the visible conversation.
func claudeRowHidden(isMeta, isSidechain, isCompactSummary, isVisibleInTranscriptOnly bool) bool {
	return isMeta || isSidechain || isCompactSummary || isVisibleInTranscriptOnly
}

func extractUploadedImageNote(raw string) string {
	const marker = "The user has uploaded "
	idx := strings.Index(raw, marker)
	if idx < 0 {
		return ""
	}
	rest := raw[idx+len(marker):]
	end := strings.Index(rest, " image")
	if end <= 0 || end > 8 {
		return ""
	}
	count := strings.TrimSpace(rest[:end])
	if count == "" {
		return ""
	}
	return fmt.Sprintf("▸ 📎 %s image(s)", count)
}

const (
	maxHistoryImagesPerMsg = 8
	maxHistoryImageBytes   = 20 << 20
)

// StripUserImageBadge removes a leading "▸ 📎 N image(s)..." badge line from a user prompt so
// callers rendering visual thumbnails/chips or matching normalized prompt keys don't duplicate it.
func StripUserImageBadge(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "▸ 📎 ") {
		return s
	}
	first, rest, hasNL := strings.Cut(s, "\n")
	if !strings.Contains(first, "image(s)") {
		return s
	}
	if !hasNL {
		return ""
	}
	return strings.TrimSpace(rest)
}

// extractUploadedImagePaths extracts file paths listed under agy's
// "The user has uploaded N image(s):\n- /path/..." metadata section.
func extractUploadedImagePaths(raw string) []HistoryImage {
	const marker = "The user has uploaded "
	idx := strings.Index(raw, marker)
	if idx < 0 {
		return nil
	}
	rest := raw[idx+len(marker):]
	nl := strings.IndexByte(rest, '\n')
	if nl < 0 {
		return nil
	}
	rest = rest[nl+1:]
	var imgs []HistoryImage
	for _, line := range strings.Split(rest, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "- ") {
			break
		}
		p := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
		if p == "" {
			continue
		}
		imgs = append(imgs, HistoryImage{Path: p, Name: filepath.Base(p)})
		if len(imgs) >= maxHistoryImagesPerMsg {
			break
		}
	}
	return imgs
}

func decodeDataURIImage(raw string, idx int) (HistoryImage, bool) {
	if !strings.HasPrefix(raw, "data:image/") {
		return HistoryImage{}, false
	}
	meta, b64, ok := strings.Cut(raw, ",")
	if !ok || !strings.HasSuffix(meta, ";base64") {
		return HistoryImage{}, false
	}
	mime := strings.TrimSuffix(strings.TrimPrefix(meta, "data:"), ";base64")
	if len(b64) > (maxHistoryImageBytes*4)/3+16 {
		return HistoryImage{}, false
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(data) == 0 || len(data) > maxHistoryImageBytes {
		return HistoryImage{}, false
	}
	ext := extForImageMime(mime)
	return HistoryImage{
		Name:     fmt.Sprintf("image-%d%s", idx+1, ext),
		MimeType: mime,
		Data:     data,
	}, true
}

func extForImageMime(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".png"
	}
}

func extractClaudeUserContent(raw json.RawMessage) (string, []HistoryImage) {
	if len(raw) == 0 {
		return "", nil
	}
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &m) != nil || len(m.Content) == 0 {
		return "", nil
	}
	var str string
	if json.Unmarshal(m.Content, &str) == nil {
		str = strings.TrimSpace(str)
		if strings.HasPrefix(str, "<command-") || strings.HasPrefix(str, "<local-command") {
			return "", nil
		}
		return str, nil
	}
	var arr []struct {
		Type   string `json:"type"`
		Text   string `json:"text"`
		Source *struct {
			Type      string `json:"type"`
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		} `json:"source"`
	}
	if json.Unmarshal(m.Content, &arr) != nil {
		return "", nil
	}
	var parts []string
	var imgs []HistoryImage
	for _, it := range arr {
		switch it.Type {
		case "", "text", "input_text", "output_text":
			if txt := strings.TrimSpace(it.Text); txt != "" {
				parts = append(parts, txt)
			}
		case "image":
			if len(imgs) >= maxHistoryImagesPerMsg || it.Source == nil || it.Source.Type != "base64" {
				continue
			}
			b64 := strings.TrimSpace(it.Source.Data)
			if len(b64) == 0 || len(b64) > (maxHistoryImageBytes*4)/3+16 {
				continue
			}
			data, err := base64.StdEncoding.DecodeString(b64)
			if err != nil || len(data) == 0 || len(data) > maxHistoryImageBytes {
				continue
			}
			mime := strings.TrimSpace(it.Source.MediaType)
			imgs = append(imgs, HistoryImage{
				Name:     fmt.Sprintf("image-%d%s", len(imgs)+1, extForImageMime(mime)),
				MimeType: mime,
				Data:     data,
			})
		}
	}
	return strings.Join(parts, "\n"), imgs
}

func extractCodexUserContent(raw json.RawMessage) (string, []HistoryImage) {
	var arr []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Path     string `json:"path"`
		URL      string `json:"url"`
		ImageURL string `json:"image_url"`
	}
	if json.Unmarshal(raw, &arr) != nil {
		return "", nil
	}
	var parts []string
	var imgs []HistoryImage
	for _, it := range arr {
		switch it.Type {
		case "", "text", "input_text", "output_text":
			if txt := strings.TrimSpace(it.Text); txt != "" {
				parts = append(parts, txt)
			}
		case "localImage", "local_image":
			if len(imgs) < maxHistoryImagesPerMsg && strings.TrimSpace(it.Path) != "" {
				p := strings.TrimSpace(it.Path)
				imgs = append(imgs, HistoryImage{Path: p, Name: filepath.Base(p)})
			}
		case "image", "input_image":
			if len(imgs) >= maxHistoryImagesPerMsg {
				continue
			}
			u := strings.TrimSpace(it.URL)
			if u == "" {
				u = strings.TrimSpace(it.ImageURL)
			}
			if img, ok := decodeDataURIImage(u, len(imgs)); ok {
				imgs = append(imgs, img)
			}
		}
	}
	return strings.Join(parts, "\n"), imgs
}

func summarizeToolArgs(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		for _, k := range []string{"Path", "file_path", "path", "CommandLine", "command", "cmd", "toolSummary", "query", "Role", "TypeName", "Action", "name"} {
			if v, ok := m[k]; ok {
				if s, ok := v.(string); ok {
					s = unquoteJSONArg(s)
					if strings.TrimSpace(s) != "" {
						// Preserve full path (no early truncation) so the renderer can extract clean basenames!
						return core.OneLine(s, 220)
					}
				}
			}
		}
	}
	return ""
}

// unquoteJSONArg unwraps agy's double-JSON-encoded string arg values (e.g. "\"Sheet Engineer\"" -> "Sheet Engineer").
func unquoteJSONArg(s string) string {
	t := strings.TrimSpace(s)
	if len(t) >= 2 && t[0] == '"' && t[len(t)-1] == '"' {
		var out string
		if json.Unmarshal([]byte(t), &out) == nil {
			return out
		}
	}
	return s
}

// --- Helpers ---

// rpcOneShot spawns a JSON-RPC stdio server, sends requests sequentially, and returns the
// result for targetID. It gives up when ctx ends, even if the server (or a child it started)
// keeps its output open without answering.
func rpcOneShot(ctx context.Context, bin string, args []string, msgs []any, targetID int) (json.RawMessage, error) {
	cmd := harnessCmd(ctx, bin, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		if isMissingBinaryErr(err) {
			return nil, nil
		}
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		if isMissingBinaryErr(err) {
			return nil, nil
		}
		return nil, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	defer func() {
		close(done)
		_ = stdin.Close()
		_ = killProcessGroup(cmd)
		_ = cmd.Wait()
	}()

	for _, m := range msgs {
		b, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		if _, err := stdin.Write(append(b, '\n')); err != nil {
			return nil, err
		}
	}

	// Read replies on a goroutine so a server that never answers can't block us past ctx.
	type reply struct {
		line []byte
		err  error
	}
	replies := make(chan reply)
	go func() {
		br := bufio.NewReaderSize(stdout, 1024*1024)
		for {
			line, err := br.ReadBytes('\n')
			select {
			case replies <- reply{line, err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()

	targetStr := fmt.Sprintf("%d", targetID)
	for {
		var line []byte
		var err error
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%s didn't answer in time: %w", filepath.Base(bin), ctx.Err())
		case r := <-replies:
			line, err = r.line, r.err
		}
		if len(line) > 0 {
			var env struct {
				ID     json.RawMessage `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(line, &env) == nil && strings.TrimSpace(string(env.ID)) == targetStr {
				if env.Error != nil {
					return nil, fmt.Errorf("rpc error %d: %s", env.Error.Code, env.Error.Message)
				}
				return env.Result, nil
			}
		}
		if err != nil {
			return nil, fmt.Errorf("read %s response: %w", filepath.Base(bin), err)
		}
	}
}

func extractClaudeMessageText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &m) != nil || len(m.Content) == 0 {
		return ""
	}
	var str string
	if json.Unmarshal(m.Content, &str) == nil {
		str = strings.TrimSpace(str)
		if strings.HasPrefix(str, "<command-") || strings.HasPrefix(str, "<local-command") {
			return ""
		}
		return str
	}
	return extractTextArray(m.Content)
}

func extractTextArray(raw json.RawMessage) string {
	var arr []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &arr) != nil {
		return ""
	}
	var parts []string
	for _, it := range arr {
		switch it.Type {
		case "", "text", "input_text", "output_text":
			if txt := strings.TrimSpace(it.Text); txt != "" {
				parts = append(parts, txt)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func normalizeStatus(runState string, rawStatus json.RawMessage) string {
	s := strings.ToLower(strings.TrimSpace(runState))
	if s == "" && len(rawStatus) > 0 && string(rawStatus) != "null" {
		var str string
		if json.Unmarshal(rawStatus, &str) == nil {
			s = strings.ToLower(strings.TrimSpace(str))
		} else {
			var obj struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(rawStatus, &obj) == nil {
				s = strings.ToLower(strings.TrimSpace(obj.Type))
			}
		}
	}
	switch {
	case strings.Contains(s, "running"), strings.Contains(s, "active"), strings.Contains(s, "progress"):
		return "running"
	case strings.Contains(s, "wait"), strings.Contains(s, "approval"), strings.Contains(s, "input"):
		return "needs_input"
	case strings.Contains(s, "archiv"):
		return "archived"
	default:
		return "idle"
	}
}

func parseFlexibleTime(raw json.RawMessage) time.Time {
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}
	}
	var str string
	if json.Unmarshal(raw, &str) == nil && str != "" {
		if t, err := time.Parse(time.RFC3339Nano, str); err == nil {
			return t
		}
		if t, err := time.Parse(time.RFC3339, str); err == nil {
			return t
		}
	}
	var num int64
	if json.Unmarshal(raw, &num) == nil && num > 0 {
		switch {
		case num > 1e15:
			return time.Unix(0, num)
		case num > 1e12:
			return time.UnixMilli(num)
		default:
			return time.Unix(num, 0)
		}
	}
	return time.Time{}
}

func isMissingBinaryErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "executable file not found") || strings.Contains(msg, "no such file or directory")
}

func resolveBin(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, c := range []string{
			filepath.Join(home, ".local", "bin", name),
			filepath.Join("/opt/homebrew/bin", name),
			filepath.Join("/usr/local/bin", name),
		} {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
	}
	return name
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
