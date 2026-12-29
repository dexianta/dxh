// Core types, execution budgets, immutable /evidence store with lineage,
// ephemeral /work scratchpad, and frozen staged proposals for DXH Work's VSH harness.

package work

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/store"
)

const (
	// Harness modes for Config.Harness.
	HarnessClassic = "classic"
	HarnessVSH     = "vsh"

	// Tool names exposed to the LLM in VSH mode.
	vshExecToolName          = "exec"
	vshCommitChangesToolName = "commit_changes"

	// Per-exec limits (enforced inside Monty's WASM allocator + host bridge).
	vshMaxScriptBytes         = 32 << 10         // 32 KiB Python script source
	vshMaxWasmMemoryBytes     = 16 << 20         // 16 MiB WASM allocator ceiling
	vshMaxWasmCPUTime         = 5 * time.Second  // Bytecode execution CPU cap
	vshMaxExecWallTime        = 45 * time.Second // Total wall time incl. CLI/HTTP host calls
	vshMaxRecursionDepth      = 100              // Python call-stack depth
	vshMaxHostCallsPerExec    = 32               // Max VFS/ops/work/check calls per exec
	vshMaxExtCallsPerExec     = 12               // Max CLI/HTTP external calls per exec
	vshMaxPreviewRows         = 200              // Rows materialized directly into Python
	vshMaxPreviewTextBytes    = 32 << 10         // Max text preview materialized into Python
	vshMaxExecStdoutBytes     = 16 << 10         // Max print() stdout returned to model
	vshMaxExecOutputBytes     = 48 << 10         // Max JSON output returned from exec tool
	vshMaxEvidenceStoredBytes = 2 << 20          // Max bytes held in one host evidence entry

	// Aggregate per-turn budgets across multiple exec calls in one user turn.
	vshMaxHostCallsPerRun  = 128
	vshMaxExtCallsPerRun   = 48
	vshMaxWorkFiles        = 32
	vshMaxWorkBytes        = 2 << 20
	vshMaxProposalsPerRun  = 8
	vshMaxProposalsSession = 64
	vshMaxProposalItems    = 16
	vshMaxEvidenceEntries  = 64
	vshDefaultListLimit    = 50
	vshMaxListLimit        = 200
)

// vshListEntry is one directory item returned by vfs.ls or vfs.find.
type vshListEntry struct {
	Path        string         `json:"path"`
	Kind        string         `json:"kind"`
	ID          string         `json:"id,omitempty"`
	Name        string         `json:"name,omitempty"`
	Description string         `json:"description,omitempty"`
	Meta        map[string]any `json:"meta,omitempty"`
}

// vshListPage carries explicit cursor and completeness metadata so models never
// confuse a truncated page with the entire directory or result set.
type vshListPage struct {
	Path       string         `json:"path"`
	Entries    []vshListEntry `json:"entries"`
	NextCursor string         `json:"next_cursor,omitempty"`
	TotalShown int            `json:"total_shown"`
	Complete   bool           `json:"complete"`
}

// vshEvidenceEntry is an immutable host-issued observation or derived computation
// stored under /evidence/ev_N. Large payloads stay in the host while Python scripts
// work with bounded previews and exact evidence_id handles.
type vshEvidenceEntry struct {
	EvidenceID string           `json:"evidence_id"`
	CallID     string           `json:"call_id"`
	Kind       string           `json:"kind"` // "file" | "cli" | "http" | "derived"
	Source     string           `json:"source"`
	ParentIDs  []string         `json:"parent_ids,omitempty"`
	Summary    string           `json:"summary"`
	SHA256     string           `json:"sha256,omitempty"`
	Truncated  bool             `json:"truncated,omitempty"`
	TotalRows  *int             `json:"total_rows,omitempty"`
	Columns    []string         `json:"columns,omitempty"`
	RawText    string           `json:"-"`
	Rows       []map[string]any `json:"-"`
	Data       any              `json:"-"`
	CreatedAt  time.Time        `json:"created_at"`
}

// vshEvidenceDescriptor is a compact summary returned in exec output so the model
// always sees exact host-recorded evidence_id handles outside stdout.
type vshEvidenceDescriptor struct {
	EvidenceID string   `json:"evidence_id"`
	CallID     string   `json:"call_id"`
	Kind       string   `json:"kind"`
	Source     string   `json:"source"`
	ParentIDs  []string `json:"parent_ids,omitempty"`
	RowCount   *int     `json:"row_count,omitempty"`
	Truncated  bool     `json:"truncated,omitempty"`
	Summary    string   `json:"summary"`
}

// vshCheckRecord records one explicit deterministic check.* invocation during exec.
type vshCheckRecord struct {
	Kind   string `json:"kind"`
	Label  string `json:"label,omitempty"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
}

// vshProposalItem is one frozen, validated change inside a vshProposal.
type vshProposalItem struct {
	Index          int            `json:"index"`
	ItemKey        string         `json:"item_key"`
	Kind           string         `json:"kind"`      // "file" | "cli" | "http"
	Operation      string         `json:"operation"` // "write" | "edit" | "run" | "call"
	Target         string         `json:"target"`    // file path, "cli:<name>", or "http:<name>.<ep>"
	Summary        string         `json:"summary"`
	ContentDigest  string         `json:"content_digest"`
	NeedsApproval  bool           `json:"needs_approval"`
	Mandatory      bool           `json:"mandatory"`
	FilePath       string         `json:"file_path,omitempty"`
	FileContent    string         `json:"file_content,omitempty"`
	OldText        string         `json:"old_text,omitempty"`
	NewText        string         `json:"new_text,omitempty"`
	ExpectedSHA256 string         `json:"expected_sha256,omitempty"`
	Integration    string         `json:"integration,omitempty"`
	CLIArgs        []string       `json:"cli_args,omitempty"`
	MatchedSub     string         `json:"matched_sub,omitempty"`
	HTTPEndpoint   string         `json:"http_endpoint,omitempty"`
	HTTPParams     map[string]any `json:"http_params,omitempty"`
	Warnings       []string       `json:"warnings,omitempty"`
}

// vshProposal is an immutable staged bundle frozen by ops.prepare_changes and bound
// to the exact session, project root, and normalized content digest.
type vshProposal struct {
	ProposalID    string            `json:"proposal_id"`
	Digest        string            `json:"digest"`
	SessionID     string            `json:"session_id"`
	ProjectRoot   string            `json:"project_root"`
	CreatedAt     time.Time         `json:"created_at"`
	NeedsApproval bool              `json:"needs_approval"`
	Mandatory     bool              `json:"mandatory"`
	Items         []vshProposalItem `json:"items"`
	Warnings      []string          `json:"warnings,omitempty"`
}

// vshCommitItemOutcome reports the explicit per-item result of commit_changes.
type vshCommitItemOutcome struct {
	Index   int    `json:"index"`
	ItemKey string `json:"item_key"`
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Status  string `json:"status"` // "committed" | "reused" | "failed" | "skipped"
	Summary string `json:"summary,omitempty"`
	Output  string `json:"output,omitempty"`
	Error   string `json:"error,omitempty"`
}

// vshWorkStore holds disposable per-session scratch files strictly under /work/.
type vshWorkStore struct {
	mu         sync.Mutex
	files      map[string]string
	totalBytes int
}

func newVSHWorkStore() *vshWorkStore {
	return &vshWorkStore{files: make(map[string]string)}
}

func normalizeWorkScratchPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("work path is required")
	}
	if strings.ContainsRune(p, 0) || strings.Contains(p, "\\") {
		return "", errors.New("work path contains invalid characters")
	}
	if strings.HasPrefix(p, "/work/") {
		p = strings.TrimPrefix(p, "/work/")
	} else if p == "/work" {
		return "", errors.New("work path must name a file under /work/")
	} else if strings.HasPrefix(p, "/") {
		return "", errors.New("work paths must stay under /work/")
	}
	clean := path.Clean("/" + p)
	clean = strings.TrimPrefix(clean, "/")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "..") || strings.Contains(clean, "/../") {
		return "", errors.New("work path escapes /work/")
	}
	if len(clean) > 160 {
		return "", errors.New("work path exceeds 160 characters")
	}
	return "/work/" + clean, nil
}

func (w *vshWorkStore) list() []map[string]any {
	w.mu.Lock()
	defer w.mu.Unlock()
	keys := slices.Sorted(maps.Keys(w.files))
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{"path": k, "bytes": len(w.files[k])})
	}
	return out
}

func (w *vshWorkStore) read(rawPath string) (string, string, error) {
	norm, err := normalizeWorkScratchPath(rawPath)
	if err != nil {
		return "", "", err
	}
	w.mu.Lock()
	content, ok := w.files[norm]
	w.mu.Unlock()
	if !ok {
		return "", "", fmt.Errorf("work file %q not found", norm)
	}
	return norm, content, nil
}

func (w *vshWorkStore) write(rawPath, content string) (string, error) {
	norm, err := normalizeWorkScratchPath(rawPath)
	if err != nil {
		return "", err
	}
	if len(content) > vshMaxWorkBytes/4 {
		return "", fmt.Errorf("work file %q exceeds %d bytes", norm, vshMaxWorkBytes/4)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	existing, exists := w.files[norm]
	if !exists && len(w.files) >= vshMaxWorkFiles {
		return "", fmt.Errorf("/work file limit reached (max %d files)", vshMaxWorkFiles)
	}
	nextTotal := w.totalBytes - len(existing) + len(content)
	if nextTotal > vshMaxWorkBytes {
		return "", fmt.Errorf("/work byte limit reached (max %d bytes)", vshMaxWorkBytes)
	}
	w.files[norm] = content
	w.totalBytes = nextTotal
	return norm, nil
}

func (w *vshWorkStore) remove(rawPath string) (string, bool, error) {
	norm, err := normalizeWorkScratchPath(rawPath)
	if err != nil {
		return "", false, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	existing, exists := w.files[norm]
	if !exists {
		return norm, false, nil
	}
	delete(w.files, norm)
	w.totalBytes -= len(existing)
	return norm, true, nil
}

// vshSessionState holds per-session evidence, /work scratchpad, frozen proposals, and
// per-turn resource accounting. Evidence & proposals survive across steps in the session
// while per-turn host-call counters reset on each new user prompt.
type vshSessionState struct {
	mu           sync.Mutex
	commitMu     sync.Mutex
	work         *vshWorkStore
	evidence     map[string]*vshEvidenceEntry
	evidenceSeq  int
	evidenceOrd  []string
	proposals    map[string]*vshProposal
	proposalOrd  []string
	proposalSeq  int
	runHostCalls int
	runExtCalls  int
	runProposals int

	// In-memory receipt fallback when Agent runs without a SQLite Store.
	memCommitKeys map[string]*store.WorkVSHCommitKey
	memReceipts   map[string]map[string]store.WorkVSHReceipt
}

func newVSHSessionState() *vshSessionState {
	return &vshSessionState{
		work:          newVSHWorkStore(),
		evidence:      make(map[string]*vshEvidenceEntry),
		proposals:     make(map[string]*vshProposal),
		memCommitKeys: make(map[string]*store.WorkVSHCommitKey),
		memReceipts:   make(map[string]map[string]store.WorkVSHReceipt),
	}
}

func (s *vshSessionState) resetTurnBudgets() {
	s.mu.Lock()
	s.runHostCalls = 0
	s.runExtCalls = 0
	s.runProposals = 0
	s.mu.Unlock()
}

func (s *vshSessionState) addEvidence(entry vshEvidenceEntry) *vshEvidenceEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evidenceSeq++
	entry.EvidenceID = fmt.Sprintf("ev_%d", s.evidenceSeq)
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	if entry.SHA256 == "" && entry.RawText != "" {
		sum := sha256.Sum256([]byte(entry.RawText))
		entry.SHA256 = hex.EncodeToString(sum[:])
	}
	cp := entry
	s.evidence[cp.EvidenceID] = &cp
	s.evidenceOrd = append(s.evidenceOrd, cp.EvidenceID)
	for len(s.evidenceOrd) > vshMaxEvidenceEntries {
		evict := s.evidenceOrd[0]
		s.evidenceOrd = s.evidenceOrd[1:]
		delete(s.evidence, evict)
	}
	return &cp
}

func (s *vshSessionState) getEvidence(id string) (*vshEvidenceEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.evidence[strings.TrimSpace(id)]
	return e, ok
}

func (s *vshSessionState) listEvidence() []*vshEvidenceEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*vshEvidenceEntry, 0, len(s.evidenceOrd))
	for _, id := range s.evidenceOrd {
		if e := s.evidence[id]; e != nil {
			out = append(out, e)
		}
	}
	return out
}

func (s *vshSessionState) saveProposal(p *vshProposal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runProposals >= vshMaxProposalsPerRun {
		return fmt.Errorf("run proposal limit reached (max %d proposals per turn)", vshMaxProposalsPerRun)
	}
	s.proposalSeq++
	s.runProposals++
	p.ProposalID = fmt.Sprintf("prop_%d", s.proposalSeq)
	s.proposals[p.ProposalID] = p
	s.proposalOrd = append(s.proposalOrd, p.ProposalID)
	for len(s.proposalOrd) > vshMaxProposalsSession {
		evict := s.proposalOrd[0]
		s.proposalOrd = s.proposalOrd[1:]
		delete(s.proposals, evict)
	}
	return nil
}

func (s *vshSessionState) getProposal(id string) (*vshProposal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.proposals[strings.TrimSpace(id)]
	return p, ok
}

func sha256HexJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
