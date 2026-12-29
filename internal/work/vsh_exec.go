// VSH exec runner, read-only ops.* (cli, http, parse_csv, parse_json, query_rows,
// diff, prepare_changes), deterministic check.* assertions, and live registry help().

package work

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	montygo "github.com/fugue-labs/monty-go"

	"github.com/dexianta/dxh/internal/core"
)

const vshMaxExactFloat64Int = float64(1 << 53)

type vshExecEnv struct {
	agent         *Agent
	reg           *Registry
	fs            *WorkspaceFS
	vshState      *vshSessionState
	sessionID     string
	execID        string
	callID        string
	permMode      core.PermissionMode
	hostCalls     int
	extCalls      int
	seq           int
	stdout        strings.Builder
	stdoutTrunc   bool
	evidence      []vshEvidenceDescriptor
	checks        []vshCheckRecord
	checksBytes   int
	hasEmitted    bool
	emittedResult any
}

func (env *vshExecEnv) emitProgress(detail string) {
	if env.agent == nil || env.callID == "" || strings.TrimSpace(detail) == "" {
		return
	}
	if len(detail) > 96 {
		prev, _ := truncateTextPreview(detail, 96)
		detail = strings.Clone(prev) + "…"
	}
	env.agent.emit(core.Event{
		Type:      core.EventToolActivity,
		ToolID:    env.callID,
		ToolName:  vshExecToolName,
		ToolInfo:  detail,
		ToolState: core.ToolRunning,
	})
}

func (a *Agent) runVSHExec(ctx context.Context, wfs *WorkspaceFS, permMode core.PermissionMode, code string) (string, error) {
	out, _, _, err := a.runVSHExecDetailed(ctx, "", wfs, permMode, code)
	return out, err
}

func (a *Agent) runVSHExecWithCallID(ctx context.Context, callID string, wfs *WorkspaceFS, permMode core.PermissionMode, code string) (string, error) {
	out, _, _, err := a.runVSHExecDetailed(ctx, callID, wfs, permMode, code)
	return out, err
}

func (a *Agent) runVSHExecDetailed(ctx context.Context, callID string, wfs *WorkspaceFS, permMode core.PermissionMode, code string) (string, bool, string, error) {
	execCtx, cancel := context.WithTimeout(ctx, vshMaxExecWallTime)
	defer cancel()

	a.mu.Lock()
	sid := a.sessionID
	vshSt := a.ensureVSHStateLocked()
	a.mu.Unlock()

	// Enforce per-session and global VSH execution concurrency limits.
	select {
	case vshSt.execSem <- struct{}{}:
		defer func() { <-vshSt.execSem }()
	case <-execCtx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", false, "", ctx.Err()
		}
		msg := "timed out waiting for active VSH execution in this session"
		return marshalBoundedVSHPayload(map[string]any{"ok": false, "error": msg}), false, msg, nil
	}
	select {
	case vshGlobalExecSem <- struct{}{}:
		defer func() { <-vshGlobalExecSem }()
	case <-execCtx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", false, "", ctx.Err()
		}
		msg := "server VSH execution capacity busy; retry shortly"
		return marshalBoundedVSHPayload(map[string]any{"ok": false, "error": msg}), false, msg, nil
	}

	env := &vshExecEnv{
		agent:     a,
		reg:       a.reg,
		fs:        wfs,
		vshState:  vshSt,
		sessionID: sid,
		execID:    vshSt.nextExecID(),
		callID:    callID,
		permMode:  permMode,
	}

	retVal, runErr := runMontyVSH(execCtx, code, env.dispatchCall, func(chunk string) {
		rem := vshMaxExecStdoutBytes - env.stdout.Len()
		if rem <= 0 {
			env.stdoutTrunc = true
			return
		}
		if len(chunk) > rem {
			cut := rem
			for cut > 0 && !utf8.RuneStart(chunk[cut]) {
				cut--
			}
			env.stdout.WriteString(chunk[:cut])
			env.stdoutTrunc = true
		} else {
			env.stdout.WriteString(chunk)
		}
	})

	if errors.Is(ctx.Err(), context.Canceled) {
		return "", false, "", ctx.Err()
	}

	var finalResult any
	resultPreTruncated := false
	if runErr == nil {
		if env.hasEmitted {
			finalResult = env.emittedResult
		} else if retVal != nil {
			tooDeep, overBudget, unsafeInt, unsupportedType := inspectVSHReturnValue(retVal, vshMaxExecOutputBytes)
			switch {
			case unsafeInt:
				runErr = errors.New("exec return value contains integer >= 2^53 which loses precision across WASM return boundary; call emit(value) or return string IDs")
			case tooDeep:
				runErr = fmt.Errorf("exec return value exceeds maximum nesting depth (%d); flatten the result or summarize before returning", vshMaxJSONDepth)
			case unsupportedType:
				runErr = errors.New("exec return value contains an unsupported non-JSON type; return JSON-compatible values or call emit(value)")
			case overBudget:
				finalResult = map[string]any{
					"truncated": true,
					"note":      "exec return value exceeded output cap; inspect /evidence or return a compact summary",
				}
				resultPreTruncated = true
			default:
				finalResult = retVal
			}
		}
	}

	vshSt.mu.Lock()
	runHost := vshSt.runHostCalls
	runExt := vshSt.runExtCalls
	vshSt.mu.Unlock()

	stdoutStr := env.stdout.String()
	if env.stdoutTrunc {
		stdoutStr += "\n…(stdout truncated at 16 KB)"
	}

	payload := map[string]any{
		"ok":         runErr == nil,
		"stdout":     stdoutStr,
		"evidence":   env.evidence,
		"checks":     env.checks,
		"work_files": vshSt.work.list(),
		"budget": map[string]any{
			"exec_host_calls":     env.hostCalls,
			"exec_external_calls": env.extCalls,
			"run_host_calls":      runHost,
			"run_external_calls":  runExt,
		},
	}
	if finalResult != nil {
		payload["result"] = finalResult
	}
	if resultPreTruncated {
		payload["truncated"] = true
	}
	errMsg := ""
	if runErr != nil {
		errMsg = runErr.Error()
		payload["error"] = errMsg
	}
	// Attach fair-budget recovery previews when a script crashes after recording evidence
	// or forgets to print/emit, so already-completed host work isn't lost.
	if len(env.evidence) > 0 && (runErr != nil || (stdoutStr == "" && finalResult == nil)) {
		if previews := env.buildRecoveryPreviews(); len(previews) > 0 {
			payload["recovery_previews"] = previews
		}
	}
	return marshalBoundedVSHPayload(payload), runErr == nil, errMsg, nil
}

func (env *vshExecEnv) buildRecoveryPreviews() []map[string]any {
	if len(env.evidence) == 0 {
		return nil
	}
	entries := make([]*vshEvidenceEntry, 0, len(env.evidence))
	for _, desc := range env.evidence {
		if ev, ok := env.vshState.getEvidence(desc.EvidenceID); ok {
			entries = append(entries, ev)
		}
	}
	if len(entries) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(entries))
	remaining := vshMaxRecoveryPreviewBytes - 2 // outer '[' and ']'
	for i, ev := range entries {
		left := len(entries) - i
		share := remaining / left
		if share > 4096 {
			share = 4096
		}
		if share < 96 || remaining < 96 {
			break
		}
		summary := sanitizeSingleLine(ev.Summary, min(120, max(24, share/5)))
		item := map[string]any{
			"evidence_id": ev.EvidenceID,
			"summary":     summary,
			"preview":     "",
		}
		baseJSON, err := json.Marshal(item)
		for err == nil && len(baseJSON)+1 > share && len(summary) > 0 {
			summary, _ = truncateTextPreview(summary, len(summary)/2)
			summary = strings.Clone(summary)
			item["summary"] = summary
			baseJSON, err = json.Marshal(item)
		}
		if err != nil || len(baseJSON)+1 > share {
			// Last-resort minimal entry preserving evidence_id whenever remaining allows.
			item = map[string]any{"evidence_id": ev.EvidenceID}
			baseJSON, err = json.Marshal(item)
			if err != nil || len(baseJSON)+1 > remaining {
				break
			}
			remaining -= len(baseJSON) + 1
			out = append(out, item)
			continue
		}
		prevBudget := share - len(baseJSON) - 1
		if prevBudget > 0 {
			prev := formatEvidenceCompact(ev, "", 10, prevBudget)
			item["preview"] = prev
			if b, merr := json.Marshal(item); merr == nil && len(b)+1 > share {
				excess := (len(b) + 1) - share
				nextCap := max(0, len(prev)-excess-16)
				for attempt := 0; attempt < 4 && nextCap > 0; attempt++ {
					prev = formatEvidenceCompact(ev, "", 10, nextCap)
					item["preview"] = prev
					b, merr = json.Marshal(item)
					if merr == nil && len(b)+1 <= share {
						break
					}
					nextCap /= 2
				}
				if b, merr := json.Marshal(item); merr != nil || len(b)+1 > share {
					for len(prev) > 0 {
						prev, _ = truncateTextPreview(prev, len(prev)/2)
						item["preview"] = prev
						if b2, err2 := json.Marshal(item); err2 == nil && len(b2)+1 <= share {
							break
						}
					}
				}
			}
		}
		finalJSON, merr := json.Marshal(item)
		if merr != nil || len(finalJSON)+1 > remaining {
			break
		}
		remaining -= len(finalJSON) + 1
		out = append(out, item)
	}
	return out
}

// inspectVSHReturnValue validates a bare Monty Python return value in a single O(limit) pass,
// failing closed on excessive nesting depth (> vshMaxJSONDepth), unsupported non-JSON types,
// unsafe 64-bit float integers (>= 2^53), or payloads exceeding the output budget.
func inspectVSHReturnValue(v any, limit int) (tooDeep, overBudget, unsafeInt, unsupportedType bool) {
	acc := 0
	nodes := 0
	var walk func(cur any, depth int)
	walk = func(cur any, depth int) {
		if tooDeep || overBudget || unsafeInt || unsupportedType {
			return
		}
		if depth > vshMaxJSONDepth {
			tooDeep = true
			return
		}
		nodes++
		if nodes > vshMaxJSONNodes {
			overBudget = true
			return
		}
		switch x := cur.(type) {
		case nil:
			acc += 4
		case bool:
			acc += 5
		case int, int32, int64, uint, uint64:
			acc += 20
		case float32:
			f := float64(x)
			if math.IsNaN(f) || math.IsInf(f, 0) {
				unsupportedType = true
				return
			}
			acc += 20
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				unsupportedType = true
				return
			}
			if math.Trunc(x) == x && math.Abs(x) >= vshMaxExactFloat64Int {
				unsafeInt = true
				return
			}
			acc += 20
		case json.Number:
			acc += len(x)
		case string:
			if addJSONStringBytes(x, limit, &acc) {
				overBudget = true
				return
			}
		case []any:
			acc += 2 + len(x)
			if acc > limit {
				overBudget = true
				return
			}
			for _, item := range x {
				walk(item, depth+1)
				if tooDeep || overBudget || unsafeInt || unsupportedType {
					return
				}
			}
		case map[string]any:
			acc += 2 + len(x)*2
			if acc > limit {
				overBudget = true
				return
			}
			for k, val := range x {
				if addJSONStringBytes(k, limit, &acc) {
					overBudget = true
					return
				}
				walk(val, depth+1)
				if tooDeep || overBudget || unsafeInt || unsupportedType {
					return
				}
			}
		default:
			unsupportedType = true
			return
		}
		if acc > limit {
			overBudget = true
		}
	}
	walk(v, 0)
	return tooDeep, overBudget, unsafeInt, unsupportedType
}

// estimateJSONBytesWithCap estimates serialized JSON size with early exit once acc > limit
// so oversized values are rejected structurally BEFORE allocating any json.Marshal buffer.
func estimateJSONBytesWithCap(v any, depth, limit int) (int, bool) {
	acc := 0
	over := walkJSONBytesCap(v, depth, limit, &acc)
	return acc, over
}

func addJSONStringBytes(s string, limit int, acc *int) bool {
	*acc += 2 + len(s)
	if *acc > limit {
		return true
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' || c == '\\' || c < 0x20 || c == '<' || c == '>' || c == '&' {
			if c == '<' || c == '>' || c == '&' || (c < 0x20 && c != '\n' && c != '\r' && c != '\t') {
				*acc += 5
			} else {
				*acc++
			}
			if *acc > limit {
				return true
			}
		}
	}
	return false
}

func walkJSONBytesCap(v any, depth, limit int, acc *int) bool {
	if *acc > limit {
		return true
	}
	if depth > vshMaxJSONDepth {
		*acc = limit + 1
		return true
	}
	switch x := v.(type) {
	case nil:
		*acc += 4
	case bool:
		*acc += 5
	case int, int32, int64, uint, uint64, float32, float64:
		*acc += 20
	case *int:
		*acc += 20
	case json.Number:
		*acc += len(x)
	case string:
		return addJSONStringBytes(x, limit, acc)
	case []string:
		*acc += 2 + len(x)
		if *acc > limit {
			return true
		}
		for _, s := range x {
			if addJSONStringBytes(s, limit, acc) {
				return true
			}
		}
	case []any:
		*acc += 2 + len(x)
		if *acc > limit {
			return true
		}
		for _, item := range x {
			if walkJSONBytesCap(item, depth+1, limit, acc) {
				return true
			}
		}
	case map[string]any:
		*acc += 2 + len(x)*2
		if *acc > limit {
			return true
		}
		for k, val := range x {
			if addJSONStringBytes(k, limit, acc) {
				return true
			}
			if walkJSONBytesCap(val, depth+1, limit, acc) {
				return true
			}
		}
	case []map[string]any:
		*acc += 2 + len(x)
		if *acc > limit {
			return true
		}
		for _, m := range x {
			if walkJSONBytesCap(m, depth+1, limit, acc) {
				return true
			}
		}
	case []vshCheckRecord:
		*acc += 2 + len(x)*48
		if *acc > limit {
			return true
		}
		for _, c := range x {
			if addJSONStringBytes(c.Kind, limit, acc) || addJSONStringBytes(c.Label, limit, acc) || addJSONStringBytes(c.Detail, limit, acc) {
				return true
			}
		}
	case []vshEvidenceDescriptor:
		*acc += 2 + len(x)*96
		if *acc > limit {
			return true
		}
		for _, e := range x {
			if addJSONStringBytes(e.EvidenceID, limit, acc) || addJSONStringBytes(e.CallID, limit, acc) ||
				addJSONStringBytes(e.Kind, limit, acc) || addJSONStringBytes(e.Source, limit, acc) ||
				addJSONStringBytes(e.Summary, limit, acc) {
				return true
			}
			for _, pid := range e.ParentIDs {
				if addJSONStringBytes(pid, limit, acc) {
					return true
				}
			}
		}
	case []vshCommitItemOutcome:
		*acc += 2 + len(x)*96
		if *acc > limit {
			return true
		}
		for _, o := range x {
			if addJSONStringBytes(o.ItemKey, limit, acc) || addJSONStringBytes(o.Kind, limit, acc) ||
				addJSONStringBytes(o.Target, limit, acc) || addJSONStringBytes(o.Status, limit, acc) ||
				addJSONStringBytes(o.Summary, limit, acc) || addJSONStringBytes(o.Output, limit, acc) ||
				addJSONStringBytes(o.Error, limit, acc) {
				return true
			}
		}
	default:
		// Conservative fail-closed: unknown/unsupported types are treated as over-budget
		// so they never reach unrestricted json.Marshal without structural handling.
		*acc = limit + 1
		return true
	}
	return *acc > limit
}

func decodeStrictJSONStringArg(ctx context.Context, args map[string]any, key string, maxBytes int) (any, error) {
	raw, ok := args[key].(string)
	if !ok {
		return nil, fmt.Errorf("host argument %q must be a JSON string (use vfs/ops/check/emit helpers)", key)
	}
	val, _, err := decodeBoundedJSON(ctx, raw, vshMaxJSONDepth, vshMaxJSONNodes, maxBytes)
	return val, err
}

func trimCommitOutcomes(outcomes []vshCommitItemOutcome, maxOut, maxErr int) []vshCommitItemOutcome {
	trimmed := make([]vshCommitItemOutcome, len(outcomes))
	for i, o := range outcomes {
		trimmed[i] = o
		if len(trimmed[i].Output) > maxOut {
			prev, _ := truncateTextPreview(trimmed[i].Output, maxOut)
			trimmed[i].Output = strings.Clone(prev) + "…(truncated)"
		}
		if len(trimmed[i].Error) > maxErr {
			prev, _ := truncateTextPreview(trimmed[i].Error, maxErr)
			trimmed[i].Error = strings.Clone(prev) + "…(truncated)"
		}
	}
	return trimmed
}

// marshalBoundedVSHPayload enforces structural bounds BEFORE the first json.Marshal so
// oversized return values, checks, or outcomes never allocate unbounded marshaling buffers,
// and always returns valid JSON <= vshMaxExecOutputBytes with explicit truncation metadata.
func marshalBoundedVSHPayload(payload map[string]any) string {
	out := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		out[k] = v
	}
	trimmed := false

	// Structural pre-bounding pass BEFORE calling json.Marshal.
	if s, ok := out["error"].(string); ok && len(s) > 4096 {
		prev, _ := truncateTextPreview(s, 4096)
		out["error"] = strings.Clone(prev) + "…(truncated)"
		trimmed = true
	}
	if s, ok := out["stdout"].(string); ok && len(s) > vshMaxExecStdoutBytes+64 {
		prev, _ := truncateTextPreview(s, vshMaxExecStdoutBytes)
		out["stdout"] = strings.Clone(prev) + "\n…(truncated)"
		trimmed = true
	}
	if checks, ok := out["checks"].([]vshCheckRecord); ok && len(checks) > 0 {
		if _, over := estimateJSONBytesWithCap(checks, 0, vshMaxChecksBytes); over {
			bounded := make([]vshCheckRecord, 0, min(len(checks), vshMaxChecksPerExec))
			used := 0
			for _, c := range checks {
				if len(bounded) >= vshMaxChecksPerExec {
					break
				}
				k, _ := truncateTextPreview(c.Kind, vshMaxCheckKindBytes)
				lbl, lblT := truncateTextPreview(c.Label, vshMaxCheckLabelBytes)
				if lblT {
					lbl = strings.Clone(lbl) + "…"
				} else {
					lbl = strings.Clone(lbl)
				}
				det, detT := truncateTextPreview(c.Detail, vshMaxCheckDetailBytes)
				if detT {
					det = strings.Clone(det) + "…"
				} else {
					det = strings.Clone(det)
				}
				rec := vshCheckRecord{Kind: strings.Clone(k), Label: lbl, Passed: c.Passed, Detail: det}
				sz := len(rec.Kind) + len(rec.Label) + len(rec.Detail) + 64
				if used+sz > vshMaxChecksBytes {
					break
				}
				used += sz
				bounded = append(bounded, rec)
			}
			out["checks"] = bounded
			trimmed = true
		}
	}
	if _, hasRes := out["result"]; hasRes {
		if _, over := estimateJSONBytesWithCap(out["result"], 0, vshMaxExecOutputBytes); over {
			out["result"] = map[string]any{
				"truncated": true,
				"note":      "exec return value exceeded output cap; inspect /evidence or return a compact summary",
			}
			trimmed = true
		}
	}
	if outcomes, ok := out["outcomes"].([]vshCommitItemOutcome); ok && len(outcomes) > 0 {
		if _, over := estimateJSONBytesWithCap(outcomes, 0, vshMaxExecOutputBytes-4096); over {
			outcomes = trimCommitOutcomes(outcomes, 1024, 512)
			if _, stillOver := estimateJSONBytesWithCap(outcomes, 0, vshMaxExecOutputBytes-4096); stillOver {
				outcomes = trimCommitOutcomes(outcomes, 160, 256)
			}
			out["outcomes"] = outcomes
			trimmed = true
		}
	}
	if _, totalOver := estimateJSONBytesWithCap(out, 0, vshMaxExecOutputBytes); totalOver {
		trimmed = true
		if s, ok := out["stdout"].(string); ok && len(s) > 4096 {
			prev, _ := truncateTextPreview(s, 4096)
			out["stdout"] = strings.Clone(prev) + "\n…(truncated)"
		}
		if _, hasRes := out["result"]; hasRes {
			if _, resOver := estimateJSONBytesWithCap(out["result"], 0, 12<<10); resOver {
				out["result"] = map[string]any{
					"truncated": true,
					"note":      "exec return value exceeded output cap; inspect /evidence or return a compact summary",
				}
			}
		}
		if _, stillOver := estimateJSONBytesWithCap(out, 0, vshMaxExecOutputBytes); stillOver {
			delete(out, "recovery_previews")
		}
		if _, stillOver := estimateJSONBytesWithCap(out, 0, vshMaxExecOutputBytes); stillOver {
			delete(out, "stdout")
			delete(out, "work_files")
			if evs, ok := out["evidence"].([]vshEvidenceDescriptor); ok && len(evs) > 16 {
				out["evidence"] = evs[len(evs)-16:]
			}
		}
	}
	if trimmed {
		out["truncated"] = true
	}

	b, err := json.Marshal(out)
	if err == nil && len(b) <= vshMaxExecOutputBytes {
		return string(b)
	}

	out["truncated"] = true

	// 1. Trim bulky per-item commit outputs first while preserving every item's status & error.
	if outcomes, ok := out["outcomes"].([]vshCommitItemOutcome); ok && len(outcomes) > 0 {
		out["outcomes"] = trimCommitOutcomes(outcomes, 1024, 512)
		if b, err := json.Marshal(out); err == nil && len(b) <= vshMaxExecOutputBytes {
			return string(b)
		}
		out["outcomes"] = trimCommitOutcomes(outcomes, 160, 256)
		if b, err := json.Marshal(out); err == nil && len(b) <= vshMaxExecOutputBytes {
			return string(b)
		}
	}

	// 2. Trim stdout, recovery_previews, and replace oversized result objects structurally.
	if s, ok := out["stdout"].(string); ok && len(s) > 4096 {
		prev, _ := truncateTextPreview(s, 4096)
		out["stdout"] = strings.Clone(prev) + "\n…(truncated)"
	}
	if _, hasRes := out["result"]; hasRes {
		if _, resOver := estimateJSONBytesWithCap(out["result"], 0, 12<<10); resOver {
			out["result"] = map[string]any{
				"truncated": true,
				"note":      "exec return value exceeded output cap; inspect /evidence or return a compact summary",
			}
		}
	}
	if b, err := json.Marshal(out); err == nil && len(b) <= vshMaxExecOutputBytes {
		return string(b)
	}
	delete(out, "recovery_previews")
	if b, err := json.Marshal(out); err == nil && len(b) <= vshMaxExecOutputBytes {
		return string(b)
	}

	// 3. Aggressive trim: drop stdout/work_files/descriptions while keeping exact ok/error/status/outcomes.
	delete(out, "stdout")
	delete(out, "work_files")
	if evs, ok := out["evidence"].([]vshEvidenceDescriptor); ok && len(evs) > 16 {
		out["evidence"] = evs[len(evs)-16:]
	}
	if b, err := json.Marshal(out); err == nil && len(b) <= vshMaxExecOutputBytes {
		return string(b)
	}

	// 4. Guaranteed-valid minimal structured fallback strictly <= vshMaxExecOutputBytes.
	fallback := map[string]any{
		"ok":        out["ok"],
		"truncated": true,
	}
	for _, k := range []string{"error", "status", "proposal_id", "idempotency_key", "digest", "reused_all"} {
		if v, exists := out[k]; exists {
			if s, ok := v.(string); ok {
				maxLen := 256
				if k == "error" {
					maxLen = 1024
				}
				if len(s) > maxLen {
					prev, _ := truncateTextPreview(s, maxLen)
					fallback[k] = strings.Clone(prev) + "…(truncated)"
				} else {
					fallback[k] = s
				}
			} else if _, ok := v.(bool); ok {
				fallback[k] = v
			}
		}
	}
	if outcomes, ok := out["outcomes"].([]vshCommitItemOutcome); ok {
		compact := make([]map[string]any, 0, len(outcomes))
		for _, o := range outcomes {
			ik, ikTrunc := truncateTextPreview(o.ItemKey, 120)
			ik = strings.Clone(ik)
			if ikTrunc {
				ik += "…"
			}
			st, _ := truncateTextPreview(o.Status, 32)
			m := map[string]any{"index": o.Index, "item_key": ik, "status": strings.Clone(st)}
			if o.Error != "" {
				prev, errTrunc := truncateTextPreview(o.Error, 160)
				prev = strings.Clone(prev)
				if errTrunc {
					prev += "…"
				}
				m["error"] = prev
			}
			compact = append(compact, m)
		}
		fallback["outcomes"] = compact
	}
	b, err = json.Marshal(fallback)
	if err == nil && len(b) <= vshMaxExecOutputBytes {
		return string(b)
	}

	// 5. Hard invariant enforcement: strip bulky outcome details and cap entries if needed.
	if outcomes, ok := out["outcomes"].([]vshCommitItemOutcome); ok {
		delete(fallback, "outcomes")
		baseB, _ := json.Marshal(fallback)
		budget := vshMaxExecOutputBytes - len(baseB) - 96
		slim := make([]map[string]any, 0, len(outcomes))
		used := 0
		for _, o := range outcomes {
			st, _ := truncateTextPreview(o.Status, 32)
			m := map[string]any{"index": o.Index, "status": strings.Clone(st)}
			mb, merr := json.Marshal(m)
			if merr != nil || used+len(mb)+1 > budget {
				break
			}
			used += len(mb) + 1
			slim = append(slim, m)
		}
		fallback["outcomes"] = slim
		if omitted := len(outcomes) - len(slim); omitted > 0 {
			fallback["outcomes_omitted"] = omitted
		}
		if b2, err2 := json.Marshal(fallback); err2 == nil && len(b2) <= vshMaxExecOutputBytes {
			return string(b2)
		}
	}

	okBool, _ := out["ok"].(bool)
	minimal, merr := json.Marshal(map[string]any{
		"ok":        okBool,
		"truncated": true,
		"error":     "exec output exceeded maximum size limit",
	})
	if merr != nil || len(minimal) > vshMaxExecOutputBytes {
		return `{"ok":false,"truncated":true,"error":"failed to encode exec output"}`
	}
	return string(minimal)
}

func (env *vshExecEnv) nextCallID(prefix string) string {
	env.seq++
	epoch := ""
	if env.vshState != nil && env.vshState.epoch != "" {
		epoch = env.vshState.epoch + "_"
	}
	execID := env.execID
	if execID == "" {
		execID = "x0"
	}
	return fmt.Sprintf("%s_%s%s_%d", prefix, epoch, execID, env.seq)
}

func (env *vshExecEnv) chargeHostCall(external bool) error {
	env.hostCalls++
	if env.hostCalls > vshMaxHostCallsPerExec {
		return fmt.Errorf("exec host-call limit exceeded (max %d calls per exec)", vshMaxHostCallsPerExec)
	}
	if external {
		env.extCalls++
		if env.extCalls > vshMaxExtCallsPerExec {
			return fmt.Errorf("exec external-call limit exceeded (max %d CLI/HTTP calls per exec)", vshMaxExtCallsPerExec)
		}
	}
	env.vshState.mu.Lock()
	defer env.vshState.mu.Unlock()
	if env.vshState.runHostCalls >= vshMaxHostCallsPerRun {
		return fmt.Errorf("turn host-call budget exceeded (max %d calls per turn)", vshMaxHostCallsPerRun)
	}
	if external && env.vshState.runExtCalls >= vshMaxExtCallsPerRun {
		return fmt.Errorf("turn external-call budget exceeded (max %d CLI/HTTP calls per turn)", vshMaxExtCallsPerRun)
	}
	env.vshState.runHostCalls++
	if external {
		env.vshState.runExtCalls++
	}
	return nil
}

func (env *vshExecEnv) recordEvidence(entry vshEvidenceEntry) (*vshEvidenceEntry, error) {
	if len(entry.Summary) > 256 {
		entry.Summary = sanitizeSingleLine(entry.Summary, 256)
	}
	if len(entry.RawText) > vshMaxEvidenceStoredBytes-512 {
		prev, _ := truncateTextPreview(entry.RawText, vshMaxEvidenceStoredBytes-512)
		entry.RawText = strings.Clone(prev)
		entry.Truncated = true
	}
	ev, err := env.vshState.addEvidence(entry)
	if err != nil {
		return nil, err
	}
	env.evidence = append(env.evidence, vshEvidenceDescriptor{
		EvidenceID: ev.EvidenceID,
		CallID:     ev.CallID,
		Kind:       ev.Kind,
		Source:     ev.Source,
		ParentIDs:  append([]string(nil), ev.ParentIDs...),
		RowCount:   ev.TotalRows,
		Truncated:  ev.Truncated,
		Summary:    ev.Summary,
	})
	return ev, nil
}

func (env *vshExecEnv) evidenceHandleMap(e *vshEvidenceEntry) map[string]any {
	m := map[string]any{
		"evidence_id": e.EvidenceID,
		"call_id":     e.CallID,
		"kind":        e.Kind,
		"source":      e.Source,
		"summary":     e.Summary,
		"sha256":      e.SHA256,
		"truncated":   e.Truncated,
	}
	if len(e.ParentIDs) > 0 {
		m["parent_ids"] = e.ParentIDs
	}
	if len(e.Columns) > 0 {
		m["columns"] = e.Columns
	}
	if e.TotalRows != nil {
		m["total_rows"] = *e.TotalRows
	}
	if len(e.Rows) > 0 {
		// Enforce BOTH row-count and byte caps on preview_rows without a len>0 bypass so
		// even a single oversized row (>32 KiB) returns shown_rows=0, preview_truncated=true.
		limit := min(len(e.Rows), vshMaxPreviewRows)
		preview := make([]map[string]any, 0, min(limit, 32))
		usedBytes := 2
		previewTrunc := false
		for i := 0; i < limit; i++ {
			rb, err := json.Marshal(e.Rows[i])
			if err != nil {
				previewTrunc = true
				break
			}
			if usedBytes+len(rb)+1 > vshMaxPreviewTextBytes {
				previewTrunc = true
				break
			}
			usedBytes += len(rb) + 1
			preview = append(preview, e.Rows[i])
		}
		if len(preview) < len(e.Rows) {
			previewTrunc = true
		}
		m["shown_rows"] = len(preview)
		m["preview_rows"] = preview
		m["preview_truncated"] = previewTrunc
		if previewTrunc {
			m["truncated"] = true
		}
	} else if e.Data != nil {
		raw, _ := json.Marshal(e.Data)
		if len(raw) <= vshMaxPreviewTextBytes {
			m["data"] = e.Data
		} else {
			prev, _ := truncateTextPreview(string(raw), vshMaxPreviewTextBytes)
			m["truncated"] = true
			m["preview_text"] = prev
		}
	} else if e.RawText != "" {
		prev, trunc := truncateTextPreview(e.RawText, vshMaxPreviewTextBytes)
		m["text"] = prev
		if trunc {
			m["truncated"] = true
		}
	}
	return m
}

func (env *vshExecEnv) dispatchCall(ctx context.Context, call *montygo.FunctionCall) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch call.Name {
	case "_vsh_vfs_ls":
		p := argStr(call.Args, "path")
		if p == "" {
			p = "/"
		}
		env.emitProgress("Listing " + p)
		cur := argStr(call.Args, "cursor")
		lim := argInt(call.Args, "limit")
		return env.vfsList(p, cur, lim)

	case "_vsh_vfs_read":
		p := argStr(call.Args, "path")
		env.emitProgress("Reading " + p)
		return env.vfsRead(p, argInt(call.Args, "start_line"), argInt(call.Args, "end_line"))

	case "_vsh_vfs_text":
		p := argStr(call.Args, "path")
		env.emitProgress("Reading " + p)
		return env.vfsText(p, argInt(call.Args, "start_line"), argInt(call.Args, "end_line"))

	case "_vsh_vfs_show":
		p := argStr(call.Args, "path")
		env.emitProgress("Inspecting " + p)
		return env.vfsShow(p, argInt(call.Args, "start_line"), argInt(call.Args, "end_line"), argInt(call.Args, "max_rows"))

	case "_vsh_vfs_read_many":
		decoded, err := decodeStrictJSONStringArg(ctx, call.Args, "paths_json", 8<<10)
		if err != nil {
			return nil, err
		}
		rawArr, ok := decoded.([]any)
		if !ok {
			return nil, errors.New("vfs.read_many expects a list of VFS path strings")
		}
		paths := make([]string, 0, len(rawArr))
		for i, item := range rawArr {
			s, ok := item.(string)
			if !ok || strings.TrimSpace(s) == "" {
				return nil, fmt.Errorf("vfs.read_many path[%d] must be a non-empty string", i)
			}
			paths = append(paths, s)
		}
		env.emitProgress(fmt.Sprintf("Reading %d paths", len(paths)))
		return env.vfsReadMany(ctx, paths)

	case "_vsh_vfs_find":
		p := argStr(call.Args, "path")
		q := argStr(call.Args, "query")
		env.emitProgress(fmt.Sprintf("Searching %s for %q", p, q))
		return env.vfsFind(ctx, p, q, argStr(call.Args, "cursor"), argInt(call.Args, "limit"))

	case "_vsh_work_ls":
		if err := env.chargeHostCall(false); err != nil {
			return nil, err
		}
		return env.vshState.work.list(), nil

	case "_vsh_work_read":
		if err := env.chargeHostCall(false); err != nil {
			return nil, err
		}
		norm, content, err := env.vshState.work.read(argStr(call.Args, "path"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": norm, "content": content, "bytes": len(content)}, nil

	case "_vsh_work_write":
		if err := env.chargeHostCall(false); err != nil {
			return nil, err
		}
		norm, err := env.vshState.work.write(argStr(call.Args, "path"), argStr(call.Args, "content"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": norm, "bytes": len(argStr(call.Args, "content"))}, nil

	case "_vsh_work_rm":
		if err := env.chargeHostCall(false); err != nil {
			return nil, err
		}
		norm, removed, err := env.vshState.work.remove(argStr(call.Args, "path"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": norm, "removed": removed}, nil

	case "_vsh_ops_cli":
		igName := argStr(call.Args, "integration")
		args := argStringSlice(call.Args, "args")
		env.emitProgress(fmt.Sprintf("Running %s %s", igName, firstSubcommand(args)))
		return env.opReadCLI(ctx, igName, args)

	case "_vsh_ops_http":
		igName := argStr(call.Args, "integration")
		epName := argStr(call.Args, "endpoint")
		decoded, err := decodeStrictJSONStringArg(ctx, call.Args, "params_json", vshMaxProposalBytes)
		if err != nil {
			return nil, err
		}
		params, ok := decoded.(map[string]any)
		if !ok {
			return nil, errors.New("ops.http params must be a JSON object")
		}
		progress := fmt.Sprintf("Querying %s.%s", igName, epName)
		if q, ok := params["query"].(string); ok && strings.TrimSpace(q) != "" {
			progress += ": " + strings.TrimSpace(q)
		}
		env.emitProgress(progress)
		return env.opReadHTTP(ctx, igName, epName, params)

	case "_vsh_ops_parse_csv":
		src := argStr(call.Args, "source")
		env.emitProgress("Parsing CSV " + src)
		return env.opParseCSV(ctx, src, argStr(call.Args, "delimiter"))

	case "_vsh_ops_parse_json":
		src := argStr(call.Args, "source")
		env.emitProgress("Parsing JSON " + src)
		return env.opParseJSON(ctx, src)

	case "_vsh_ops_query_rows":
		evID := argStr(call.Args, "evidence_id")
		env.emitProgress("Querying " + evID)
		decoded, err := decodeStrictJSONStringArg(ctx, call.Args, "spec_json", vshMaxPreviewTextBytes)
		if err != nil {
			return nil, err
		}
		spec, ok := decoded.(map[string]any)
		if !ok {
			return nil, errors.New("ops.query_rows spec must be a JSON object")
		}
		return env.opQueryRows(ctx, evID, spec)

	case "_vsh_ops_diff":
		p := argStr(call.Args, "path")
		env.emitProgress("Diffing " + p)
		return env.opDiff(ctx, p)

	case "_vsh_ops_prepare_changes":
		env.emitProgress("Staging changes")
		decoded, err := decodeStrictJSONStringArg(ctx, call.Args, "items_json", vshMaxProposalBytes)
		if err != nil {
			return nil, err
		}
		items, ok := decoded.([]any)
		if !ok {
			return nil, errors.New("ops.prepare_changes items must be a JSON list")
		}
		return env.opPrepareChanges(ctx, items)

	case "_vsh_check":
		lbl := argStr(call.Args, "label")
		if lbl != "" {
			prev, _ := truncateTextPreview(lbl, 80)
			env.emitProgress("Checking " + strings.Clone(prev))
		}
		return env.opRecordCheck(argStr(call.Args, "kind"), lbl, argBool(call.Args, "passed"), argStr(call.Args, "detail"))

	case "_vsh_check_rows":
		lbl := argStr(call.Args, "label")
		if lbl != "" {
			prev, _ := truncateTextPreview(lbl, 80)
			env.emitProgress("Checking " + strings.Clone(prev))
		}
		target, err := decodeStrictJSONStringArg(ctx, call.Args, "target_json", vshMaxEvidenceStoredBytes)
		if err != nil {
			return nil, err
		}
		return env.opCheckRows(ctx, argStr(call.Args, "kind"), target, argInt(call.Args, "expected"), argStr(call.Args, "key"), lbl)

	case "_vsh_emit":
		if err := env.chargeHostCall(false); err != nil {
			return nil, err
		}
		val, err := decodeStrictJSONStringArg(ctx, call.Args, "value_json", vshMaxExecOutputBytes*4)
		if err != nil {
			return nil, err
		}
		env.emittedResult = val
		env.hasEmitted = true
		return map[string]any{"emitted": true}, nil

	case "_vsh_help":
		if err := env.chargeHostCall(false); err != nil {
			return nil, err
		}
		return env.buildHelp(argStr(call.Args, "topic")), nil

	default:
		return nil, fmt.Errorf("unknown VSH operation %q", call.Name)
	}
}

// opReadCLI executes ONLY subcommands explicitly declared in read_only_subcommands,
// bound to a single immutable catalog snapshot. Any non-read-only, confirm-gated, or
// PermAsk CLI invocation is blocked inside exec and must be staged via ops.prepare_changes.
func (env *vshExecEnv) opReadCLI(ctx context.Context, name string, args []string) (map[string]any, error) {
	if err := env.chargeHostCall(true); err != nil {
		return nil, err
	}
	snapGen, ig, needConfirm, readOnly, matchedSub, err := env.reg.CLIConfirmationCheckSnapshot(name, args)
	if err != nil {
		return nil, err
	}
	if needConfirm {
		return nil, fmt.Errorf("ops.cli cannot execute confirm-gated action %q (%s %s) inside exec; stage it via ops.prepare_changes and call commit_changes", matchedSub, ig.Name, strings.Join(args, " "))
	}
	if !readOnly {
		return nil, fmt.Errorf("ops.cli only permits subcommands explicitly marked in read_only_subcommands (%s %q is not marked read-only); stage it via ops.prepare_changes and call commit_changes", ig.Name, matchedSub)
	}
	// Recheck live permission mode from Agent before dispatch.
	if env.isAskMode() {
		return nil, fmt.Errorf("session is in Ask permission mode: external CLI call %s %s cannot run inside exec; stage it via ops.prepare_changes and call commit_changes for user approval", ig.Name, strings.Join(args, " "))
	}
	out, err := env.reg.RunCLISnapshot(ctx, snapGen, ig, matchedSub, args, env.fs.RootDir())
	if err != nil {
		return nil, err
	}
	callID := env.nextCallID("cli")
	trunc := strings.Contains(out, "…(output truncated at 32 KB")
	ev, err := env.recordEvidence(vshEvidenceEntry{
		CallID:    callID,
		Kind:      "cli",
		Source:    fmt.Sprintf("cli:%s %s", ig.Name, matchedSub),
		Summary:   fmt.Sprintf("%s %s (%d bytes)", ig.Name, strings.Join(args, " "), len(out)),
		Truncated: trunc,
		RawText:   out,
	})
	if err != nil {
		return nil, err
	}
	return env.evidenceHandleMap(ev), nil
}

// opReadHTTP executes ONLY read-only HTTP endpoints (GET, or POST declared read_only; never
// confirm-gated) inside exec, bound to a single immutable catalog snapshot.
func (env *vshExecEnv) opReadHTTP(ctx context.Context, name, endpoint string, params map[string]any) (map[string]any, error) {
	if err := env.chargeHostCall(true); err != nil {
		return nil, err
	}
	snapGen, ig, ep, needConfirm, err := env.reg.HTTPConfirmationCheckSnapshot(name, endpoint)
	if err != nil {
		return nil, err
	}
	method := ep.methodName()
	if needConfirm || ep.mutates() {
		return nil, fmt.Errorf("ops.http only allows read-only endpoints inside exec (%s.%s is %s, confirm=%v); stage it via ops.prepare_changes and call commit_changes", ig.Name, ep.Name, method, needConfirm)
	}
	if env.isAskMode() {
		return nil, fmt.Errorf("session is in Ask permission mode: external HTTP call %s.%s cannot run inside exec; stage it via ops.prepare_changes and call commit_changes for user approval", ig.Name, ep.Name)
	}
	out, err := env.reg.CallHTTPSnapshot(ctx, snapGen, ig, ep, params, "")
	if err != nil {
		return nil, err
	}
	entry := vshEvidenceEntry{
		CallID:    env.nextCallID("http"),
		Kind:      "http",
		Source:    fmt.Sprintf("http:%s.%s", ig.Name, ep.Name),
		Summary:   fmt.Sprintf("%s %s.%s (%d bytes)", method, ig.Name, ep.Name, len(out)),
		Truncated: strings.Contains(out, "…(truncated at 64 KB"),
		RawText:   out,
	}
	if ep.RowsField != "" {
		if err := entry.useResponseRows(ctx, ep.RowsField); err != nil {
			return nil, err
		}
		if q, ok := params["query"].(string); ok && entry.TotalRows != nil {
			q, _ = truncateTextPreview(strings.TrimSpace(q), 160)
			entry.Summary = fmt.Sprintf("%s.%s %q (%d results)", ig.Name, ep.Name, q, *entry.TotalRows)
		}
	}
	ev, err := env.recordEvidence(entry)
	if err != nil {
		return nil, err
	}
	return env.evidenceHandleMap(ev), nil
}

// useResponseRows turns the list of records under field into the entry's table, so query_rows
// and check.* work on it directly. A reply without such a list stays plain text.
func (e *vshEvidenceEntry) useResponseRows(ctx context.Context, field string) error {
	parsed, estBytes, err := decodeBoundedJSON(ctx, e.RawText, vshMaxJSONDepth, vshMaxJSONNodes, vshMaxEvidenceStoredBytes)
	if err != nil {
		return ctx.Err()
	}
	obj, _ := parsed.(map[string]any)
	arr, ok := obj[field].([]any)
	if !ok {
		return nil
	}
	rows, cols, err := tabulateJSONRecords(ctx, arr, e.Source)
	if err != nil {
		return err
	}
	if rows == nil && len(arr) > 0 {
		return nil
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	total := len(rows)
	e.Rows, e.Columns, e.TotalRows = rows, cols, &total
	sum := sha256.Sum256([]byte(e.RawText))
	e.SHA256 = hex.EncodeToString(sum[:]) // of the full reply, whose other fields are dropped here
	e.RawText, e.EstimatedBytes = "", estBytes+128
	return nil
}

func (env *vshExecEnv) lookupEvidence(rawID string) (*vshEvidenceEntry, error) {
	id := strings.TrimPrefix(strings.TrimSpace(rawID), "/evidence/")
	id = strings.TrimSuffix(id, ".json")
	if id == "" {
		return nil, errors.New("evidence_id is required")
	}
	if e, ok := env.vshState.getEvidence(id); ok {
		return e, nil
	}
	if env.vshState.isStaleHandle(id, "ev") {
		return nil, fmt.Errorf("evidence %q belongs to an earlier session runtime and is no longer live; re-read the source", id)
	}
	return nil, fmt.Errorf("evidence %q not found", id)
}

func (env *vshExecEnv) resolveTextSource(source string) (text string, parentIDs []string, label string, trunc bool, err error) {
	src := strings.TrimSpace(source)
	if src == "" {
		return "", nil, "", false, errors.New("source path or evidence_id is required")
	}
	if strings.HasPrefix(src, "ev_") {
		e, err := env.lookupEvidence(src)
		if err != nil {
			return "", nil, "", false, err
		}
		if e.RawText == "" && (e.Data != nil || e.Rows != nil) {
			var src any = e.Data
			if e.Rows != nil {
				src = e.Rows
			}
			b, _ := json.Marshal(src)
			return string(b), []string{e.EvidenceID}, e.EvidenceID, e.Truncated, nil
		}
		return e.RawText, []string{e.EvidenceID}, e.EvidenceID, e.Truncated, nil
	}
	clean, err := normalizeVFSPath(src)
	if err != nil {
		return "", nil, "", false, err
	}
	parts := splitVFSPath(clean)
	if len(parts) < 2 {
		return "", nil, "", false, fmt.Errorf("unsupported source %q", source)
	}
	switch parts[0] {
	case "evidence":
		return env.resolveTextSource(strings.TrimSuffix(parts[1], ".json"))
	case "files":
		rel := strings.Join(parts[1:], "/")
		relSlash, raw, shaHex, fTrunc, err := env.fs.ReadFileRaw(rel)
		if err != nil {
			return "", nil, "", false, err
		}
		ev, err := env.recordEvidence(vshEvidenceEntry{
			CallID:    env.nextCallID("file_read"),
			Kind:      "file",
			Source:    "/files/" + relSlash,
			Summary:   fmt.Sprintf("Read /files/%s (%d bytes)", relSlash, len(raw)),
			SHA256:    shaHex,
			Truncated: fTrunc,
			RawText:   raw,
		})
		if err != nil {
			return "", nil, "", false, err
		}
		return raw, []string{ev.EvidenceID}, "/files/" + relSlash, fTrunc, nil
	case "work":
		norm, raw, err := env.vshState.work.read(clean)
		if err != nil {
			return "", nil, "", false, err
		}
		return raw, nil, norm, false, nil
	default:
		return "", nil, "", false, fmt.Errorf("source %q must be an evidence_id, /files/..., or /work/...", source)
	}
}

func (env *vshExecEnv) opParseCSV(ctx context.Context, source, delimiter string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	raw, parents, label, srcTrunc, err := env.resolveTextSource(source)
	if err != nil {
		return nil, err
	}
	if len(raw) > vshMaxEvidenceStoredBytes {
		return nil, fmt.Errorf("CSV source %s exceeds maximum size (%d bytes)", label, vshMaxEvidenceStoredBytes)
	}
	r := csv.NewReader(strings.NewReader(raw))
	r.FieldsPerRecord = -1
	if d := strings.TrimSpace(delimiter); len(d) == 1 {
		r.Comma = rune(d[0])
	}
	header, err := r.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			zero := 0
			ev, rerr := env.recordEvidence(vshEvidenceEntry{
				CallID:    env.nextCallID("parse_csv"),
				Kind:      "derived",
				Source:    "parse_csv:" + label,
				ParentIDs: parents,
				Summary:   fmt.Sprintf("Parsed empty CSV from %s", label),
				Truncated: srcTrunc,
				TotalRows: &zero,
				Rows:      []map[string]any{},
			})
			if rerr != nil {
				return nil, rerr
			}
			return env.evidenceHandleMap(ev), nil
		}
		return nil, fmt.Errorf("parse CSV header: %w", err)
	}
	if len(header) > vshMaxCSVColumns {
		return nil, fmt.Errorf("CSV %s has %d columns (max %d)", label, len(header), vshMaxCSVColumns)
	}
	cols := make([]string, len(header))
	colBytes := 128
	for i, h := range header {
		h = strings.Clone(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		if h == "" {
			h = fmt.Sprintf("col_%d", i+1)
		}
		cols[i] = h
		colBytes += 24 + len(h)
	}
	if colBytes > vshMaxEvidenceStoredBytes {
		return nil, fmt.Errorf("CSV %s header exceeds parsed memory budget (max %d bytes)", label, vshMaxEvidenceStoredBytes)
	}

	var rows []map[string]any
	totalCells := 0
	estBytes := colBytes
	for {
		if len(rows)&255 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse CSV row %d: %w", len(rows)+2, err)
		}
		if len(rows) >= vshMaxCSVRows {
			return nil, fmt.Errorf("CSV %s exceeds row budget (max %d rows)", label, vshMaxCSVRows)
		}
		if len(rec) > len(cols) {
			return nil, fmt.Errorf("CSV %s row %d has %d fields (exceeds header column count %d)", label, len(rows)+2, len(rec), len(cols))
		}
		fieldCount := len(rec)
		totalCells += fieldCount
		if totalCells > vshMaxCSVCells {
			return nil, fmt.Errorf("CSV %s exceeds cell budget (max %d cells)", label, vshMaxCSVCells)
		}
		// Estimate heap bytes BEFORE allocating the row map (including slice pointer slot).
		rowBytes := 64 + 16
		for i := 0; i < fieldCount; i++ {
			trimmed := strings.TrimSpace(rec[i])
			rowBytes += len(cols[i]) + len(trimmed) + 24
		}
		estBytes += rowBytes
		if estBytes > vshMaxEvidenceStoredBytes {
			return nil, fmt.Errorf("CSV %s exceeds parsed memory budget (max %d bytes)", label, vshMaxEvidenceStoredBytes)
		}

		m := make(map[string]any, fieldCount)
		for i := 0; i < fieldCount; i++ {
			val := strings.TrimSpace(rec[i])
			scalar := parseCellScalar(val)
			// Detach retained strings from csv.Reader's shared record buffer.
			if s, ok := scalar.(string); ok {
				scalar = strings.Clone(s)
			}
			m[cols[i]] = scalar
		}
		rows = append(rows, m)
	}
	if cap(rows) > len(rows) {
		exact := make([]map[string]any, len(rows))
		copy(exact, rows)
		rows = exact
	}
	total := len(rows)
	if rows == nil {
		rows = []map[string]any{}
	}
	ev, err := env.recordEvidence(vshEvidenceEntry{
		CallID:    env.nextCallID("parse_csv"),
		Kind:      "derived",
		Source:    "parse_csv:" + label,
		ParentIDs: parents,
		Summary:   fmt.Sprintf("Parsed %d CSV rows (%d columns) from %s", total, len(cols), label),
		Truncated: srcTrunc,
		TotalRows: &total,
		Columns:   cols,
		Rows:      rows,
	})
	if err != nil {
		return nil, err
	}
	return env.evidenceHandleMap(ev), nil
}

// parseCellScalar converts clean numeric literals to float64 while strictly preserving
// leading-zero identifiers (e.g. "00123", "0123", "+123") as strings.
func parseCellScalar(s string) any {
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "+") {
		return s
	}
	if len(s) > 1 && s[0] == '0' && s[1] != '.' {
		return s
	}
	if len(s) > 2 && s[0] == '-' && s[1] == '0' && s[2] != '.' {
		return s
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		// Preserve integers >= 2^53 (e.g. 64-bit Snowflake/database IDs) as exact strings so
		// float64 conversion never silently rounds them.
		if i >= (1<<53) || i <= -(1<<53) {
			return s
		}
		return float64(i)
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f
	}
	return s
}

type boundedJSONState struct {
	ctx      context.Context
	dec      *json.Decoder
	maxDepth int
	maxNodes int
	maxBytes int
	nodes    int
	estBytes int
}

// decodeBoundedJSON decodes JSON token-by-token using dec.UseNumber() (preserving exact
// 64-bit integers >= 2^53) while enforcing depth, node count, estimated retained bytes,
// and cancellation BEFORE full structures are allocated on the Go heap.
func decodeBoundedJSON(ctx context.Context, raw string, maxDepth, maxNodes, maxBytes int) (any, int, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	st := &boundedJSONState{
		ctx:      ctx,
		dec:      dec,
		maxDepth: maxDepth,
		maxNodes: maxNodes,
		maxBytes: maxBytes,
	}
	val, err := st.readValue(0)
	if err != nil {
		return nil, 0, err
	}
	if tok, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, 0, err
		}
		return nil, 0, fmt.Errorf("unexpected trailing JSON token %v", tok)
	}
	return val, st.estBytes, nil
}

func (s *boundedJSONState) charge(nodes, bytes int) error {
	s.nodes += nodes
	if s.nodes&255 == 0 {
		if err := s.ctx.Err(); err != nil {
			return err
		}
	}
	if s.nodes > s.maxNodes {
		return fmt.Errorf("JSON exceeds node budget (max %d nodes)", s.maxNodes)
	}
	s.estBytes += bytes
	if s.estBytes > s.maxBytes {
		return fmt.Errorf("JSON exceeds parsed memory budget (max %d bytes)", s.maxBytes)
	}
	return nil
}

func (s *boundedJSONState) readValue(depth int) (any, error) {
	if depth > s.maxDepth {
		return nil, fmt.Errorf("JSON exceeds nesting depth limit (max %d)", s.maxDepth)
	}
	tok, err := s.dec.Token()
	if err != nil {
		return nil, err
	}
	return s.parseToken(tok, depth)
}

func (s *boundedJSONState) parseToken(tok json.Token, depth int) (any, error) {
	switch d := tok.(type) {
	case json.Delim:
		switch d {
		case '{':
			if depth+1 > s.maxDepth {
				return nil, fmt.Errorf("JSON exceeds nesting depth limit (max %d)", s.maxDepth)
			}
			if err := s.charge(1, 64); err != nil {
				return nil, err
			}
			obj := make(map[string]any)
			for s.dec.More() {
				kTok, err := s.dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kTok.(string)
				if !ok {
					return nil, errors.New("JSON object key must be a string")
				}
				if err := s.charge(1, 24+len(key)); err != nil {
					return nil, err
				}
				val, err := s.readValue(depth + 1)
				if err != nil {
					return nil, err
				}
				obj[key] = val
			}
			endTok, err := s.dec.Token()
			if err != nil {
				return nil, err
			}
			if endTok != json.Delim('}') {
				return nil, errors.New("expected closing '}'")
			}
			return obj, nil
		case '[':
			if depth+1 > s.maxDepth {
				return nil, fmt.Errorf("JSON exceeds nesting depth limit (max %d)", s.maxDepth)
			}
			if err := s.charge(1, 32); err != nil {
				return nil, err
			}
			arr := make([]any, 0)
			for s.dec.More() {
				if err := s.charge(0, 16); err != nil {
					return nil, err
				}
				val, err := s.readValue(depth + 1)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			endTok, err := s.dec.Token()
			if err != nil {
				return nil, err
			}
			if endTok != json.Delim(']') {
				return nil, errors.New("expected closing ']'")
			}
			return arr, nil
		default:
			return nil, fmt.Errorf("unexpected JSON delimiter %q", d)
		}
	case string:
		if err := s.charge(1, 24+len(d)); err != nil {
			return nil, err
		}
		return d, nil
	default:
		if err := s.charge(1, 16); err != nil {
			return nil, err
		}
		return d, nil
	}
}

func (env *vshExecEnv) opParseJSON(ctx context.Context, source string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	raw, parents, label, srcTrunc, err := env.resolveTextSource(source)
	if err != nil {
		return nil, err
	}
	if len(raw) > vshMaxEvidenceStoredBytes {
		return nil, fmt.Errorf("JSON source %s exceeds maximum size (%d bytes)", label, vshMaxEvidenceStoredBytes)
	}
	parsed, estBytes, err := decodeBoundedJSON(ctx, raw, vshMaxJSONDepth, vshMaxJSONNodes, vshMaxEvidenceStoredBytes)
	if err != nil {
		return nil, fmt.Errorf("parse JSON from %s: %w", label, err)
	}
	entry := vshEvidenceEntry{
		CallID:         env.nextCallID("parse_json"),
		Kind:           "derived",
		Source:         "parse_json:" + label,
		ParentIDs:      parents,
		Truncated:      srcTrunc,
		Data:           parsed,
		EstimatedBytes: estBytes + 128,
	}
	// If the JSON value is a list of objects within budgets, expose it as tabular Rows.
	// Non-object arrays remain non-tabular (Rows=nil, TotalRows=nil) so query_rows /
	// check.unique never treat them as empty 0-row tables.
	if arr, ok := parsed.([]any); ok {
		rows, cols, err := tabulateJSONRecords(ctx, arr, label)
		if err != nil {
			return nil, err
		}
		if rows != nil {
			total := len(rows)
			entry.Rows = rows
			entry.Columns = cols
			entry.TotalRows = &total
			entry.Data = nil // avoid retaining duplicate Data + Rows in memory
			entry.Summary = fmt.Sprintf("Parsed %d JSON records from %s", total, label)
		} else {
			entry.Summary = fmt.Sprintf("Parsed non-tabular JSON array (%d items) from %s", len(arr), label)
		}
	} else {
		entry.Summary = fmt.Sprintf("Parsed JSON value from %s", label)
	}
	ev, err := env.recordEvidence(entry)
	if err != nil {
		return nil, err
	}
	return env.evidenceHandleMap(ev), nil
}

// tabulateJSONRecords converts a list of JSON objects into bounded table rows and sorted
// columns. It returns nil rows when the list is empty or holds anything but objects.
func tabulateJSONRecords(ctx context.Context, arr []any, label string) ([]map[string]any, []string, error) {
	if len(arr) > vshMaxCSVRows {
		return nil, nil, fmt.Errorf("JSON array from %s exceeds row budget (max %d items)", label, vshMaxCSVRows)
	}
	if len(arr) == 0 {
		return nil, nil, nil
	}
	rows := make([]map[string]any, 0, len(arr))
	colSet := make(map[string]bool)
	totalCells := 0
	for idx, item := range arr {
		if idx&255 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, nil, nil
		}
		totalCells += len(obj)
		if totalCells > vshMaxCSVCells {
			return nil, nil, fmt.Errorf("JSON records from %s exceed cell budget (max %d cells)", label, vshMaxCSVCells)
		}
		for k := range obj {
			colSet[k] = true
		}
		if len(colSet) > vshMaxCSVColumns {
			return nil, nil, fmt.Errorf("JSON records from %s exceed column budget (max %d columns)", label, vshMaxCSVColumns)
		}
		rows = append(rows, obj)
	}
	cols := make([]string, 0, len(colSet))
	for k := range colSet {
		cols = append(cols, k)
	}
	sort.Strings(cols)
	return rows, cols, nil
}

// opQueryRows runs deterministic, budget-bounded host-side filter, group_by, aggregate
// (count/sum/avg/min/max), sort_by, and limit over the FULL row set of an evidence table.
func (env *vshExecEnv) opQueryRows(ctx context.Context, evidenceID string, spec map[string]any) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	src, err := env.lookupEvidence(evidenceID)
	if err != nil {
		return nil, err
	}
	if src.Rows == nil {
		return nil, fmt.Errorf("evidence %q is not tabular (call ops.parse_csv or ops.parse_json on an array of objects first)", src.EvidenceID)
	}
	if err := validateQuerySpec(spec); err != nil {
		return nil, err
	}
	groupBy := argStringSlice(spec, "group_by")
	if len(groupBy) > vshMaxQueryGroupBy {
		return nil, fmt.Errorf("query_rows group_by supports at most %d fields (got %d)", vshMaxQueryGroupBy, len(groupBy))
	}
	aggs, err := parseAggSpecsStrict(spec["aggregates"])
	if err != nil {
		return nil, err
	}
	if len(aggs) > vshMaxQueryAggs {
		return nil, fmt.Errorf("query_rows supports at most %d aggregates (got %d)", vshMaxQueryAggs, len(aggs))
	}
	sortField, sortDesc, err := parseSortSpecStrict(spec["sort_by"])
	if err != nil {
		return nil, err
	}

	// 1. Filter rows with cancellation checks.
	filtered := make([]map[string]any, 0, len(src.Rows))
	where := spec["where"]
	for i, row := range src.Rows {
		if i&255 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if matchesWhere(row, where) {
			filtered = append(filtered, row)
		}
	}

	// 2. Optional group_by + aggregates with group-count and retained-byte budgets.
	var outRows []map[string]any
	var outCols []string

	if len(groupBy) > 0 || len(aggs) > 0 {
		type bucket struct {
			keyVals map[string]any
			rows    []map[string]any
		}
		buckets := make(map[string]*bucket)
		var order []string
		for i, row := range filtered {
			if i&255 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			var kb strings.Builder
			kv := make(map[string]any, len(groupBy))
			for j, g := range groupBy {
				if j > 0 {
					kb.WriteByte('\x1f')
				}
				v := row[g]
				kv[g] = v
				kb.WriteString(fmt.Sprint(v))
			}
			k := kb.String()
			b := buckets[k]
			if b == nil {
				if len(buckets) >= vshMaxQueryGroups {
					return nil, fmt.Errorf("query_rows exceeded group cardinality budget (max %d groups)", vshMaxQueryGroups)
				}
				b = &bucket{keyVals: kv}
				buckets[k] = b
				order = append(order, k)
			}
			b.rows = append(b.rows, row)
		}
		if len(order) == 0 && len(groupBy) == 0 {
			order = []string{""}
			buckets[""] = &bucket{keyVals: map[string]any{}}
		}
		outCols = append(outCols, groupBy...)
		for _, ag := range aggs {
			outCols = append(outCols, ag.as)
		}
		outRows = make([]map[string]any, 0, len(order))
		estBytes := 128
		for i, k := range order {
			if i&255 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			b := buckets[k]
			rec := make(map[string]any, len(outCols))
			estBytes += 64
			for _, g := range groupBy {
				rec[g] = b.keyVals[g]
				estBytes += len(g) + 24
				if s, ok := rec[g].(string); ok {
					estBytes += len(s)
				}
			}
			for _, ag := range aggs {
				rec[ag.as] = evalAgg(ag, b.rows)
				estBytes += len(ag.as) + 24
			}
			if estBytes > vshMaxEvidenceStoredBytes {
				return nil, fmt.Errorf("query_rows result exceeds memory budget (max %d bytes)", vshMaxEvidenceStoredBytes)
			}
			outRows = append(outRows, rec)
		}
	} else {
		outRows = filtered
		outCols = append([]string(nil), src.Columns...)
	}

	// 3. Optional sort_by.
	if sortField != "" {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sort.SliceStable(outRows, func(i, j int) bool {
			cmp := compareRowValues(outRows[i][sortField], outRows[j][sortField])
			if sortDesc {
				return cmp > 0
			}
			return cmp < 0
		})
	}

	// 4. Optional limit (copy into a right-sized slice so discarded rows in the
	// backing array are never retained after parent eviction).
	truncated := src.Truncated
	if lim := argInt(spec, "limit"); lim > 0 && lim < len(outRows) {
		limited := make([]map[string]any, lim)
		copy(limited, outRows[:lim])
		outRows = limited
		truncated = true
	} else if cap(outRows) > len(outRows) {
		exact := make([]map[string]any, len(outRows))
		copy(exact, outRows)
		outRows = exact
	}

	if outRows == nil {
		outRows = []map[string]any{}
	}
	total := len(outRows)
	entry := vshEvidenceEntry{
		CallID:    env.nextCallID("query_rows"),
		Kind:      "derived",
		Source:    "query_rows:" + src.EvidenceID,
		ParentIDs: []string{src.EvidenceID},
		Summary:   fmt.Sprintf("Derived %d rows from %s", total, src.EvidenceID),
		Truncated: truncated,
		TotalRows: &total,
		Columns:   outCols,
		Rows:      outRows,
	}
	entry.EstimatedBytes = estimateEvidenceEntryBytes(&entry)
	if entry.EstimatedBytes > vshMaxEvidenceStoredBytes {
		return nil, fmt.Errorf("query_rows output exceeds memory budget (max %d bytes)", vshMaxEvidenceStoredBytes)
	}
	ev, err := env.recordEvidence(entry)
	if err != nil {
		return nil, err
	}
	return env.evidenceHandleMap(ev), nil
}

func validateQuerySpec(spec map[string]any) error {
	for k := range spec {
		switch k {
		case "where", "group_by", "aggregates", "sort_by", "limit":
		default:
			return fmt.Errorf("unknown query_rows spec key %q (allowed: where, group_by, aggregates, sort_by, limit)", k)
		}
	}
	if gb, exists := spec["group_by"]; exists && gb != nil {
		arr, ok := gb.([]any)
		if !ok {
			return errors.New("query_rows group_by must be a list of column names")
		}
		for _, item := range arr {
			if s, ok := item.(string); !ok || strings.TrimSpace(s) == "" {
				return errors.New("query_rows group_by entries must be non-empty strings")
			}
		}
	}
	if lim, exists := spec["limit"]; exists && lim != nil {
		f, ok := asFloat(lim)
		if !ok || f < 0 {
			return errors.New("query_rows limit must be a non-negative integer")
		}
	}
	return validateWhere(spec["where"])
}

func validateWhere(where any) error {
	if where == nil {
		return nil
	}
	switch w := where.(type) {
	case map[string]any:
		return nil
	case []any:
		for i, item := range w {
			cond, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("where[%d] must be a dict {field, op, value}", i)
			}
			field, ok := cond["field"].(string)
			if !ok || strings.TrimSpace(field) == "" {
				return fmt.Errorf("where[%d] requires a non-empty string 'field'", i)
			}
			op := strings.ToLower(strings.TrimSpace(argStr(cond, "op")))
			if op == "" {
				op = "=="
			}
			switch op {
			case "==", "eq", "!=", "ne", ">", "gt", ">=", "gte", "<", "lt", "<=", "lte", "contains":
			default:
				return fmt.Errorf("where[%d] has unsupported operator %q", i, op)
			}
		}
		return nil
	default:
		return errors.New("query_rows where must be a dict or a list of {field, op, value} conditions")
	}
}

type aggSpec struct {
	op    string // count | sum | avg | min | max
	field string
	as    string
}

func parseAggSpecsStrict(raw any) ([]aggSpec, error) {
	if raw == nil {
		return nil, nil
	}
	arr, ok := raw.([]any)
	if !ok {
		return nil, errors.New("query_rows aggregates must be a list of {op, field, as} objects")
	}
	out := make([]aggSpec, 0, len(arr))
	for i, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("aggregates[%d] must be an object", i)
		}
		op := strings.ToLower(strings.TrimSpace(argStr(m, "op")))
		field := strings.TrimSpace(argStr(m, "field"))
		as := strings.TrimSpace(argStr(m, "as"))
		switch op {
		case "count", "sum", "avg", "min", "max":
		default:
			return nil, fmt.Errorf("aggregates[%d] has unsupported op %q (allowed: count, sum, avg, min, max)", i, op)
		}
		if op != "count" && field == "" {
			return nil, fmt.Errorf("aggregates[%d] (%s) requires 'field'", i, op)
		}
		if as == "" {
			if field != "" {
				as = op + "_" + field
			} else {
				as = op
			}
		}
		out = append(out, aggSpec{op: op, field: field, as: as})
	}
	return out, nil
}

func evalAgg(ag aggSpec, rows []map[string]any) any {
	if ag.op == "count" {
		if ag.field == "" || ag.field == "*" {
			return float64(len(rows))
		}
		n := 0
		for _, r := range rows {
			if v, ok := r[ag.field]; ok && v != nil && fmt.Sprint(v) != "" {
				n++
			}
		}
		return float64(n)
	}
	var nums []float64
	for _, r := range rows {
		if f, ok := asFloat(r[ag.field]); ok {
			nums = append(nums, f)
		}
	}
	if len(nums) == 0 {
		if ag.op == "sum" {
			return float64(0)
		}
		return nil
	}
	switch ag.op {
	case "sum":
		var s float64
		for _, x := range nums {
			s += x
		}
		return s
	case "avg":
		var s float64
		for _, x := range nums {
			s += x
		}
		return s / float64(len(nums))
	case "min":
		m := nums[0]
		for _, x := range nums[1:] {
			if x < m {
				m = x
			}
		}
		return m
	case "max":
		m := nums[0]
		for _, x := range nums[1:] {
			if x > m {
				m = x
			}
		}
		return m
	default:
		return nil
	}
}

func matchesWhere(row map[string]any, where any) bool {
	if where == nil {
		return true
	}
	switch w := where.(type) {
	case map[string]any:
		for k, want := range w {
			if compareRowValues(row[k], want) != 0 {
				return false
			}
		}
		return true
	case []any:
		for _, item := range w {
			cond := item.(map[string]any)
			field := argStr(cond, "field")
			op := strings.ToLower(strings.TrimSpace(argStr(cond, "op")))
			if op == "" {
				op = "=="
			}
			got := row[field]
			want := cond["value"]
			switch op {
			case "==", "eq":
				if compareRowValues(got, want) != 0 {
					return false
				}
			case "!=", "ne":
				if compareRowValues(got, want) == 0 {
					return false
				}
			case ">", "gt":
				if compareRowValues(got, want) <= 0 {
					return false
				}
			case ">=", "gte":
				if compareRowValues(got, want) < 0 {
					return false
				}
			case "<", "lt":
				if compareRowValues(got, want) >= 0 {
					return false
				}
			case "<=", "lte":
				if compareRowValues(got, want) > 0 {
					return false
				}
			case "contains":
				if !strings.Contains(strings.ToLower(fmt.Sprint(got)), strings.ToLower(fmt.Sprint(want))) {
					return false
				}
			}
		}
		return true
	default:
		return false
	}
}

func parseSortSpecStrict(raw any) (string, bool, error) {
	if raw == nil {
		return "", false, nil
	}
	switch s := raw.(type) {
	case string:
		t := strings.TrimSpace(s)
		if strings.HasPrefix(t, "-") {
			return strings.TrimPrefix(t, "-"), true, nil
		}
		return t, false, nil
	case map[string]any:
		f := strings.TrimSpace(argStr(s, "field"))
		if f == "" {
			return "", false, errors.New("query_rows sort_by object requires non-empty 'field'")
		}
		return f, argBool(s, "desc"), nil
	default:
		return "", false, errors.New("query_rows sort_by must be a string or {field, desc} object")
	}
}

func asExactInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case json.Number:
		i, err := strconv.ParseInt(string(x), 10, 64)
		return i, err == nil
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) && math.Trunc(x) == x && math.Abs(x) < vshMaxExactFloat64Int {
			return int64(x), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func compareRowValues(a, b any) int {
	if ai, aok := asExactInt64(a); aok {
		if bi, bok := asExactInt64(b); bok {
			switch {
			case ai < bi:
				return -1
			case ai > bi:
				return 1
			default:
				return 0
			}
		}
	}
	af, aok := asFloat(a)
	bf, bok := asFloat(b)
	if aok && bok {
		switch {
		case af < bf:
			return -1
		case af > bf:
			return 1
		default:
			return 0
		}
	}
	as, bs := fmt.Sprint(a), fmt.Sprint(b)
	return strings.Compare(as, bs)
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case string:
		s := strings.TrimSpace(x)
		if len(s) > 1 && s[0] == '0' && s[1] != '.' {
			return 0, false
		}
		if len(s) > 2 && s[0] == '-' && s[1] == '0' && s[2] != '.' {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

func (env *vshExecEnv) appendCheck(kind, label string, passed bool, detail string) (map[string]any, error) {
	k, _ := truncateTextPreview(strings.TrimSpace(kind), vshMaxCheckKindBytes)
	k = strings.Clone(k)
	lbl, lblTrunc := truncateTextPreview(label, vshMaxCheckLabelBytes)
	lbl = strings.Clone(lbl)
	if lblTrunc {
		lbl += "…"
	}
	det, detTrunc := truncateTextPreview(detail, vshMaxCheckDetailBytes)
	det = strings.Clone(det)
	if detTrunc {
		det += "…"
	}
	rec := vshCheckRecord{Kind: k, Label: lbl, Passed: passed, Detail: det}
	entryBytes := len(rec.Kind) + len(rec.Label) + len(rec.Detail) + 64
	if len(env.checks) >= vshMaxChecksPerExec || env.checksBytes+entryBytes > vshMaxChecksBytes {
		return nil, fmt.Errorf("check record budget exceeded (max %d checks / %d bytes per exec)", vshMaxChecksPerExec, vshMaxChecksBytes)
	}
	env.checks = append(env.checks, rec)
	env.checksBytes += entryBytes
	return map[string]any{"kind": rec.Kind, "label": rec.Label, "passed": rec.Passed, "detail": rec.Detail}, nil
}

func (env *vshExecEnv) opRecordCheck(kind, label string, passed bool, detail string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	return env.appendCheck(kind, label, passed, detail)
}

func (env *vshExecEnv) opCheckRows(ctx context.Context, kind string, target any, expected int, keyField, label string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Resolve strictly: unresolved evidence handles fail closed instead of looking like empty lists.
	var ev *vshEvidenceEntry
	var listItems []any
	var hasList bool
	var completeKnown, completeVal bool

	switch t := target.(type) {
	case string:
		found, err := env.lookupEvidence(t)
		if err != nil {
			return nil, fmt.Errorf("check.%s: %w", kind, err)
		}
		ev = found
	case map[string]any:
		if id, ok := t["evidence_id"].(string); ok && strings.TrimSpace(id) != "" {
			found, err := env.lookupEvidence(id)
			if err != nil {
				return nil, fmt.Errorf("check.%s: %w", kind, err)
			}
			ev = found
		}
		if c, ok := t["complete"].(bool); ok {
			completeKnown, completeVal = true, c
		} else if tr, ok := t["truncated"].(bool); ok {
			completeKnown, completeVal = true, !tr
		}
		if entries, ok := t["entries"].([]any); ok {
			listItems = entries
			hasList = true
		}
	case []any:
		listItems = t
		hasList = true
	default:
		return nil, fmt.Errorf("check.%s: target must be an evidence_id, evidence handle, list page, or list", kind)
	}

	var passed bool
	var detail string

	switch kind {
	case "complete":
		switch {
		case ev != nil:
			passed = !ev.Truncated
			detail = fmt.Sprintf("%s truncated=%v", ev.EvidenceID, ev.Truncated)
		case completeKnown:
			passed = completeVal
			detail = fmt.Sprintf("complete=%v", completeVal)
		default:
			return nil, errors.New("check.complete: target does not carry completeness metadata")
		}
	case "row_count":
		var actual int
		switch {
		case ev != nil:
			if ev.Rows == nil {
				return nil, fmt.Errorf("check.row_count: evidence %q is not tabular", ev.EvidenceID)
			}
			if ev.Truncated {
				return nil, fmt.Errorf("check.row_count: evidence %q is truncated and cannot verify total row count", ev.EvidenceID)
			}
			actual = len(ev.Rows)
		case hasList:
			if completeKnown && !completeVal {
				return nil, errors.New("check.row_count: target page is truncated/incomplete")
			}
			actual = len(listItems)
		default:
			return nil, errors.New("check.row_count: target is not tabular evidence or a list")
		}
		passed = actual == expected
		detail = fmt.Sprintf("actual=%d expected=%d", actual, expected)
	case "unique":
		if ev == nil && !hasList {
			return nil, errors.New("check.unique: target is not tabular evidence or a list")
		}
		if ev != nil {
			if ev.Rows == nil {
				return nil, fmt.Errorf("check.unique: evidence %q is not tabular", ev.EvidenceID)
			}
			if ev.Truncated {
				return nil, fmt.Errorf("check.unique: evidence %q is truncated and cannot prove uniqueness", ev.EvidenceID)
			}
			if keyField != "" && len(ev.Columns) > 0 && !slices.Contains(ev.Columns, keyField) {
				return nil, fmt.Errorf("check.unique: column %q not found in %s (columns: %s)", keyField, ev.EvidenceID, strings.Join(ev.Columns, ", "))
			}
		} else if completeKnown && !completeVal {
			return nil, errors.New("check.unique: target page is truncated/incomplete")
		}
		seen := make(map[string]bool)
		dups := 0
		checkKey := func(v any) {
			k := fmt.Sprint(v)
			if seen[k] {
				dups++
			}
			seen[k] = true
		}
		if ev != nil {
			for idx, r := range ev.Rows {
				if idx&255 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				if keyField != "" {
					val, exists := r[keyField]
					if !exists {
						return nil, fmt.Errorf("check.unique: column %q missing in row %d", keyField, idx)
					}
					checkKey(val)
				} else {
					b, _ := json.Marshal(r)
					checkKey(string(b))
				}
			}
		} else {
			for idx, item := range listItems {
				if idx&255 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				if keyField != "" {
					m, ok := item.(map[string]any)
					if !ok {
						return nil, fmt.Errorf("check.unique: row %d is not an object (cannot read key %q)", idx, keyField)
					}
					val, exists := m[keyField]
					if !exists {
						return nil, fmt.Errorf("check.unique: key %q missing in row %d", keyField, idx)
					}
					checkKey(val)
					continue
				}
				checkKey(item)
			}
		}
		passed = dups == 0
		detail = fmt.Sprintf("unique=%d duplicates=%d", len(seen), dups)
	default:
		return nil, fmt.Errorf("unknown check kind %q", kind)
	}

	return env.appendCheck(kind, label, passed, detail)
}

func (env *vshExecEnv) buildHelp(topic string) string {
	t := strings.ToLower(strings.TrimSpace(topic))
	switch t {
	case "ops.query_rows", "query_rows":
		return strings.TrimSpace(`
ops.query_rows(evidence_id, spec) -> derived evidence handle

Runs host-side filter, group_by, aggregate, sort_by, and limit over ALL rows of a tabular evidence handle (from ops.parse_csv, ops.parse_json on an array of objects, or an ops.http endpoint that returns rows such as a search).

Allowed top-level keys (strict — unknown keys fail):
- where: dict of exact equality {"col": "val"} OR list of {"field": "...", "op": "...", "value": ...}
  Supported ops: == (eq), != (ne), > (gt), >= (gte), < (lt), <= (lte), contains (case-insensitive)
- group_by: list of up to 8 column names
- aggregates: list of up to 16 objects {"op": "count|sum|avg|min|max", "field": "col", "as": "alias"} ("field" optional for count)
- sort_by: "col" (asc), "-col" (desc), or {"field": "col", "desc": true}
- limit: non-negative integer

Example spec JSON:
` + "```json\n" + `{
  "where": [
    {"field": "status", "op": "==", "value": "active"},
    {"field": "amount", "op": ">=", "value": 100}
  ],
  "group_by": ["region"],
  "aggregates": [
    {"op": "count", "as": "rows"},
    {"op": "sum", "field": "amount", "as": "total_amount"}
  ],
  "sort_by": {"field": "total_amount", "desc": true},
  "limit": 20
}
` + "```") + "\n"

	case "ops.prepare_changes", "prepare_changes", "commit_changes":
		return strings.TrimSpace(`
ops.prepare_changes(items) -> {proposal_id, digest, needs_approval, items}

Freezes one or more staged mutations (workspace files, CLI actions, HTTP calls) into a single atomic proposal bundle, then call top-level commit_changes(proposal_id, idempotency_key) outside exec.
- Bundle related mutations together in ONE ops.prepare_changes([...]) call instead of splitting across turns.
- Items may be inline dicts OR "/work/<draft>.json" paths written with work.write(...).
- Unknown keys on any item are strictly rejected.
- See help("draft:file"), help("draft:cli"), and help("draft:http") for per-kind fields.

Example multi-item bundle JSON (write a report + stage a CLI action in one commit):
` + "```json\n" + `[
  {
    "kind": "file",
    "operation": "write",
    "path": "summary.md",
    "content": "# Summary\n\nAll checks passed.\n"
  },
  {
    "kind": "cli",
    "integration": "markfile",
    "args": ["create", "Weekly Summary", "All checks passed."]
  }
]
` + "```") + "\n"

	case "draft:file", "file":
		return strings.TrimSpace(`
Staged workspace file change (kind="file")

Allowed keys (strict — unknown keys fail):
- operation="write": kind, operation, path, content, optional expected_sha256 (current file revision or absence is frozen automatically)
- operation="edit":  kind, operation, path, old_text, new_text, optional expected_sha256 (old_text must match uniquely)

Write example JSON:
` + "```json\n" + `{
  "kind": "file",
  "operation": "write",
  "path": "reports/q4.md",
  "content": "# Q4 Report\n"
}
` + "```" + `

Edit example JSON:
` + "```json\n" + `{
  "kind": "file",
  "operation": "edit",
  "path": "reports/q4.md",
  "old_text": "# Q4 Report",
  "new_text": "# Q4 Final Report"
}
` + "```") + "\n"

	case "draft:cli", "cli":
		return strings.TrimSpace(`
Staged external CLI action (kind="cli")

Allowed keys (strict): kind, integration, args.
- integration: lowercase tool ID from vfs.ls("/tools")
- args: non-empty list of string CLI arguments matching allow_subcommands or confirm_subcommands
- Read-only subcommands listed in read_only_subcommands can run directly inside exec via ops.cli(integration, args).

Example JSON:
` + "```json\n" + `{
  "kind": "cli",
  "integration": "markfile",
  "args": ["append", "doc-123", "Updated notes"]
}
` + "```") + "\n"

	case "draft:http", "http":
		return strings.TrimSpace(`
Staged external HTTP call (kind="http")

Allowed keys (strict): kind, integration, endpoint, params.
- integration: lowercase HTTP tool ID from vfs.ls("/tools")
- endpoint: declared endpoint name from vfs.read("/tools/<name>")
- params: object containing only declared query/path/body parameters for that endpoint
- Read-only endpoints (confirm=false in /tools/<name>) can run directly inside exec via ops.http(integration, endpoint, params).

Example JSON:
` + "```json\n" + `{
  "kind": "http",
  "integration": "crm",
  "endpoint": "update_note",
  "params": {"id": "acct-1", "body": "Followed up"}
}
` + "```") + "\n"

	case "vfs":
		return strings.TrimSpace(`
VFS paths & discovery (search-first):
- vfs.find(path, query, cursor='', limit=50) -> search /files, /tools, /skills, or /skills/<name>[/references]
- vfs.show(path, start_line=0, end_line=0, max_rows=20) -> compact inspection string (Markdown/TSV) for files, tools, skills, evidence, work
- vfs.text(path, start_line=0, end_line=0) -> plain str content (safe to slice with [:N])
- vfs.read(path, start_line=0, end_line=0) / vfs.json(path) -> structured dict/handle for programmatic use
- vfs.read_many([path1, path2, ...]) -> batch read up to 10 paths in one call
- vfs.ls(path='/', cursor='', limit=50) -> {path, entries, next_cursor, total_shown, complete}
  /files[/subdir]        Workspace files
  /tools                 Integrations with meta.callable_in_exec, meta.needs_connect, meta.read_only_subcommands, meta.confirm_subcommands, meta.skill_path
  /skills                Skill guides with meta.entry_path (/skills/<name>/SKILL.md) and meta.has_references
  /skills/<name>[/sub]   Files inside a skill directory (e.g. /skills/microset/references)
  /evidence              Immutable host-recorded evidence handles (ev_<epoch>_N)
  /work                  Disposable scratchpad files
`) + "\n"

	case "check":
		return strings.TrimSpace(`
Deterministic verification checks:
- check.ok(cond, label="")
- check.equal(a, b, tol=0.0, label="")            # exact int64 comparison at tol=0
- check.row_count(ev_or_list, expected, label="") # refuses truncated/incomplete pages
- check.unique(ev_or_list, key="", label="")      # refuses truncated pages and missing keys
- check.complete(ev_or_page, label="")            # asserts complete==true / truncated==false
`) + "\n"
	}

	var b strings.Builder
	if t != "" {
		b.WriteString(fmt.Sprintf("Unknown help topic %q. Available topics: vfs, ops.query_rows, ops.prepare_changes, draft:file, draft:cli, draft:http, check.\n\n", topic))
	}
	b.WriteString("DXH Work VSH (Python 3 sandbox · json and math are pre-imported)\n\n")
	b.WriteString("VFS roots: /files, /tools, /skills[/<name>], /evidence, /work (search-first)\n")
	b.WriteString("  vfs.find(path='/files', query='...')      # search /files, /tools, /skills, or /skills/<name>[/references]\n")
	b.WriteString("  vfs.show(path, max_rows=20)               # compact text/TSV inspection for files, tools, skills, evidence\n")
	b.WriteString("  vfs.text(path) / vfs.read_many([...])     # plain str (safe to slice) / batch up to 10 paths\n")
	b.WriteString("  vfs.read(path) / vfs.json(path) / vfs.ls(path='/')\n\n")
	b.WriteString("Exact return helper:\n")
	b.WriteString("  emit(value)                               # return structured data with exact 64-bit ints\n\n")
	b.WriteString("Scratchpad (disposable per session):\n")
	b.WriteString("  work.ls() / work.read(path) / work.write('/work/...', text) / work.rm(path)\n\n")
	b.WriteString("Read-only Ops & Derived Evidence:\n")
	b.WriteString("  ops.cli(integration, args)                # read_only_subcommands only -> ev_<epoch>_N\n")
	b.WriteString("  ops.http(integration, endpoint, params)   # read-only endpoints (GET, or read_only search) -> ev_<epoch>_N\n")
	b.WriteString("  ops.parse_csv(source, delimiter=',')      # ev or /files/... -> derived ev\n")
	b.WriteString("  ops.parse_json(source)                    # ev or /files/... -> derived ev\n")
	b.WriteString("  ops.query_rows(ev_id, spec)               # see help('ops.query_rows')\n\n")
	b.WriteString("Verification & Staged Writes:\n")
	b.WriteString("  check.ok / check.equal / check.row_count / check.unique / check.complete (see help('check'))\n")
	b.WriteString("  ops.diff('/work/draft.json')\n")
	b.WriteString("  ops.prepare_changes([item, ...]) -> commit_changes(proposal_id, idempotency_key)\n")
	b.WriteString("  Deep-dive topics: help('vfs'), help('ops.query_rows'), help('ops.prepare_changes'), help('draft:file'), help('draft:cli'), help('draft:http'), help('check')\n\n")
	if cat := env.reg.SystemPromptVSHCatalog(); cat != "" {
		b.WriteString(cat)
	}
	return b.String()
}

func argStr(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func argInt(args map[string]any, key string) int {
	f, ok := asFloat(args[key])
	if !ok {
		return 0
	}
	return int(f)
}

func argBool(args map[string]any, key string) bool {
	if b, ok := args[key].(bool); ok {
		return b
	}
	return false
}

func argMap(args map[string]any, key string) map[string]any {
	if m, ok := args[key].(map[string]any); ok && m != nil {
		return m
	}
	return map[string]any{}
}

func argSlice(args map[string]any, key string) []any {
	if s, ok := args[key].([]any); ok {
		return s
	}
	return nil
}

func argStringSlice(args map[string]any, key string) []string {
	raw, ok := args[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if item == nil {
			continue
		}
		out = append(out, fmt.Sprint(item))
	}
	return out
}
