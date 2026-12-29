// VSH exec runner, read-only ops.* (cli, http, parse_csv, parse_json, query_rows,
// diff, prepare_changes), deterministic check.* assertions, and live registry help().

package work

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	montygo "github.com/fugue-labs/monty-go"

	"github.com/dexianta/dxh/internal/core"
)

type vshExecEnv struct {
	agent       *Agent
	reg         *Registry
	fs          *WorkspaceFS
	vshState    *vshSessionState
	sessionID   string
	permMode    core.PermissionMode
	hostCalls   int
	extCalls    int
	seq         int
	stdout      strings.Builder
	stdoutTrunc bool
	evidence    []vshEvidenceDescriptor
	checks      []vshCheckRecord
}

func (a *Agent) runVSHExec(ctx context.Context, wfs *WorkspaceFS, permMode core.PermissionMode, code string) (string, error) {
	execCtx, cancel := context.WithTimeout(ctx, vshMaxExecWallTime)
	defer cancel()

	a.mu.Lock()
	sid := a.sessionID
	vshSt := a.ensureVSHStateLocked()
	a.mu.Unlock()

	env := &vshExecEnv{
		agent:     a,
		reg:       a.reg,
		fs:        wfs,
		vshState:  vshSt,
		sessionID: sid,
		permMode:  permMode,
	}

	retVal, runErr := runMontyVSH(execCtx, code, env.dispatchCall, func(chunk string) {
		rem := vshMaxExecStdoutBytes - env.stdout.Len()
		if rem <= 0 {
			env.stdoutTrunc = true
			return
		}
		if len(chunk) > rem {
			env.stdout.WriteString(chunk[:rem])
			env.stdoutTrunc = true
		} else {
			env.stdout.WriteString(chunk)
		}
	})

	if errors.Is(ctx.Err(), context.Canceled) {
		return "", ctx.Err()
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
	if retVal != nil {
		payload["result"] = retVal
	}
	if runErr != nil {
		payload["error"] = runErr.Error()
	}
	return marshalBoundedVSHPayload(payload), nil
}

func marshalBoundedVSHPayload(payload map[string]any) string {
	b, err := json.Marshal(payload)
	if err == nil && len(b) <= vshMaxExecOutputBytes {
		return string(b)
	}
	// Trim result/stdout first while keeping ok, error, evidence handles, and checks intact.
	if s, ok := payload["stdout"].(string); ok && len(s) > 4096 {
		payload["stdout"] = s[:4096] + "\n…(truncated)"
	}
	if _, hasRes := payload["result"]; hasRes {
		rawRes, _ := json.Marshal(payload["result"])
		if len(rawRes) > 12<<10 {
			payload["result"] = map[string]any{
				"truncated": true,
				"note":      "exec return value exceeded output cap; inspect /evidence or return a compact summary",
			}
		}
	}
	b, err = json.Marshal(payload)
	if err != nil {
		return `{"ok":false,"error":"failed to encode exec output"}`
	}
	if len(b) > vshMaxExecOutputBytes {
		return string(b[:vshMaxExecOutputBytes]) + "…(truncated)"
	}
	return string(b)
}

func (env *vshExecEnv) nextCallID(prefix string) string {
	env.seq++
	return fmt.Sprintf("%s_%d", prefix, env.seq)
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

func (env *vshExecEnv) recordEvidence(entry vshEvidenceEntry) *vshEvidenceEntry {
	if len(entry.RawText) > vshMaxEvidenceStoredBytes {
		entry.RawText = entry.RawText[:vshMaxEvidenceStoredBytes]
		entry.Truncated = true
	}
	ev := env.vshState.addEvidence(entry)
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
	return ev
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
		n := min(len(e.Rows), vshMaxPreviewRows)
		m["shown_rows"] = n
		m["preview_rows"] = e.Rows[:n]
		if n < len(e.Rows) {
			m["truncated"] = true
		}
	} else if e.Data != nil {
		raw, _ := json.Marshal(e.Data)
		if len(raw) <= vshMaxPreviewTextBytes {
			m["data"] = e.Data
		} else {
			m["truncated"] = true
			m["preview_text"] = string(raw[:vshMaxPreviewTextBytes])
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
	switch call.Name {
	case "_vsh_vfs_ls":
		p := argStr(call.Args, "path")
		cur := argStr(call.Args, "cursor")
		lim := argInt(call.Args, "limit")
		return env.vfsList(p, cur, lim)

	case "_vsh_vfs_read":
		return env.vfsRead(argStr(call.Args, "path"), argInt(call.Args, "start_line"), argInt(call.Args, "end_line"))

	case "_vsh_vfs_find":
		return env.vfsFind(argStr(call.Args, "path"), argStr(call.Args, "query"), argStr(call.Args, "cursor"), argInt(call.Args, "limit"))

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
		return env.opReadCLI(ctx, argStr(call.Args, "integration"), argStringSlice(call.Args, "args"))

	case "_vsh_ops_http":
		return env.opReadHTTP(ctx, argStr(call.Args, "integration"), argStr(call.Args, "endpoint"), argMap(call.Args, "params"))

	case "_vsh_ops_parse_csv":
		return env.opParseCSV(argStr(call.Args, "source"), argStr(call.Args, "delimiter"))

	case "_vsh_ops_parse_json":
		return env.opParseJSON(argStr(call.Args, "source"))

	case "_vsh_ops_query_rows":
		return env.opQueryRows(argStr(call.Args, "evidence_id"), argMap(call.Args, "spec"))

	case "_vsh_ops_diff":
		return env.opDiff(argStr(call.Args, "path"))

	case "_vsh_ops_prepare_changes":
		return env.opPrepareChanges(argSlice(call.Args, "items"))

	case "_vsh_check":
		return env.opRecordCheck(argStr(call.Args, "kind"), argStr(call.Args, "label"), argBool(call.Args, "passed"), argStr(call.Args, "detail"))

	case "_vsh_check_rows":
		return env.opCheckRows(argStr(call.Args, "kind"), call.Args["target"], argInt(call.Args, "expected"), argStr(call.Args, "key"), argStr(call.Args, "label"))

	case "_vsh_help":
		if err := env.chargeHostCall(false); err != nil {
			return nil, err
		}
		return env.buildHelp(argStr(call.Args, "topic")), nil

	default:
		return nil, fmt.Errorf("unknown VSH operation %q", call.Name)
	}
}

// opReadCLI executes ONLY non-confirm allowlisted CLI subcommands inside exec.
// Any confirm-gated subcommand (or CLI call in PermAsk mode) is blocked inside exec
// and must be staged via ops.prepare_changes -> commit_changes.
func (env *vshExecEnv) opReadCLI(ctx context.Context, name string, args []string) (map[string]any, error) {
	if err := env.chargeHostCall(true); err != nil {
		return nil, err
	}
	ig, needConfirm, matchedSub, err := env.reg.CLIConfirmationCheck(name, args)
	if err != nil {
		return nil, err
	}
	if needConfirm {
		return nil, fmt.Errorf("ops.cli cannot execute confirm-gated action %q (%s %s) inside exec; stage it via ops.prepare_changes and call commit_changes", matchedSub, ig.Name, strings.Join(args, " "))
	}
	if env.permMode == core.PermAsk {
		return nil, fmt.Errorf("session is in Ask permission mode: external CLI call %s %s cannot run inside exec; stage it via ops.prepare_changes and call commit_changes for user approval", ig.Name, strings.Join(args, " "))
	}
	out, err := env.reg.RunCLI(ctx, ig.Name, args, env.fs.RootDir())
	if err != nil {
		return nil, err
	}
	callID := env.nextCallID("cli")
	trunc := strings.Contains(out, "…(output truncated at 32 KB")
	ev := env.recordEvidence(vshEvidenceEntry{
		CallID:    callID,
		Kind:      "cli",
		Source:    fmt.Sprintf("cli:%s %s", ig.Name, matchedSub),
		Summary:   fmt.Sprintf("%s %s (%d bytes)", ig.Name, strings.Join(args, " "), len(out)),
		Truncated: trunc,
		RawText:   out,
	})
	return env.evidenceHandleMap(ev), nil
}

// opReadHTTP executes ONLY read-only (GET, confirm=false) HTTP endpoints inside exec.
// Any confirm-gated or mutating (POST/PUT/PATCH/DELETE) request must go through prepare_changes -> commit_changes.
func (env *vshExecEnv) opReadHTTP(ctx context.Context, name, endpoint string, params map[string]any) (map[string]any, error) {
	if err := env.chargeHostCall(true); err != nil {
		return nil, err
	}
	ig, ep, needConfirm, err := env.reg.HTTPConfirmationCheck(name, endpoint)
	if err != nil {
		return nil, err
	}
	method := strings.ToUpper(strings.TrimSpace(ep.Method))
	if method == "" {
		method = "GET"
	}
	if needConfirm || method != "GET" {
		return nil, fmt.Errorf("ops.http only allows read-only GET endpoints inside exec (%s.%s is %s, confirm=%v); stage it via ops.prepare_changes and call commit_changes", ig.Name, ep.Name, method, needConfirm)
	}
	if env.permMode == core.PermAsk {
		return nil, fmt.Errorf("session is in Ask permission mode: external HTTP call %s.%s cannot run inside exec; stage it via ops.prepare_changes and call commit_changes for user approval", ig.Name, ep.Name)
	}
	out, err := env.reg.CallHTTP(ctx, ig.Name, ep.Name, params)
	if err != nil {
		return nil, err
	}
	callID := env.nextCallID("http")
	trunc := strings.Contains(out, "…(truncated at 64 KB")
	ev := env.recordEvidence(vshEvidenceEntry{
		CallID:    callID,
		Kind:      "http",
		Source:    fmt.Sprintf("http:%s.%s", ig.Name, ep.Name),
		Summary:   fmt.Sprintf("GET %s.%s (%d bytes)", ig.Name, ep.Name, len(out)),
		Truncated: trunc,
		RawText:   out,
	})
	return env.evidenceHandleMap(ev), nil
}

func (env *vshExecEnv) resolveTextSource(source string) (text string, parentIDs []string, label string, trunc bool, err error) {
	src := strings.TrimSpace(source)
	if src == "" {
		return "", nil, "", false, errors.New("source path or evidence_id is required")
	}
	if strings.HasPrefix(src, "ev_") {
		e, ok := env.vshState.getEvidence(src)
		if !ok {
			return "", nil, "", false, fmt.Errorf("evidence %q not found", src)
		}
		if e.RawText == "" && e.Data != nil {
			b, _ := json.Marshal(e.Data)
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
		id := strings.TrimSuffix(parts[1], ".json")
		return env.resolveTextSource(id)
	case "files":
		rel := strings.Join(parts[1:], "/")
		relSlash, raw, shaHex, fTrunc, err := env.fs.ReadFileRaw(rel)
		if err != nil {
			return "", nil, "", false, err
		}
		ev := env.recordEvidence(vshEvidenceEntry{
			CallID:    env.nextCallID("file_read"),
			Kind:      "file",
			Source:    "/files/" + relSlash,
			Summary:   fmt.Sprintf("Read /files/%s (%d bytes)", relSlash, len(raw)),
			SHA256:    shaHex,
			Truncated: fTrunc,
			RawText:   raw,
		})
		return raw, []string{ev.EvidenceID}, "/files/" + relSlash, fTrunc, nil
	case "work":
		norm, raw, err := env.vshState.work.read(clean)
		if err != nil {
			return "", nil, "", false, err
		}
		return raw, nil, norm, false, nil
	default:
		return "", nil, "", false, fmt.Errorf("source %q must be an evidence_id (ev_N), /files/..., or /work/...", source)
	}
}

func (env *vshExecEnv) opParseCSV(source, delimiter string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	raw, parents, label, srcTrunc, err := env.resolveTextSource(source)
	if err != nil {
		return nil, err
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
			ev := env.recordEvidence(vshEvidenceEntry{
				CallID:    env.nextCallID("parse_csv"),
				Kind:      "derived",
				Source:    "parse_csv:" + label,
				ParentIDs: parents,
				Summary:   fmt.Sprintf("Parsed empty CSV from %s", label),
				Truncated: srcTrunc,
				TotalRows: &zero,
			})
			return env.evidenceHandleMap(ev), nil
		}
		return nil, fmt.Errorf("parse CSV header: %w", err)
	}
	cols := make([]string, len(header))
	for i, h := range header {
		h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
		if h == "" {
			h = fmt.Sprintf("col_%d", i+1)
		}
		cols[i] = h
	}
	const maxCSVRows = 25000
	var rows []map[string]any
	rowTrunc := false
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse CSV row %d: %w", len(rows)+2, err)
		}
		if len(rows) >= maxCSVRows {
			rowTrunc = true
			break
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			val := ""
			if i < len(rec) {
				val = strings.TrimSpace(rec[i])
			}
			m[c] = parseCellScalar(val)
		}
		rows = append(rows, m)
	}
	total := len(rows)
	ev := env.recordEvidence(vshEvidenceEntry{
		CallID:    env.nextCallID("parse_csv"),
		Kind:      "derived",
		Source:    "parse_csv:" + label,
		ParentIDs: parents,
		Summary:   fmt.Sprintf("Parsed %d CSV rows (%d columns) from %s", total, len(cols), label),
		Truncated: srcTrunc || rowTrunc,
		TotalRows: &total,
		Columns:   cols,
		Rows:      rows,
	})
	return env.evidenceHandleMap(ev), nil
}

func parseCellScalar(s string) any {
	if s == "" {
		return ""
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		// Preserve leading-zero identifiers like "00123" as strings.
		if len(s) == 1 || s[0] != '0' {
			return float64(i)
		}
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f
	}
	return s
}

func (env *vshExecEnv) opParseJSON(source string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	raw, parents, label, srcTrunc, err := env.resolveTextSource(source)
	if err != nil {
		return nil, err
	}
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, fmt.Errorf("parse JSON from %s: %w", label, err)
	}
	entry := vshEvidenceEntry{
		CallID:    env.nextCallID("parse_json"),
		Kind:      "derived",
		Source:    "parse_json:" + label,
		ParentIDs: parents,
		Truncated: srcTrunc,
		Data:      parsed,
	}
	// If the JSON value is a list of objects, also expose it as queryable Rows!
	if arr, ok := parsed.([]any); ok {
		rows := make([]map[string]any, 0, len(arr))
		colSet := make(map[string]bool)
		allObjs := len(arr) > 0
		for _, item := range arr {
			obj, ok := item.(map[string]any)
			if !ok {
				allObjs = false
				break
			}
			rows = append(rows, obj)
			for k := range obj {
				colSet[k] = true
			}
		}
		if allObjs {
			cols := make([]string, 0, len(colSet))
			for k := range colSet {
				cols = append(cols, k)
			}
			sort.Strings(cols)
			total := len(rows)
			entry.Rows = rows
			entry.Columns = cols
			entry.TotalRows = &total
			entry.Summary = fmt.Sprintf("Parsed %d JSON records from %s", total, label)
		} else {
			n := len(arr)
			entry.TotalRows = &n
			entry.Summary = fmt.Sprintf("Parsed JSON array (%d items) from %s", n, label)
		}
	} else {
		entry.Summary = fmt.Sprintf("Parsed JSON value from %s", label)
	}
	ev := env.recordEvidence(entry)
	return env.evidenceHandleMap(ev), nil
}

// opQueryRows runs deterministic host-side filter, group_by, aggregate (count/sum/avg/min/max),
// sort_by, and limit over the FULL row set of an evidence table — never limited to the 200-row preview.
func (env *vshExecEnv) opQueryRows(evidenceID string, spec map[string]any) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	id := strings.TrimPrefix(strings.TrimSpace(evidenceID), "/evidence/")
	src, ok := env.vshState.getEvidence(id)
	if !ok {
		return nil, fmt.Errorf("evidence %q not found", evidenceID)
	}
	if len(src.Rows) == 0 && src.TotalRows == nil {
		return nil, fmt.Errorf("evidence %q is not tabular (call ops.parse_csv or ops.parse_json first)", id)
	}

	// 1. Optional filter (`where`: map[field]value or list of {field, op, value}).
	filtered := make([]map[string]any, 0, len(src.Rows))
	where := spec["where"]
	for _, row := range src.Rows {
		if matchesWhere(row, where) {
			filtered = append(filtered, row)
		}
	}

	// 2. Optional group_by + aggregates.
	groupBy := argStringSlice(spec, "group_by")
	aggs := parseAggSpecs(spec["aggregates"])
	var outRows []map[string]any
	var outCols []string

	if len(groupBy) > 0 || len(aggs) > 0 {
		type bucket struct {
			keyVals map[string]any
			rows    []map[string]any
		}
		buckets := make(map[string]*bucket)
		var order []string
		for _, row := range filtered {
			var kb strings.Builder
			kv := make(map[string]any, len(groupBy))
			for i, g := range groupBy {
				if i > 0 {
					kb.WriteByte('\x1f')
				}
				v := row[g]
				kv[g] = v
				kb.WriteString(fmt.Sprint(v))
			}
			k := kb.String()
			b := buckets[k]
			if b == nil {
				b = &bucket{keyVals: kv}
				buckets[k] = b
				order = append(order, k)
			}
			b.rows = append(b.rows, row)
		}
		if len(order) == 0 && len(groupBy) == 0 {
			// Global aggregate over 0 rows still yields 1 summary row.
			order = []string{""}
			buckets[""] = &bucket{keyVals: map[string]any{}}
		}
		outCols = append(outCols, groupBy...)
		for _, ag := range aggs {
			outCols = append(outCols, ag.as)
		}
		outRows = make([]map[string]any, 0, len(order))
		for _, k := range order {
			b := buckets[k]
			rec := make(map[string]any, len(outCols))
			for _, g := range groupBy {
				rec[g] = b.keyVals[g]
			}
			for _, ag := range aggs {
				rec[ag.as] = evalAgg(ag, b.rows)
			}
			outRows = append(outRows, rec)
		}
	} else {
		outRows = filtered
		outCols = append([]string(nil), src.Columns...)
	}

	// 3. Optional sort_by (string or {field, desc}).
	if sortField, desc := parseSortSpec(spec["sort_by"]); sortField != "" {
		sort.SliceStable(outRows, func(i, j int) bool {
			cmp := compareRowValues(outRows[i][sortField], outRows[j][sortField])
			if desc {
				return cmp > 0
			}
			return cmp < 0
		})
	}

	// 4. Optional limit.
	truncated := src.Truncated
	if lim := argInt(spec, "limit"); lim > 0 && lim < len(outRows) {
		outRows = outRows[:lim]
		truncated = true
	}

	total := len(outRows)
	ev := env.recordEvidence(vshEvidenceEntry{
		CallID:    env.nextCallID("query_rows"),
		Kind:      "derived",
		Source:    "query_rows:" + src.EvidenceID,
		ParentIDs: []string{src.EvidenceID},
		Summary:   fmt.Sprintf("Derived %d rows from %s", total, src.EvidenceID),
		Truncated: truncated,
		TotalRows: &total,
		Columns:   outCols,
		Rows:      outRows,
	})
	return env.evidenceHandleMap(ev), nil
}

type aggSpec struct {
	op    string // count | sum | avg | min | max
	field string
	as    string
}

func parseAggSpecs(raw any) []aggSpec {
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	var out []aggSpec
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		op := strings.ToLower(strings.TrimSpace(fmt.Sprint(m["op"])))
		field := strings.TrimSpace(argStr(m, "field"))
		as := strings.TrimSpace(argStr(m, "as"))
		if op == "" {
			continue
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
	return out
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
			cond, ok := item.(map[string]any)
			if !ok {
				continue
			}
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
		return true
	}
}

func parseSortSpec(raw any) (string, bool) {
	switch s := raw.(type) {
	case string:
		t := strings.TrimSpace(s)
		if strings.HasPrefix(t, "-") {
			return strings.TrimPrefix(t, "-"), true
		}
		return t, false
	case map[string]any:
		return strings.TrimSpace(argStr(s, "field")), argBool(s, "desc")
	default:
		return "", false
	}
}

func compareRowValues(a, b any) int {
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
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	default:
		return 0, false
	}
}

func (env *vshExecEnv) opRecordCheck(kind, label string, passed bool, detail string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	rec := vshCheckRecord{Kind: kind, Label: label, Passed: passed, Detail: detail}
	env.checks = append(env.checks, rec)
	return map[string]any{"kind": kind, "label": label, "passed": passed, "detail": detail}, nil
}

func (env *vshExecEnv) opCheckRows(kind string, target any, expected int, keyField, label string) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	// Resolve either an evidence ID string, an evidence handle dict, a list_page dict, or a plain list.
	var ev *vshEvidenceEntry
	var listItems []any
	var completeKnown, completeVal bool

	switch t := target.(type) {
	case string:
		id := strings.TrimPrefix(strings.TrimSpace(t), "/evidence/")
		if found, ok := env.vshState.getEvidence(id); ok {
			ev = found
		}
	case map[string]any:
		if id, ok := t["evidence_id"].(string); ok && id != "" {
			if found, ok := env.vshState.getEvidence(id); ok {
				ev = found
			}
		}
		if c, ok := t["complete"].(bool); ok {
			completeKnown, completeVal = true, c
		} else if tr, ok := t["truncated"].(bool); ok {
			completeKnown, completeVal = true, !tr
		}
	case []any:
		listItems = t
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
			passed = false
			detail = "target does not carry completeness metadata"
		}
	case "row_count":
		var actual int
		switch {
		case ev != nil && ev.TotalRows != nil:
			actual = *ev.TotalRows
		case ev != nil:
			actual = len(ev.Rows)
		default:
			actual = len(listItems)
		}
		passed = actual == expected
		detail = fmt.Sprintf("actual=%d expected=%d", actual, expected)
	case "unique":
		seen := make(map[string]bool)
		dups := 0
		checkKey := func(v any) {
			k := fmt.Sprint(v)
			if seen[k] {
				dups++
			}
			seen[k] = true
		}
		if ev != nil && len(ev.Rows) > 0 {
			for _, r := range ev.Rows {
				if keyField != "" {
					checkKey(r[keyField])
				} else {
					b, _ := json.Marshal(r)
					checkKey(string(b))
				}
			}
		} else {
			for _, item := range listItems {
				if keyField != "" {
					if m, ok := item.(map[string]any); ok {
						checkKey(m[keyField])
						continue
					}
				}
				checkKey(item)
			}
		}
		passed = dups == 0
		detail = fmt.Sprintf("unique=%d duplicates=%d", len(seen), dups)
	default:
		return nil, fmt.Errorf("unknown check kind %q", kind)
	}

	rec := vshCheckRecord{Kind: kind, Label: label, Passed: passed, Detail: detail}
	env.checks = append(env.checks, rec)
	return map[string]any{"kind": kind, "label": label, "passed": passed, "detail": detail}, nil
}

func (env *vshExecEnv) buildHelp(topic string) string {
	var b strings.Builder
	b.WriteString("DXH Work VSH (Python 3 sandbox)\n\n")
	b.WriteString("VFS roots:\n")
	b.WriteString("  vfs.ls(path='/', cursor='', limit=50)     # /files, /tools, /skills, /evidence, /work\n")
	b.WriteString("  vfs.read(path, start_line=0, end_line=0)  # reads file/tool/skill/evidence/work\n")
	b.WriteString("  vfs.find(path='/files', query='...')      # search workspace files, tools, or skills\n\n")
	b.WriteString("Scratchpad (disposable per session):\n")
	b.WriteString("  work.ls() / work.read(path) / work.write('/work/...', text) / work.rm(path)\n\n")
	b.WriteString("Read-only Ops & Derived Evidence:\n")
	b.WriteString("  ops.cli(integration, args)                # read-only allow_subcommands only -> ev_N\n")
	b.WriteString("  ops.http(integration, endpoint, params)   # read-only GET endpoints only -> ev_N\n")
	b.WriteString("  ops.parse_csv(source, delimiter=',')      # ev_N or /files/... -> derived ev_M\n")
	b.WriteString("  ops.parse_json(source)                    # ev_N or /files/... -> derived ev_M\n")
	b.WriteString("  ops.query_rows(ev_id, {where, group_by, aggregates, sort_by, limit}) -> ev_M\n\n")
	b.WriteString("Verification & Staged Writes:\n")
	b.WriteString("  check.ok(cond, label) / check.equal(a, b, label)\n")
	b.WriteString("  check.row_count(ev_or_list, n, label) / check.unique(ev_or_list, key, label) / check.complete(ev, label)\n")
	b.WriteString("  ops.diff('/work/draft.json')\n")
	b.WriteString("  ops.prepare_changes([item_or_work_path, ...]) -> {proposal_id, digest, needs_approval, items}\n")
	b.WriteString("    file write: {'kind':'file','operation':'write','path':'report.md','content':'...'}\n")
	b.WriteString("    file edit:  {'kind':'file','operation':'edit','path':'report.md','old_text':'...','new_text':'...','expected_sha256':'...'}\n")
	b.WriteString("    cli write:  {'kind':'cli','integration':'markfile','args':['create','Title','Body']}\n")
	b.WriteString("    http write: {'kind':'http','integration':'crm','endpoint':'update','params':{...}}\n")
	b.WriteString("  Then call top-level tool commit_changes(proposal_id, idempotency_key) outside exec.\n\n")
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
