// Staged change diffing, frozen proposals (ops.prepare_changes), catalog-snapshot-bound
// pre-commit & post-approval re-validation, single human approval gate, write-ahead intent
// receipts, and guarded atomic commits (commit_changes) for DXH Work's VSH harness.

package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func normalizeVSHFilePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if strings.HasPrefix(p, "/files/") {
		p = strings.TrimPrefix(p, "/files/")
	}
	rel, err := cleanWorkspaceRel(p, false)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

func deepCloneJSONMap(ctx context.Context, in map[string]any) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("item contains non-JSON-serializable values: %w", err)
	}
	if len(b) > vshMaxProposalBytes {
		return nil, fmt.Errorf("item exceeds maximum proposal payload size (%d bytes)", vshMaxProposalBytes)
	}
	parsed, _, err := decodeBoundedJSON(ctx, string(b), vshMaxJSONDepth, vshMaxJSONNodes, vshMaxProposalBytes)
	if err != nil {
		return nil, fmt.Errorf("invalid item object: %w", err)
	}
	out, ok := parsed.(map[string]any)
	if !ok || out == nil {
		return nil, errors.New("item must be a JSON object")
	}
	return out, nil
}

// opDiff compares a staged file draft in /work/*.json against the live project workspace
// without modifying any persistent file.
func (env *vshExecEnv) opDiff(ctx context.Context, workPath string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	normWork, raw, err := env.vshState.work.read(workPath)
	if err != nil {
		return nil, err
	}
	parsed, _, err := decodeBoundedJSON(ctx, raw, vshMaxJSONDepth, vshMaxJSONNodes, vshMaxProposalBytes)
	if err != nil {
		return nil, fmt.Errorf("parse %s as JSON draft: %w", normWork, err)
	}
	item, ok := parsed.(map[string]any)
	if !ok || item == nil {
		return nil, fmt.Errorf("%s must be a JSON object", normWork)
	}
	kind := strings.ToLower(strings.TrimSpace(argStr(item, "kind")))
	if kind != "file" {
		return nil, fmt.Errorf("ops.diff only supports kind='file' drafts (got %q)", kind)
	}
	op := strings.ToLower(strings.TrimSpace(argStr(item, "operation")))
	if op != "write" && op != "edit" {
		return nil, fmt.Errorf("file draft operation must be 'write' or 'edit' (got %q)", op)
	}
	relSlash, err := normalizeVSHFilePath(argStr(item, "path"))
	if err != nil {
		return nil, err
	}
	liveSHA, exists, err := env.fs.FileSHA256(relSlash)
	if err != nil {
		return nil, err
	}
	expectedSHA := strings.ToLower(strings.TrimSpace(argStr(item, "expected_sha256")))
	revMatch := expectedSHA == "" || (exists && strings.EqualFold(expectedSHA, liveSHA))

	res := map[string]any{
		"work_path":       normWork,
		"path":            relSlash,
		"operation":       op,
		"exists":          exists,
		"live_sha256":     liveSHA,
		"expected_sha256": expectedSHA,
		"revision_match":  revMatch,
	}

	var liveText string
	if exists {
		_, text, _, trunc, rerr := env.fs.ReadFileRaw(relSlash)
		if rerr != nil {
			return nil, rerr
		}
		if trunc {
			return nil, fmt.Errorf("live file %s exceeds maximum diff/edit size", relSlash)
		}
		liveText = text
		res["old_bytes"] = len(liveText)
		res["old_lines"] = countTextLines(liveText)
	} else {
		res["old_bytes"] = 0
		res["old_lines"] = 0
	}

	switch op {
	case "write":
		content, ok := item["content"].(string)
		if !ok {
			return nil, errors.New("file write draft requires string 'content'")
		}
		res["new_bytes"] = len(content)
		res["new_lines"] = countTextLines(content)
		res["changed"] = !exists || content != liveText
		res["can_apply"] = revMatch && len(content) <= maxToolWriteBytes
	case "edit":
		oldText, ok1 := item["old_text"].(string)
		newText, ok2 := item["new_text"].(string)
		if !ok1 || oldText == "" || !ok2 {
			return nil, errors.New("file edit draft requires non-empty string 'old_text' and string 'new_text'")
		}
		matches := 0
		if exists {
			matches = strings.Count(liveText, oldText)
		}
		res["match_count"] = matches
		res["changed"] = matches == 1 && oldText != newText
		res["can_apply"] = exists && revMatch && matches == 1
		if matches == 1 {
			updated := strings.Replace(liveText, oldText, newText, 1)
			res["new_bytes"] = len(updated)
			res["new_lines"] = countTextLines(updated)
		}
	}
	return res, nil
}

// opPrepareChanges validates 1..16 staged file/CLI/HTTP items side-effect-free, deep-clones
// their normalized payloads and immutable integration catalog snapshots into a frozen host
// proposal bound to a SHA-256 digest, and returns the proposal handle for commit_changes.
func (env *vshExecEnv) opPrepareChanges(ctx context.Context, rawItems []any) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	if len(rawItems) == 0 {
		return nil, errors.New("ops.prepare_changes requires at least 1 change item")
	}
	if len(rawItems) > vshMaxProposalItems {
		return nil, fmt.Errorf("ops.prepare_changes allows at most %d items per proposal (got %d)", vshMaxProposalItems, len(rawItems))
	}

	items := make([]vshProposalItem, 0, len(rawItems))
	seenFiles := make(map[string]bool)
	anyNeedsApproval := false
	anyMandatory := false

	for idx, raw := range rawItems {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var itemMap map[string]any
		switch v := raw.(type) {
		case string:
			normWork, content, err := env.vshState.work.read(v)
			if err != nil {
				return nil, fmt.Errorf("item %d (%s): %w", idx, v, err)
			}
			parsed, _, err := decodeBoundedJSON(ctx, content, vshMaxJSONDepth, vshMaxJSONNodes, vshMaxProposalBytes)
			if err != nil {
				return nil, fmt.Errorf("item %d (%s): invalid JSON draft: %w", idx, normWork, err)
			}
			m, ok := parsed.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("item %d (%s): draft must be a JSON object", idx, normWork)
			}
			itemMap = m
		case map[string]any:
			cloned, err := deepCloneJSONMap(ctx, v)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", idx, err)
			}
			itemMap = cloned
		default:
			return nil, fmt.Errorf("item %d must be a /work/*.json path or a dict", idx)
		}

		item, err := env.validateAndFreezeItem(ctx, idx, itemMap, seenFiles)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", idx, err)
		}
		if item.NeedsApproval {
			anyNeedsApproval = true
		}
		if item.Mandatory {
			anyMandatory = true
		}
		items = append(items, item)
	}

	digest, err := computeProposalDigest(env.sessionID, env.fs.RootDir(), items)
	if err != nil {
		return nil, err
	}
	prop := &vshProposal{
		Digest:        digest,
		SessionID:     env.sessionID,
		ProjectRoot:   env.fs.RootDir(),
		CreatedAt:     time.Now().UTC(),
		NeedsApproval: anyNeedsApproval,
		Mandatory:     anyMandatory,
		Items:         items,
	}
	if err := env.vshState.saveProposal(prop); err != nil {
		return nil, err
	}

	previewItems := make([]map[string]any, 0, len(prop.Items))
	for _, it := range prop.Items {
		previewItems = append(previewItems, map[string]any{
			"index":           it.Index,
			"item_key":        it.ItemKey,
			"kind":            it.Kind,
			"operation":       it.Operation,
			"target":          it.Target,
			"summary":         it.Summary,
			"content_digest":  it.ContentDigest,
			"needs_approval":  it.NeedsApproval,
			"mandatory":       it.Mandatory,
			"expected_absent": it.ExpectedAbsent,
		})
	}
	return map[string]any{
		"proposal_id":    prop.ProposalID,
		"digest":         prop.Digest,
		"needs_approval": prop.NeedsApproval,
		"mandatory":      prop.Mandatory,
		"item_count":     len(prop.Items),
		"items":          previewItems,
	}, nil
}

func validateAllowedItemKeys(kind string, itemMap map[string]any, allowed ...string) error {
	okSet := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		okSet[k] = true
	}
	for k := range itemMap {
		if !okSet[k] {
			return fmt.Errorf("undeclared key %q on %s change item (allowed: %s)", k, kind, strings.Join(allowed, ", "))
		}
	}
	return nil
}

func (env *vshExecEnv) validateAndFreezeItem(ctx context.Context, idx int, itemMap map[string]any, seenFiles map[string]bool) (vshProposalItem, error) {
	livePerm := env.agent.currentPermMode()
	if env.permMode == core.PermAsk {
		livePerm = core.PermAsk
	}
	kind := strings.ToLower(strings.TrimSpace(argStr(itemMap, "kind")))
	switch kind {
	case "file":
		op := strings.ToLower(strings.TrimSpace(argStr(itemMap, "operation")))
		if op == "write" {
			if err := validateAllowedItemKeys("file(write)", itemMap, "kind", "operation", "path", "content", "expected_sha256"); err != nil {
				return vshProposalItem{}, err
			}
		} else if op == "edit" {
			if err := validateAllowedItemKeys("file(edit)", itemMap, "kind", "operation", "path", "old_text", "new_text", "expected_sha256"); err != nil {
				return vshProposalItem{}, err
			}
		} else {
			return vshProposalItem{}, fmt.Errorf("file operation must be 'write' or 'edit' (got %q)", op)
		}
		relSlash, err := normalizeVSHFilePath(argStr(itemMap, "path"))
		if err != nil {
			return vshProposalItem{}, err
		}
		if seenFiles[relSlash] {
			return vshProposalItem{}, fmt.Errorf("duplicate file change for %q in the same proposal", relSlash)
		}
		seenFiles[relSlash] = true

		liveSHA, exists, err := env.fs.FileSHA256(relSlash)
		if err != nil {
			return vshProposalItem{}, err
		}
		expectedSHA := strings.ToLower(strings.TrimSpace(argStr(itemMap, "expected_sha256")))
		if expectedSHA != "" {
			if !exists {
				return vshProposalItem{}, fmt.Errorf("expected_sha256 set for %s, but file does not exist", relSlash)
			}
			if !strings.EqualFold(expectedSHA, liveSHA) {
				return vshProposalItem{}, fmt.Errorf("revision mismatch on %s (expected %s, live %s)", relSlash, shortDigest(expectedSHA), shortDigest(liveSHA))
			}
		}

		it := vshProposalItem{
			Index:          idx,
			ItemKey:        fmt.Sprintf("file:%s:%s", op, relSlash),
			Kind:           "file",
			Operation:      op,
			Target:         relSlash,
			NeedsApproval:  livePerm == core.PermAsk,
			Mandatory:      false,
			FilePath:       relSlash,
			ExpectedSHA256: expectedSHA,
		}
		switch op {
		case "write":
			content, ok := itemMap["content"].(string)
			if !ok {
				return vshProposalItem{}, errors.New("file write item requires string 'content'")
			}
			if len(content) > maxToolWriteBytes {
				return vshProposalItem{}, fmt.Errorf("file content exceeds %d bytes", maxToolWriteBytes)
			}
			it.FileContent = content
			// Always freeze existence or full SHA-256 revision so commit_changes can never
			// silently clobber a concurrently created or updated file.
			if !exists {
				it.ExpectedAbsent = true
				it.ExpectedSHA256 = ""
				it.Summary = fmt.Sprintf("Create %s (%d bytes)", relSlash, len(content))
			} else {
				it.ExpectedAbsent = false
				it.ExpectedSHA256 = liveSHA
				it.Summary = fmt.Sprintf("Overwrite %s (%d bytes)", relSlash, len(content))
			}
		case "edit":
			oldText, ok1 := itemMap["old_text"].(string)
			newText, ok2 := itemMap["new_text"].(string)
			if !ok1 || oldText == "" || !ok2 {
				return vshProposalItem{}, errors.New("file edit item requires non-empty string 'old_text' and string 'new_text'")
			}
			if !exists {
				return vshProposalItem{}, fmt.Errorf("cannot edit %s: file does not exist", relSlash)
			}
			_, liveText, liveReadSHA, trunc, err := env.fs.ReadFileRaw(relSlash)
			if err != nil {
				return vshProposalItem{}, err
			}
			if trunc {
				return vshProposalItem{}, fmt.Errorf("file %s is too large to edit", relSlash)
			}
			count := strings.Count(liveText, oldText)
			if count == 0 {
				return vshProposalItem{}, fmt.Errorf("old_text was not found in %s", relSlash)
			}
			if count > 1 {
				return vshProposalItem{}, fmt.Errorf("old_text matched %d places in %s; include more surrounding context", count, relSlash)
			}
			it.ExpectedAbsent = false
			it.ExpectedSHA256 = liveReadSHA
			it.OldText = oldText
			it.NewText = newText
			it.Summary = fmt.Sprintf("Edit %s", relSlash)
		}
		digest, err := computeProposalItemDigest(it)
		if err != nil {
			return vshProposalItem{}, err
		}
		it.ContentDigest = digest
		return it, nil

	case "cli":
		if err := validateAllowedItemKeys("cli", itemMap, "kind", "integration", "args"); err != nil {
			return vshProposalItem{}, err
		}
		integration := strings.TrimSpace(argStr(itemMap, "integration"))
		args := argStringSlice(itemMap, "args")
		if integration == "" || len(args) == 0 {
			return vshProposalItem{}, errors.New("cli item requires 'integration' and non-empty 'args'")
		}
		snapGen, ig, needConfirm, readOnly, matchedSub, err := env.reg.CLIConfirmationCheckSnapshot(integration, args)
		if err != nil {
			return vshProposalItem{}, err
		}
		if err := validateCLIArgs(matchedSub, args, env.reg.cfg.ProjectsRoot(), env.fs.RootDir()); err != nil {
			return vshProposalItem{}, err
		}
		if ig.DeviceAuth != nil {
			if _, _, _, ok := env.reg.readUserDeviceConfig(ig); !ok {
				return vshProposalItem{}, fmt.Errorf("%s is not connected for your account yet — open Skills → %s → Connect to sign in", ig.Label, ig.Label)
			}
		}
		if _, err := env.reg.lookPath(ig.Command); err != nil {
			return vshProposalItem{}, fmt.Errorf("integration %q command %q is not installed on this server", ig.Name, ig.Command)
		}
		argsCopy := append([]string(nil), args...)
		frozenIG := cloneIntegration(ig)
		// Any CLI subcommand NOT explicitly declared read_only_subcommands defaults to
		// staged approval; confirm_subcommands remain strictly mandatory (no allow_always).
		it := vshProposalItem{
			Index:         idx,
			ItemKey:       fmt.Sprintf("cli:%s:%d", ig.Name, idx),
			Kind:          "cli",
			Operation:     "run",
			Target:        "cli:" + ig.Name,
			Summary:       fmt.Sprintf("%s %s", ig.Name, strings.Join(argsCopy, " ")),
			NeedsApproval: needConfirm || !readOnly || livePerm == core.PermAsk,
			Mandatory:     needConfirm,
			Integration:   ig.Name,
			CLIArgs:       argsCopy,
			MatchedSub:    matchedSub,
			CatalogGen:    snapGen,
			FrozenCLI:     &frozenIG,
		}
		digest, err := computeProposalItemDigest(it)
		if err != nil {
			return vshProposalItem{}, err
		}
		it.ContentDigest = digest
		return it, nil

	case "http":
		if err := validateAllowedItemKeys("http", itemMap, "kind", "integration", "endpoint", "params"); err != nil {
			return vshProposalItem{}, err
		}
		integration := strings.TrimSpace(argStr(itemMap, "integration"))
		endpoint := strings.TrimSpace(argStr(itemMap, "endpoint"))
		params := argMap(itemMap, "params")
		if integration == "" || endpoint == "" {
			return vshProposalItem{}, errors.New("http item requires 'integration' and 'endpoint'")
		}
		snapGen, ig, ep, needConfirm, err := env.reg.HTTPConfirmationCheckSnapshot(integration, endpoint)
		if err != nil {
			return vshProposalItem{}, err
		}
		if _, err := env.reg.prepareHTTPRequest(ig, ep, params); err != nil {
			return vshProposalItem{}, err
		}
		isMutating := needConfirm || ep.mutates()
		clonedParams, err := deepCloneJSONMap(ctx, params)
		if err != nil {
			return vshProposalItem{}, err
		}
		frozenIG := cloneIntegration(ig)
		frozenEP := ep
		if ep.Params != nil {
			frozenEP.Params = append([]HTTPParamConfig(nil), ep.Params...)
		}
		it := vshProposalItem{
			Index:          idx,
			ItemKey:        fmt.Sprintf("http:%s.%s:%d", ig.Name, ep.Name, idx),
			Kind:           "http",
			Operation:      "call",
			Target:         fmt.Sprintf("http:%s.%s", ig.Name, ep.Name),
			Summary:        env.reg.FormatHTTPConfirmation(ig, ep, clonedParams),
			NeedsApproval:  isMutating || livePerm == core.PermAsk,
			Mandatory:      isMutating,
			Integration:    ig.Name,
			HTTPEndpoint:   ep.Name,
			HTTPParams:     clonedParams,
			CatalogGen:     snapGen,
			FrozenHTTP:     &frozenIG,
			FrozenEndpoint: &frozenEP,
		}
		digest, err := computeProposalItemDigest(it)
		if err != nil {
			return vshProposalItem{}, err
		}
		it.ContentDigest = digest
		return it, nil

	default:
		return vshProposalItem{}, fmt.Errorf("unsupported change kind %q (want 'file', 'cli', or 'http')", kind)
	}
}

func computeProposalItemDigest(it vshProposalItem) (string, error) {
	var cliCmd, httpBase, httpMethod, httpPath string
	if it.FrozenCLI != nil {
		cliCmd = it.FrozenCLI.Command
	}
	if it.FrozenHTTP != nil {
		httpBase = it.FrozenHTTP.BaseURL
	}
	if it.FrozenEndpoint != nil {
		httpMethod = it.FrozenEndpoint.Method
		httpPath = it.FrozenEndpoint.Path
	}
	return sha256HexJSON(map[string]any{
		"item_key":        it.ItemKey,
		"kind":            it.Kind,
		"operation":       it.Operation,
		"target":          it.Target,
		"file_path":       it.FilePath,
		"file_content":    it.FileContent,
		"old_text":        it.OldText,
		"new_text":        it.NewText,
		"expected_absent": it.ExpectedAbsent,
		"expected_sha256": it.ExpectedSHA256,
		"integration":     it.Integration,
		"cli_command":     cliCmd,
		"cli_args":        it.CLIArgs,
		"http_base_url":   httpBase,
		"http_method":     httpMethod,
		"http_path":       httpPath,
		"http_endpoint":   it.HTTPEndpoint,
		"http_params":     it.HTTPParams,
		"catalog_gen":     it.CatalogGen,
	})
}

func computeProposalDigest(sessionID, projectRoot string, items []vshProposalItem) (string, error) {
	digests := make([]map[string]any, 0, len(items))
	for _, it := range items {
		digests = append(digests, map[string]any{
			"index":          it.Index,
			"item_key":       it.ItemKey,
			"content_digest": it.ContentDigest,
		})
	}
	return sha256HexJSON(map[string]any{
		"session_id":   sessionID,
		"project_root": projectRoot,
		"items":        digests,
	})
}

func shortDigest(d string) string {
	if len(d) <= 12 {
		return d
	}
	return d[:12]
}

func validateIdempotencyKey(raw string) (string, error) {
	k := strings.TrimSpace(raw)
	if k == "" {
		return "", errors.New("idempotency_key is required")
	}
	if len(k) > 128 {
		return "", errors.New("idempotency_key must be at most 128 characters")
	}
	for _, r := range k {
		if unicode.IsControl(r) || r > 127 {
			return "", errors.New("idempotency_key must contain printable ASCII characters only")
		}
	}
	return k, nil
}

func (a *Agent) claimVSHCommitKey(vshSt *vshSessionState, sessionID, idempotencyKey, proposalID, proposalDigest string) (*store.WorkVSHCommitKey, bool, error) {
	if a.store != nil {
		return a.store.ClaimWorkVSHCommitKey(sessionID, idempotencyKey, proposalID, proposalDigest)
	}
	vshSt.mu.Lock()
	defer vshSt.mu.Unlock()
	if existing, ok := vshSt.memCommitKeys[idempotencyKey]; ok {
		cp := *existing
		if existing.ProposalDigest != proposalDigest {
			return &cp, true, nil
		}
		return &cp, false, nil
	}
	now := time.Now()
	vshSt.memCommitKeys[idempotencyKey] = &store.WorkVSHCommitKey{
		SessionID:      sessionID,
		IdempotencyKey: idempotencyKey,
		ProposalID:     proposalID,
		ProposalDigest: proposalDigest,
		Status:         "pending",
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	return nil, false, nil
}

func (a *Agent) updateVSHCommitKey(vshSt *vshSessionState, sessionID, idempotencyKey, status, summary, outcomesJSON string) error {
	if a.store != nil {
		return a.store.UpdateWorkVSHCommitKey(sessionID, idempotencyKey, status, summary, outcomesJSON)
	}
	vshSt.mu.Lock()
	defer vshSt.mu.Unlock()
	if k := vshSt.memCommitKeys[idempotencyKey]; k != nil {
		k.Status = status
		k.Summary = summary
		k.OutcomesJSON = outcomesJSON
		k.UpdatedAt = time.Now()
	}
	return nil
}

func (a *Agent) beginVSHItemExecution(vshSt *vshSessionState, r store.WorkVSHReceipt) error {
	if a.store != nil {
		return a.store.BeginWorkVSHItemExecution(r)
	}
	vshSt.mu.Lock()
	defer vshSt.mu.Unlock()
	m := vshSt.memReceipts[r.IdempotencyKey]
	if m == nil {
		m = make(map[string]store.WorkVSHReceipt)
		vshSt.memReceipts[r.IdempotencyKey] = m
	}
	if prev, ok := m[r.ItemKey]; ok && prev.Status != "failed" {
		return fmt.Errorf("item %q already has receipt status %q (manual reconciliation required)", r.ItemKey, prev.Status)
	}
	r.Status = "executing"
	r.Output = ""
	r.Error = ""
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	m[r.ItemKey] = r
	return nil
}

func (a *Agent) recordVSHReceipt(vshSt *vshSessionState, r store.WorkVSHReceipt) error {
	if a.store != nil {
		return a.store.RecordWorkVSHReceipt(r)
	}
	vshSt.mu.Lock()
	defer vshSt.mu.Unlock()
	m := vshSt.memReceipts[r.IdempotencyKey]
	if m == nil {
		m = make(map[string]store.WorkVSHReceipt)
		vshSt.memReceipts[r.IdempotencyKey] = m
	}
	if prev, ok := m[r.ItemKey]; ok && prev.Status == "committed" {
		return nil
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	m[r.ItemKey] = r
	return nil
}

func (a *Agent) listVSHReceipts(vshSt *vshSessionState, sessionID, idempotencyKey string) ([]store.WorkVSHReceipt, error) {
	if a.store != nil {
		return a.store.ListWorkVSHReceipts(sessionID, idempotencyKey)
	}
	vshSt.mu.Lock()
	defer vshSt.mu.Unlock()
	m := vshSt.memReceipts[idempotencyKey]
	out := make([]store.WorkVSHReceipt, 0, len(m))
	for _, r := range m {
		out = append(out, r)
	}
	return out, nil
}

// classifyCommitFailure strictly uses typed pre-dispatch errors, HTTP request method, and
// explicit endpoint retry guarantees (never substring matching). Post-dispatch HTTP mutations
// default to 'unknown' on ALL error statuses unless the endpoint explicitly opts into
// retryable_4xx (non-redirected 400/401/403/404/405/422/429).
func classifyCommitFailure(ctx context.Context, it vshProposalItem, err error) string {
	if err == nil {
		return "committed"
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "unknown"
	}
	if isPreDispatchError(err) {
		return "failed"
	}
	if it.Kind == "http" {
		var httpErr *httpStatusError
		if errors.As(err, &httpErr) {
			if it.FrozenEndpoint != nil && !it.FrozenEndpoint.mutates() {
				return "failed" // nothing to apply twice, whatever the status (e.g. a provider's 432 quota error)
			}
			allow4xx := strings.EqualFold(httpErr.Method, http.MethodGet) ||
				(it.FrozenEndpoint != nil && it.FrozenEndpoint.Retryable4xx)
			if allow4xx {
				switch httpErr.StatusCode {
				case http.StatusBadRequest,
					http.StatusUnauthorized,
					http.StatusForbidden,
					http.StatusNotFound,
					http.StatusMethodNotAllowed,
					http.StatusUnprocessableEntity,
					http.StatusTooManyRequests:
					return "failed"
				}
			}
		}
	}
	return "unknown"
}

// deriveDownstreamHTTPIdempotencyKey produces an opaque, collision-resistant key isolated
// across server, tenant, project, session, caller idempotency key, proposal digest, and full
// item digest so identical operations across tenants never collide on shared credentials.
func deriveDownstreamHTTPIdempotencyKey(serverRoot, tenantDir, projectRoot, sessionID, idempKey, proposalDigest string, itemIndex int, itemDigest string) string {
	h, err := sha256HexJSON(map[string]any{
		"v":               1,
		"server_root":     serverRoot,
		"tenant_dir":      tenantDir,
		"project_root":    projectRoot,
		"session_id":      sessionID,
		"idempotency_key": idempKey,
		"proposal_digest": proposalDigest,
		"item_index":      itemIndex,
		"content_digest":  itemDigest,
	})
	if err != nil {
		return "dxh-vsh-" + shortDigest(proposalDigest)
	}
	return "dxh-vsh-" + h[:48]
}

// runVSHCommitChanges applies one previously frozen proposal with write-ahead intent receipts,
// immutable catalog-snapshot binding, guarded atomic file writes, and a single human approval gate.
func (a *Agent) runVSHCommitChanges(
	ctx context.Context,
	callID string,
	wfs *WorkspaceFS,
	permMode core.PermissionMode,
	proposalID string,
	rawIdempotencyKey string,
) (string, error) {
	propID := strings.TrimSpace(proposalID)
	if propID == "" {
		return "", errors.New("proposal_id is required")
	}
	idempKey, err := validateIdempotencyKey(rawIdempotencyKey)
	if err != nil {
		return "", err
	}

	a.mu.Lock()
	sid := a.sessionID
	vshSt := a.ensureVSHStateLocked()
	a.mu.Unlock()

	vshSt.commitMu.Lock()
	defer vshSt.commitMu.Unlock()

	prop, ok := vshSt.getProposal(propID)
	if !ok {
		if vshSt.isStaleHandle(propID, "prop") {
			return "", fmt.Errorf("proposal %q belongs to an earlier session runtime and is no longer live; restage with ops.prepare_changes", propID)
		}
		return "", fmt.Errorf("unknown proposal %q (stage changes inside exec via ops.prepare_changes first)", propID)
	}
	if prop.SessionID != sid || prop.ProjectRoot != wfs.RootDir() {
		return "", fmt.Errorf("proposal %q does not belong to the active session or workspace", propID)
	}

	existingKey, conflict, err := a.claimVSHCommitKey(vshSt, sid, idempKey, prop.ProposalID, prop.Digest)
	if err != nil {
		return "", fmt.Errorf("claim commit key: %w", err)
	}
	if conflict {
		return "", fmt.Errorf("idempotency_key %q is already bound to a different proposal (%s, digest %s)", idempKey, existingKey.ProposalID, shortDigest(existingKey.ProposalDigest))
	}
	if existingKey != nil && existingKey.Status == "denied" {
		return "", fmt.Errorf("commit with idempotency_key %q was already denied by the user", idempKey)
	}

	existingReceipts, err := a.listVSHReceipts(vshSt, sid, idempKey)
	if err != nil {
		return "", fmt.Errorf("load commit receipts: %w", err)
	}
	committedByKey := make(map[string]store.WorkVSHReceipt, len(existingReceipts))
	for _, r := range existingReceipts {
		switch r.Status {
		case "committed":
			committedByKey[r.ItemKey] = r
		case "executing", "unknown":
			return "", fmt.Errorf("commit key %q has item %d (%s) in uncertain state %q from a previous interrupted or ambiguous run; verify external state manually before retrying with a new proposal and idempotency_key", idempKey, r.ItemIndex, r.ItemKey, r.Status)
		}
	}

	emitTool := func(info string, st core.ToolStatus) {
		a.emit(core.Event{
			Type:      core.EventToolActivity,
			ToolID:    callID,
			ToolName:  vshCommitChangesToolName,
			ToolInfo:  info,
			ToolState: st,
		})
	}

	// Fast path: every item in this frozen proposal already has a durable 'committed' receipt.
	// Recheck live integration access before returning cached external outputs so revoked tools
	// or disconnected accounts cannot replay cached results.
	allCommitted := true
	for _, it := range prop.Items {
		if _, done := committedByKey[it.ItemKey]; !done {
			allCommitted = false
			break
		}
	}
	if allCommitted {
		for _, it := range prop.Items {
			if rerr := a.verifyReplayAccess(it); rerr != nil {
				emitTool(fmt.Sprintf("replay blocked: %s", it.Target), core.ToolFailed)
				return "", rerr
			}
		}
		outcomes := make([]vshCommitItemOutcome, 0, len(prop.Items))
		for _, it := range prop.Items {
			rec := committedByKey[it.ItemKey]
			outcomes = append(outcomes, vshCommitItemOutcome{
				Index:   it.Index,
				ItemKey: it.ItemKey,
				Kind:    it.Kind,
				Target:  it.Target,
				Status:  "reused",
				Summary: it.Summary,
				Output:  rec.Output,
			})
		}
		emitTool(fmt.Sprintf("reused cached receipt (%d item(s))", len(prop.Items)), core.ToolCompleted)
		return marshalVSHCommitResult(true, prop, idempKey, "reused", true, outcomes), nil
	}

	// Combine explicit permMode and live Agent permMode (strictest policy wins).
	effectivePerm := a.currentPermMode()
	if permMode == core.PermAsk {
		effectivePerm = core.PermAsk
	}

	// Pre-approval live validation of every remaining uncommitted item against live workspace
	// state and the immutable catalog generation frozen at prepare_changes time.
	liveNeedsApproval := false
	liveMandatory := false
	allRemainingFilesOnly := true
	var remainingLabels []string
	var singleExtLabel string
	remainingCount := 0
	liveCatGen := a.reg.CatalogGeneration()

	for _, it := range prop.Items {
		if _, done := committedByKey[it.ItemKey]; done {
			if rerr := a.verifyReplayAccess(it); rerr != nil {
				emitTool(fmt.Sprintf("replay blocked: %s", it.Target), core.ToolFailed)
				return "", rerr
			}
			continue
		}
		remainingCount++
		switch it.Kind {
		case "file":
			liveSHA, exists, ferr := wfs.FileSHA256(it.FilePath)
			if ferr != nil {
				return "", fmt.Errorf("revalidate item %d (%s): %w", it.Index, it.FilePath, ferr)
			}
			if it.ExpectedAbsent {
				if exists {
					return "", fmt.Errorf("pre-commit conflict on %s: file was created concurrently since prepare_changes", it.FilePath)
				}
			} else {
				if !exists {
					return "", fmt.Errorf("pre-commit conflict on %s: file no longer exists", it.FilePath)
				}
				if it.ExpectedSHA256 == "" || !strings.EqualFold(it.ExpectedSHA256, liveSHA) {
					return "", fmt.Errorf("pre-commit conflict on %s: file changed since prepare_changes (expected %s, live %s)", it.FilePath, shortDigest(it.ExpectedSHA256), shortDigest(liveSHA))
				}
			}
			if it.Operation == "edit" {
				_, liveText, _, trunc, rerr := wfs.ReadFileRaw(it.FilePath)
				if rerr != nil {
					return "", fmt.Errorf("revalidate edit %s: %w", it.FilePath, rerr)
				}
				if trunc || strings.Count(liveText, it.OldText) != 1 {
					return "", fmt.Errorf("pre-commit conflict on %s: old_text is no longer uniquely matched", it.FilePath)
				}
			}
			if effectivePerm == core.PermAsk {
				liveNeedsApproval = true
			}
			remainingLabels = append(remainingLabels, fmt.Sprintf("%d. %s", remainingCount, it.Summary))

		case "cli":
			allRemainingFilesOnly = false
			if it.FrozenCLI == nil || liveCatGen != it.CatalogGen {
				return "", fmt.Errorf("integration catalog changed since prepare_changes for item %d (%s); restage with ops.prepare_changes", it.Index, it.Target)
			}
			snapGen, ig, needConfirm, readOnly, matchedSub, cerr := a.reg.CLIConfirmationCheckSnapshot(it.Integration, it.CLIArgs)
			if cerr != nil {
				return "", fmt.Errorf("revalidate CLI item %d: %w", it.Index, cerr)
			}
			if snapGen != it.CatalogGen {
				return "", fmt.Errorf("integration catalog changed while validating item %d (%s); restage with ops.prepare_changes", it.Index, it.Target)
			}
			if verr := validateCLIArgs(matchedSub, it.CLIArgs, a.reg.cfg.ProjectsRoot(), wfs.RootDir()); verr != nil {
				return "", fmt.Errorf("revalidate CLI item %d: %w", it.Index, verr)
			}
			if ig.DeviceAuth != nil {
				if _, _, _, ok := a.reg.readUserDeviceConfig(ig); !ok {
					return "", fmt.Errorf("%s is no longer connected for your account — open Skills → %s → Connect", ig.Label, ig.Label)
				}
			}
			if _, lerr := a.reg.lookPath(ig.Command); lerr != nil {
				return "", fmt.Errorf("integration %q command %q is not installed", ig.Name, ig.Command)
			}
			if needConfirm {
				liveNeedsApproval = true
				liveMandatory = true
			} else if !readOnly || effectivePerm == core.PermAsk {
				liveNeedsApproval = true
			}
			singleExtLabel = ig.Label
			remainingLabels = append(remainingLabels, fmt.Sprintf("%d. %s", remainingCount, it.Summary))

		case "http":
			allRemainingFilesOnly = false
			if it.FrozenHTTP == nil || it.FrozenEndpoint == nil || liveCatGen != it.CatalogGen {
				return "", fmt.Errorf("integration catalog changed since prepare_changes for item %d (%s); restage with ops.prepare_changes", it.Index, it.Target)
			}
			snapGen, ig, ep, needConfirm, herr := a.reg.HTTPConfirmationCheckSnapshot(it.Integration, it.HTTPEndpoint)
			if herr != nil {
				return "", fmt.Errorf("revalidate HTTP item %d: %w", it.Index, herr)
			}
			if snapGen != it.CatalogGen {
				return "", fmt.Errorf("integration catalog changed while validating item %d (%s); restage with ops.prepare_changes", it.Index, it.Target)
			}
			if _, perr := a.reg.prepareHTTPRequest(ig, ep, it.HTTPParams); perr != nil {
				return "", fmt.Errorf("revalidate HTTP item %d: %w", it.Index, perr)
			}
			isMutating := needConfirm || ep.mutates()
			if isMutating {
				liveNeedsApproval = true
				liveMandatory = true
			} else if effectivePerm == core.PermAsk {
				liveNeedsApproval = true
			}
			singleExtLabel = ig.Label
			remainingLabels = append(remainingLabels, fmt.Sprintf("%d. %s", remainingCount, a.reg.FormatHTTPConfirmation(ig, ep, it.HTTPParams)))

		default:
			return "", fmt.Errorf("unknown proposal item kind %q", it.Kind)
		}
	}

	toolInfo := fmt.Sprintf("%s (%d item(s))", prop.ProposalID, remainingCount)

	// Single human approval gate covering the exact frozen remaining bundle.
	if liveNeedsApproval {
		title := fmt.Sprintf("Apply %d staged changes?", remainingCount)
		if remainingCount == 1 {
			if singleExtLabel != "" {
				title = fmt.Sprintf("Allow %s action?", singleExtLabel)
			} else {
				title = "Apply staged file change?"
			}
		}
		details := strings.Join(remainingLabels, "\n") + fmt.Sprintf("\n(proposal %s · digest %s)", prop.ProposalID, shortDigest(prop.Digest))
		approvalKey := "vsh_commit:" + prop.ProposalID
		if !liveMandatory && allRemainingFilesOnly {
			approvalKey = "vsh_commit:files"
		}
		ok, aerr := a.requestApproval(ctx, approvalKey, title, details, liveMandatory)
		if aerr != nil {
			return "", aerr
		}
		if !ok {
			if uerr := a.updateVSHCommitKey(vshSt, sid, idempKey, "denied", "user denied staged changes", ""); uerr != nil {
				emitTool(fmt.Sprintf("denied (%d item(s))", remainingCount), core.ToolFailed)
				return "", fmt.Errorf("user denied staged changes (and failed to persist denial: %w)", uerr)
			}
			emitTool(fmt.Sprintf("denied (%d item(s))", remainingCount), core.ToolFailed)
			return "", errors.New("user denied staged changes")
		}
	}

	// Post-approval recheck: reject immediately if catalog changed or session tightened to Ask
	// while waiting for human approval.
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !allRemainingFilesOnly && a.reg.CatalogGeneration() != liveCatGen {
		return "", errors.New("integration catalog changed while waiting for approval; restage with ops.prepare_changes and reapprove")
	}
	if !liveNeedsApproval && a.currentPermMode() == core.PermAsk {
		return "", errors.New("session permission mode switched to Ask before commit; retry commit_changes for user approval")
	}
	// Re-verify live access for every already-committed external receipt after approval wait so
	// an account disconnect or integration revocation during approval cannot replay cached output.
	for _, it := range prop.Items {
		if _, done := committedByKey[it.ItemKey]; done {
			if rerr := a.verifyReplayAccess(it); rerr != nil {
				emitTool(fmt.Sprintf("replay blocked: %s", it.Target), core.ToolFailed)
				return "", rerr
			}
		}
	}

	emitTool(toolInfo, core.ToolRunning)

	outcomes := make([]vshCommitItemOutcome, 0, len(prop.Items))
	stopRemaining := false
	succeededCount := 0
	failedCount := 0
	unknownCount := 0

	for _, it := range prop.Items {
		if rec, done := committedByKey[it.ItemKey]; done {
			if rerr := a.verifyReplayAccess(it); rerr != nil {
				emitTool(fmt.Sprintf("replay blocked: %s", it.Target), core.ToolFailed)
				return "", rerr
			}
			succeededCount++
			outcomes = append(outcomes, vshCommitItemOutcome{
				Index:   it.Index,
				ItemKey: it.ItemKey,
				Kind:    it.Kind,
				Target:  it.Target,
				Status:  "reused",
				Summary: it.Summary,
				Output:  rec.Output,
			})
			continue
		}
		if stopRemaining {
			outcomes = append(outcomes, vshCommitItemOutcome{
				Index:   it.Index,
				ItemKey: it.ItemKey,
				Kind:    it.Kind,
				Target:  it.Target,
				Status:  "skipped",
				Summary: "skipped after earlier item failure",
			})
			continue
		}
		if err := ctx.Err(); err != nil {
			stopRemaining = true
			failedCount++
			outcomes = append(outcomes, vshCommitItemOutcome{
				Index:   it.Index,
				ItemKey: it.ItemKey,
				Kind:    it.Kind,
				Target:  it.Target,
				Status:  "skipped",
				Summary: "cancelled before execution",
				Error:   err.Error(),
			})
			continue
		}
		if !liveNeedsApproval && a.currentPermMode() == core.PermAsk {
			emitTool(toolInfo, core.ToolFailed)
			return "", errors.New("session permission mode switched to Ask during commit; remaining items aborted")
		}
		if (it.Kind == "cli" || it.Kind == "http") && a.reg.CatalogGeneration() != it.CatalogGen {
			stopRemaining = true
			failedCount++
			outcomes = append(outcomes, vshCommitItemOutcome{
				Index:   it.Index,
				ItemKey: it.ItemKey,
				Kind:    it.Kind,
				Target:  it.Target,
				Status:  "failed",
				Summary: it.Summary,
				Error:   "integration catalog changed before dispatch; restage and reapprove",
			})
			continue
		}

		// Write-ahead execution intent BEFORE performing any filesystem or external side effect.
		baseRec := store.WorkVSHReceipt{
			SessionID:      sid,
			IdempotencyKey: idempKey,
			ProposalID:     prop.ProposalID,
			ProposalDigest: prop.Digest,
			ItemIndex:      it.Index,
			ItemKey:        it.ItemKey,
			Kind:           it.Kind,
			Target:         it.Target,
			ContentDigest:  it.ContentDigest,
		}
		if berr := a.beginVSHItemExecution(vshSt, baseRec); berr != nil {
			emitTool(toolInfo, core.ToolFailed)
			return "", fmt.Errorf("record write-ahead intent for item %d (%s): %w", it.Index, it.ItemKey, berr)
		}

		var out string
		var execErr error
		switch it.Kind {
		case "file":
			switch it.Operation {
			case "write":
				out, execErr = wfs.WriteFileGuarded(it.FilePath, it.FileContent, it.ExpectedAbsent, it.ExpectedSHA256)
			case "edit":
				out, execErr = wfs.EditFileGuarded(it.FilePath, it.OldText, it.NewText, it.ExpectedSHA256)
			default:
				execErr = fmt.Errorf("unsupported file operation %q", it.Operation)
			}
		case "cli":
			out, execErr = a.reg.RunCLISnapshot(ctx, it.CatalogGen, *it.FrozenCLI, it.MatchedSub, it.CLIArgs, wfs.RootDir())
		case "http":
			downstreamKey := deriveDownstreamHTTPIdempotencyKey(
				a.cfg.serverRootDataDir(),
				a.cfg.DataDir,
				wfs.RootDir(),
				sid,
				idempKey,
				prop.Digest,
				it.Index,
				it.ContentDigest,
			)
			out, execErr = a.reg.CallHTTPSnapshot(ctx, it.CatalogGen, *it.FrozenHTTP, *it.FrozenEndpoint, it.HTTPParams, downstreamKey)
		default:
			execErr = fmt.Errorf("unsupported item kind %q", it.Kind)
		}

		finalRec := baseRec
		if execErr != nil {
			status := classifyCommitFailure(ctx, it, execErr)
			finalRec.Status = status
			finalRec.Error = execErr.Error()
			stopRemaining = true
			if status == "unknown" {
				unknownCount++
			} else {
				failedCount++
			}
			outcomes = append(outcomes, vshCommitItemOutcome{
				Index:   it.Index,
				ItemKey: it.ItemKey,
				Kind:    it.Kind,
				Target:  it.Target,
				Status:  status,
				Summary: it.Summary,
				Error:   execErr.Error(),
			})
		} else {
			finalRec.Status = "committed"
			finalRec.Output = out
			succeededCount++
			outcomes = append(outcomes, vshCommitItemOutcome{
				Index:   it.Index,
				ItemKey: it.ItemKey,
				Kind:    it.Kind,
				Target:  it.Target,
				Status:  "committed",
				Summary: it.Summary,
				Output:  out,
			})
		}
		if rerr := a.recordVSHReceipt(vshSt, finalRec); rerr != nil {
			// Leave the write-ahead 'executing' row in place and surface the persistence failure
			// immediately so retries fail closed instead of duplicating side effects.
			emitTool(toolInfo, core.ToolFailed)
			return "", fmt.Errorf("persist final receipt for item %d (%s): %w", it.Index, it.ItemKey, rerr)
		}
	}

	finalStatus := "committed"
	allOK := failedCount == 0 && unknownCount == 0
	switch {
	case unknownCount > 0:
		finalStatus = "unknown"
	case failedCount > 0 && succeededCount > 0:
		finalStatus = "partial"
	case failedCount > 0:
		finalStatus = "failed"
	}
	outcomesBytes, _ := json.Marshal(outcomes)
	summaryStr := fmt.Sprintf("%d committed, %d failed, %d unknown", succeededCount, failedCount, unknownCount)
	if uerr := a.updateVSHCommitKey(vshSt, sid, idempKey, finalStatus, summaryStr, string(outcomesBytes)); uerr != nil {
		emitTool(toolInfo, core.ToolFailed)
		return "", fmt.Errorf("persist commit key status: %w", uerr)
	}

	if allOK {
		emitTool(fmt.Sprintf("committed %d item(s)", succeededCount), core.ToolCompleted)
	} else {
		emitTool(fmt.Sprintf("%s: %s", finalStatus, summaryStr), core.ToolFailed)
	}
	return marshalVSHCommitResult(allOK, prop, idempKey, finalStatus, false, outcomes), nil
}

// verifyReplayAccess ensures an already-committed external receipt cannot be replayed if its
// integration/endpoint/subcommand was revoked, its server auth became unavailable, or the
// user disconnected their per-user device account.
func (a *Agent) verifyReplayAccess(it vshProposalItem) error {
	switch it.Kind {
	case "cli":
		_, ig, _, _, _, cerr := a.reg.CLIConfirmationCheckSnapshot(it.Integration, it.CLIArgs)
		if cerr != nil {
			return fmt.Errorf("cannot replay cached CLI receipt for %s: %w", it.Target, cerr)
		}
		if ig.DeviceAuth != nil {
			if _, _, _, ok := a.reg.readUserDeviceConfig(ig); !ok {
				return fmt.Errorf("cannot replay cached receipt: %s is no longer connected for your account", ig.Label)
			}
		}
	case "http":
		_, ig, ep, _, herr := a.reg.HTTPConfirmationCheckSnapshot(it.Integration, it.HTTPEndpoint)
		if herr != nil {
			return fmt.Errorf("cannot replay cached HTTP receipt for %s: %w", it.Target, herr)
		}
		if _, perr := a.reg.prepareHTTPRequest(ig, ep, it.HTTPParams); perr != nil {
			return fmt.Errorf("cannot replay cached HTTP receipt for %s: %w", it.Target, perr)
		}
	}
	return nil
}

func marshalVSHCommitResult(ok bool, prop *vshProposal, idempKey, status string, reusedAll bool, outcomes []vshCommitItemOutcome) string {
	payload := map[string]any{
		"ok":              ok,
		"proposal_id":     prop.ProposalID,
		"idempotency_key": idempKey,
		"digest":          prop.Digest,
		"status":          status,
		"reused_all":      reusedAll,
		"outcomes":        outcomes,
	}
	return marshalBoundedVSHPayload(payload)
}
