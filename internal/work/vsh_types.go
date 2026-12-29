// Core types, execution budgets, immutable /evidence store with lineage,
// ephemeral /work scratchpad, and frozen staged proposals for DXH Work's VSH harness.

package work

import (
	"crypto/rand"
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

	// Per-exec limits (enforced inside Monty's WASM allocator + real Go CPU watchdog + host bridge).
	vshMaxScriptBytes          = 32 << 10         // 32 KiB Python script source
	vshMaxWasmMemoryBytes      = 16 << 20         // 16 MiB WASM allocator ceiling
	vshMaxWasmCPUTime          = 5 * time.Second   // Real active bytecode CPU cap
	vshMaxExecWallTime         = 120 * time.Second // Total wall time incl. batched CLI/HTTP host calls
	vshMaxRecursionDepth       = 100               // Python call-stack depth
	vshMaxHostCallsPerExec     = 32                // Max VFS/ops/work/check calls per exec
	vshMaxExtCallsPerExec      = 12                // Max CLI/HTTP external calls per exec
	vshMaxPreviewRows          = 200               // Rows materialized directly into Python
	vshMaxPreviewTextBytes     = 32 << 10          // Max text preview materialized into Python
	vshMaxShowBytes            = 16 << 10          // Max compact text returned by vfs.show()
	vshMaxReadManyPaths        = 10                // Max paths per vfs.read_many() batch
	vshMaxRecoveryPreviewBytes = 12 << 10          // Aggregate recovery preview budget on failed/silent exec
	vshMaxExecStdoutBytes      = 16 << 10         // Max print() stdout returned to model
	vshMaxExecOutputBytes      = 48 << 10         // Max valid JSON output returned from exec/commit tools
	vshMaxCheckKindBytes       = 32               // Max bytes retained for one check kind
	vshMaxCheckLabelBytes      = 160              // Max bytes retained for one check label
	vshMaxCheckDetailBytes     = 320              // Max bytes retained for one check detail
	vshMaxChecksPerExec        = 32               // Max check.* records retained per exec
	vshMaxChecksBytes          = 6 << 10          // Max cumulative check record bytes retained per exec
	vshMaxEvidenceStoredBytes  = 2 << 20          // Max estimated bytes held in one host evidence entry
	vshMaxSessionEvidenceBytes = 8 << 20          // Max cumulative retained bytes across all session evidence
	vshMaxProposalBytes        = 4 << 20          // Max estimated bytes in one frozen proposal
	vshMaxSessionProposalBytes = 8 << 20          // Max cumulative retained bytes across session proposals
	vshMaxTenantRetainedBytes  = 16 << 20         // Aggregate retained-memory cap per tenant across all sessions

	// Strict host-side table/JSON/query allocation limits (enforced BEFORE/DURING decoding).
	vshMaxJSONDepth    = 32
	vshMaxJSONNodes    = 100000
	vshMaxCSVColumns   = 128
	vshMaxCSVRows      = 10000
	vshMaxCSVCells     = 200000
	vshMaxQueryGroupBy = 8
	vshMaxQueryAggs    = 16
	vshMaxQueryGroups  = 5000

	// Aggregate per-turn budgets & concurrency caps across shared tenants.
	vshMaxGlobalConcurrentExec = 16
	vshMaxHostCallsPerRun      = 128
	vshMaxExtCallsPerRun       = 48
	vshMaxWorkFiles            = 32
	vshMaxWorkBytes            = 2 << 20
	vshMaxProposalsPerRun      = 8
	vshMaxProposalsSession     = 64
	vshMaxProposalItems        = 16
	vshMaxEvidenceEntries      = 64
	vshDefaultListLimit        = 50
	vshMaxListLimit            = 200
)

// vshGlobalExecSem caps concurrent VSH Python executions process-wide so no burst of tenants
// can saturate shared server CPU or memory.
var vshGlobalExecSem = make(chan struct{}, vshMaxGlobalConcurrentExec)

// vshTenantMemory tracks aggregate retained VSH memory (evidence + proposals + /work) per
// tenant DataDir across all open sessions so opening many sessions cannot multiply host RAM.
type vshTenantMemory struct {
	mu       sync.Mutex
	byTenant map[string]int
}

var globalVSHTenantMemory = &vshTenantMemory{byTenant: make(map[string]int)}

func (m *vshTenantMemory) reserve(tenant string, delta int) error {
	if tenant == "" || delta <= 0 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.byTenant[tenant]
	if cur+delta > vshMaxTenantRetainedBytes {
		return fmt.Errorf("tenant VSH retained memory budget exceeded (max %d bytes across active sessions)", vshMaxTenantRetainedBytes)
	}
	m.byTenant[tenant] = cur + delta
	return nil
}

func (m *vshTenantMemory) release(tenant string, delta int) {
	if tenant == "" || delta <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.byTenant[tenant] - delta
	if next <= 0 {
		delete(m.byTenant, tenant)
	} else {
		m.byTenant[tenant] = next
	}
}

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
// stored under /evidence/ev_<epoch>_<N>. Large payloads stay in the host while Python scripts
// work with bounded previews and exact evidence_id handles.
type vshEvidenceEntry struct {
	EvidenceID     string           `json:"evidence_id"`
	CallID         string           `json:"call_id"`
	Kind           string           `json:"kind"` // "file" | "cli" | "http" | "derived"
	Source         string           `json:"source"`
	ParentIDs      []string         `json:"parent_ids,omitempty"`
	Summary        string           `json:"summary"`
	SHA256         string           `json:"sha256,omitempty"`
	Truncated      bool             `json:"truncated,omitempty"`
	TotalRows      *int             `json:"total_rows,omitempty"`
	Columns        []string         `json:"columns,omitempty"`
	RawText        string           `json:"-"`
	Rows           []map[string]any `json:"-"`
	Data           any              `json:"-"`
	EstimatedBytes int              `json:"-"`
	CreatedAt      time.Time        `json:"created_at"`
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

// vshProposalItem is one frozen, validated change inside a vshProposal, bound to the exact
// file existence/revision or immutable integration catalog snapshot observed at staging time.
type vshProposalItem struct {
	Index          int                 `json:"index"`
	ItemKey        string              `json:"item_key"`
	Kind           string              `json:"kind"`      // "file" | "cli" | "http"
	Operation      string              `json:"operation"` // "write" | "edit" | "run" | "call"
	Target         string              `json:"target"`    // file path, "cli:<name>", or "http:<name>.<ep>"
	Summary        string              `json:"summary"`
	ContentDigest  string              `json:"content_digest"`
	NeedsApproval  bool                `json:"needs_approval"`
	Mandatory      bool                `json:"mandatory"`
	FilePath       string              `json:"file_path,omitempty"`
	FileContent    string              `json:"file_content,omitempty"`
	OldText        string              `json:"old_text,omitempty"`
	NewText        string              `json:"new_text,omitempty"`
	ExpectedAbsent bool                `json:"expected_absent,omitempty"`
	ExpectedSHA256 string              `json:"expected_sha256,omitempty"`
	Integration    string              `json:"integration,omitempty"`
	CLIArgs        []string            `json:"cli_args,omitempty"`
	MatchedSub     string              `json:"matched_sub,omitempty"`
	HTTPEndpoint   string              `json:"http_endpoint,omitempty"`
	HTTPParams     map[string]any      `json:"http_params,omitempty"`
	CatalogGen     uint64              `json:"-"`
	FrozenCLI      *IntegrationConfig  `json:"-"`
	FrozenHTTP     *IntegrationConfig  `json:"-"`
	FrozenEndpoint *HTTPEndpointConfig `json:"-"`
	Warnings       []string            `json:"warnings,omitempty"`
}

// vshProposal is an immutable staged bundle frozen by ops.prepare_changes and bound
// to the exact session, project root, catalog generation, and normalized content digest.
type vshProposal struct {
	ProposalID     string            `json:"proposal_id"`
	Digest         string            `json:"digest"`
	SessionID      string            `json:"session_id"`
	ProjectRoot    string            `json:"project_root"`
	CreatedAt      time.Time         `json:"created_at"`
	NeedsApproval  bool              `json:"needs_approval"`
	Mandatory      bool              `json:"mandatory"`
	Items          []vshProposalItem `json:"items"`
	EstimatedBytes int               `json:"-"`
	Warnings       []string          `json:"warnings,omitempty"`
}

// vshCommitItemOutcome reports the explicit per-item result of commit_changes.
type vshCommitItemOutcome struct {
	Index   int    `json:"index"`
	ItemKey string `json:"item_key"`
	Kind    string `json:"kind"`
	Target  string `json:"target"`
	Status  string `json:"status"` // "committed" | "reused" | "failed" | "unknown" | "skipped"
	Summary string `json:"summary,omitempty"`
	Output  string `json:"output,omitempty"`
	Error   string `json:"error,omitempty"`
}

// vshWorkStore holds disposable per-session scratch files strictly under /work/.
type vshWorkStore struct {
	mu         sync.Mutex
	closed     bool
	tenantKey  string
	files      map[string]string
	totalBytes int
}

func newVSHWorkStore(tenantKey string) *vshWorkStore {
	return &vshWorkStore{tenantKey: tenantKey, files: make(map[string]string)}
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
	if w.closed {
		return "", errors.New("VSH session is closed")
	}
	existing, exists := w.files[norm]
	if !exists && len(w.files) >= vshMaxWorkFiles {
		return "", fmt.Errorf("/work file limit reached (max %d files)", vshMaxWorkFiles)
	}
	nextTotal := w.totalBytes - len(existing) + len(content)
	if nextTotal > vshMaxWorkBytes {
		return "", fmt.Errorf("/work byte limit reached (max %d bytes)", vshMaxWorkBytes)
	}
	delta := len(content) - len(existing)
	if delta > 0 {
		if err := globalVSHTenantMemory.reserve(w.tenantKey, delta); err != nil {
			return "", err
		}
	} else if delta < 0 {
		globalVSHTenantMemory.release(w.tenantKey, -delta)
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
	if w.closed {
		return "", false, errors.New("VSH session is closed")
	}
	existing, exists := w.files[norm]
	if !exists {
		return norm, false, nil
	}
	delete(w.files, norm)
	w.totalBytes -= len(existing)
	globalVSHTenantMemory.release(w.tenantKey, len(existing))
	return norm, true, nil
}

func (w *vshWorkStore) releaseAll() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.totalBytes > 0 {
		globalVSHTenantMemory.release(w.tenantKey, w.totalBytes)
		w.totalBytes = 0
	}
	clear(w.files)
}

func newVSHEpoch() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// vshSessionState holds per-runtime evidence, /work scratchpad, frozen proposals, and
// per-turn resource accounting. Every runtime epoch gets unique opaque handle prefixes
// (ev_<epoch>_N, prop_<epoch>_N) so resumed transcripts never collide with live handles.
type vshSessionState struct {
	mu            sync.Mutex
	closed        bool
	commitMu      sync.Mutex
	execSem       chan struct{}
	tenantKey     string
	epoch         string
	execSeq       uint64
	work          *vshWorkStore
	evidence      map[string]*vshEvidenceEntry
	evidenceSeq   int
	evidenceOrd   []string
	evidenceBytes int
	proposals     map[string]*vshProposal
	proposalOrd   []string
	proposalSeq   int
	proposalBytes int
	runHostCalls  int
	runExtCalls   int
	runProposals  int

	// In-memory receipt fallback when Agent runs without a SQLite Store.
	memCommitKeys map[string]*store.WorkVSHCommitKey
	memReceipts   map[string]map[string]store.WorkVSHReceipt
}

func newVSHSessionState(tenantKey string) *vshSessionState {
	tk := strings.TrimSpace(tenantKey)
	return &vshSessionState{
		execSem:       make(chan struct{}, 1),
		tenantKey:     tk,
		epoch:         newVSHEpoch(),
		work:          newVSHWorkStore(tk),
		evidence:      make(map[string]*vshEvidenceEntry),
		proposals:     make(map[string]*vshProposal),
		memCommitKeys: make(map[string]*store.WorkVSHCommitKey),
		memReceipts:   make(map[string]map[string]store.WorkVSHReceipt),
	}
}

func (s *vshSessionState) releaseAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	evBytes := s.evidenceBytes
	propBytes := s.proposalBytes
	s.evidenceBytes = 0
	s.proposalBytes = 0
	clear(s.evidence)
	s.evidenceOrd = nil
	clear(s.proposals)
	s.proposalOrd = nil
	s.mu.Unlock()
	globalVSHTenantMemory.release(s.tenantKey, evBytes+propBytes)
	if s.work != nil {
		s.work.releaseAll()
	}
}

func (s *vshSessionState) nextExecID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.execSeq++
	return fmt.Sprintf("x%d", s.execSeq)
}

func (s *vshSessionState) resetTurnBudgets() {
	s.mu.Lock()
	s.runHostCalls = 0
	s.runExtCalls = 0
	s.runProposals = 0
	s.mu.Unlock()
}

func (s *vshSessionState) isStaleHandle(id, prefix string) bool {
	trimmed := strings.TrimSpace(id)
	if !strings.HasPrefix(trimmed, prefix+"_") {
		return false
	}
	return !strings.HasPrefix(trimmed, prefix+"_"+s.epoch+"_")
}

func estimateValueBytes(v any, depth int) int {
	if depth > vshMaxJSONDepth {
		return 64
	}
	switch x := v.(type) {
	case nil:
		return 8
	case bool, float64, int, int64:
		return 16
	case json.Number:
		return 24 + len(x)
	case string:
		return 24 + len(x)
	case []any:
		n := 32 + len(x)*16
		for _, item := range x {
			n += estimateValueBytes(item, depth+1)
		}
		return n
	case map[string]any:
		n := 64
		for k, val := range x {
			n += 24 + len(k) + estimateValueBytes(val, depth+1)
		}
		return n
	default:
		return 32
	}
}

func estimateEvidenceEntryBytes(e *vshEvidenceEntry) int {
	total := len(e.RawText) + len(e.Summary) + len(e.Source) + 128
	for _, c := range e.Columns {
		total += 24 + len(c)
	}
	if e.Rows != nil {
		total += cap(e.Rows) * 16
		for _, r := range e.Rows {
			total += estimateValueBytes(r, 1)
		}
	}
	if len(e.Rows) == 0 && e.Data != nil {
		total += estimateValueBytes(e.Data, 1)
	}
	if e.EstimatedBytes > total {
		return e.EstimatedBytes
	}
	return total
}

func estimateProposalBytes(p *vshProposal) int {
	total := 256 + len(p.SessionID) + len(p.ProjectRoot) + len(p.Digest)
	for _, it := range p.Items {
		total += 256 + len(it.ItemKey) + len(it.Target) + len(it.Summary) +
			len(it.FilePath) + len(it.FileContent) + len(it.OldText) + len(it.NewText) +
			len(it.ExpectedSHA256) + len(it.Integration) + len(it.MatchedSub) + len(it.HTTPEndpoint)
		for _, a := range it.CLIArgs {
			total += 16 + len(a)
		}
		if len(it.HTTPParams) > 0 {
			total += estimateValueBytes(it.HTTPParams, 1)
		}
	}
	return total
}

func (s *vshSessionState) addEvidence(entry vshEvidenceEntry) (*vshEvidenceEntry, error) {
	entry.EstimatedBytes = estimateEvidenceEntryBytes(&entry)
	if entry.EstimatedBytes > vshMaxEvidenceStoredBytes {
		return nil, fmt.Errorf("evidence entry exceeds memory budget (max %d bytes)", vshMaxEvidenceStoredBytes)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("VSH session is closed")
	}
	// Make room within this session's evidence cap before reserving against the tenant budget.
	for (len(s.evidenceOrd) >= vshMaxEvidenceEntries || s.evidenceBytes+entry.EstimatedBytes > vshMaxSessionEvidenceBytes) && len(s.evidenceOrd) > 0 {
		evict := s.evidenceOrd[0]
		s.evidenceOrd = s.evidenceOrd[1:]
		if old := s.evidence[evict]; old != nil {
			s.evidenceBytes -= old.EstimatedBytes
			globalVSHTenantMemory.release(s.tenantKey, old.EstimatedBytes)
			delete(s.evidence, evict)
		}
	}
	if err := globalVSHTenantMemory.reserve(s.tenantKey, entry.EstimatedBytes); err != nil {
		return nil, err
	}
	s.evidenceSeq++
	entry.EvidenceID = fmt.Sprintf("ev_%s_%d", s.epoch, s.evidenceSeq)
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
	s.evidenceBytes += cp.EstimatedBytes
	return &cp, nil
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
	est := estimateProposalBytes(p)
	if est > vshMaxProposalBytes {
		return fmt.Errorf("staged proposal exceeds memory budget (max %d bytes)", vshMaxProposalBytes)
	}
	p.EstimatedBytes = est
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("VSH session is closed")
	}
	if s.runProposals >= vshMaxProposalsPerRun {
		return fmt.Errorf("run proposal limit reached (max %d proposals per turn)", vshMaxProposalsPerRun)
	}
	for (len(s.proposalOrd) >= vshMaxProposalsSession || s.proposalBytes+est > vshMaxSessionProposalBytes) && len(s.proposalOrd) > 0 {
		evict := s.proposalOrd[0]
		s.proposalOrd = s.proposalOrd[1:]
		if old := s.proposals[evict]; old != nil {
			s.proposalBytes -= old.EstimatedBytes
			globalVSHTenantMemory.release(s.tenantKey, old.EstimatedBytes)
			delete(s.proposals, evict)
		}
	}
	if err := globalVSHTenantMemory.reserve(s.tenantKey, est); err != nil {
		return err
	}
	s.proposalSeq++
	s.runProposals++
	p.ProposalID = fmt.Sprintf("prop_%s_%d", s.epoch, s.proposalSeq)
	s.proposals[p.ProposalID] = p
	s.proposalOrd = append(s.proposalOrd, p.ProposalID)
	s.proposalBytes += est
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
