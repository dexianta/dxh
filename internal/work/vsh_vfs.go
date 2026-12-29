// Virtual Filesystem router (/files, /tools, /skills, /evidence, /work) for DXH Work VSH.
// Every listing returns explicit cursor and completeness metadata, and every read routes
// through jailed WorkspaceFS, live Registry/SkillStore snapshots, or immutable /evidence.

package work

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
)

func (env *vshExecEnv) isAskMode() bool {
	if env.permMode == core.PermAsk {
		return true
	}
	return env.agent != nil && env.agent.currentPermMode() == core.PermAsk
}

func (env *vshExecEnv) toolCallableInExec(st IntegrationStatus, ig IntegrationConfig) bool {
	if env.isAskMode() || !st.Ready {
		return false
	}
	switch ig.Type {
	case "cli":
		needsConnect := st.AuthSupported && !st.Connected
		return !needsConnect && len(ig.ReadOnlySubcommands) > 0
	case "http":
		for _, ep := range ig.Endpoints {
			if !ep.mutates() {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func normalizeVFSPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "/", nil
	}
	if strings.ContainsRune(p, 0) || strings.Contains(p, "\\") {
		return "", errors.New("invalid VFS path")
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	clean := path.Clean(p)
	if strings.HasPrefix(clean, "/..") || clean == ".." {
		return "", errors.New("VFS path escapes root")
	}
	return clean, nil
}

func splitVFSPath(clean string) []string {
	trimmed := strings.Trim(clean, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func parseVSHCursor(cursor string) int {
	n, err := strconv.Atoi(strings.TrimSpace(cursor))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func clampVSHLimit(limit int) int {
	if limit <= 0 {
		return vshDefaultListLimit
	}
	if limit > vshMaxListLimit {
		return vshMaxListLimit
	}
	return limit
}

func paginateVSH(vfsPath string, all []vshListEntry, cursor string, limit int, underlyingTruncated bool) vshListPage {
	limit = clampVSHLimit(limit)
	offset := parseVSHCursor(cursor)
	if offset > len(all) {
		offset = len(all)
	}
	end := min(offset+limit, len(all))
	next := ""
	if end < len(all) {
		next = strconv.Itoa(end)
	}
	return vshListPage{
		Path:       vfsPath,
		Entries:    all[offset:end],
		NextCursor: next,
		TotalShown: end - offset,
		Complete:   end >= len(all) && !underlyingTruncated,
	}
}

func (env *vshExecEnv) vfsList(rawPath, cursor string, limit int) (vshListPage, error) {
	if err := env.chargeHostCall(false); err != nil {
		return vshListPage{}, err
	}
	clean, err := normalizeVFSPath(rawPath)
	if err != nil {
		return vshListPage{}, err
	}
	parts := splitVFSPath(clean)
	if len(parts) == 0 {
		entries := []vshListEntry{
			{Path: "/files", Kind: "dir", Name: "files", Description: "Jailed project workspace files"},
			{Path: "/tools", Kind: "dir", Name: "tools", Description: "Configured server integrations (CLI & HTTP)"},
			{Path: "/skills", Kind: "dir", Name: "skills", Description: "Server-wide SKILL.md guides and references"},
			{Path: "/evidence", Kind: "dir", Name: "evidence", Description: "Immutable host-recorded observations & derivations (ev_N)"},
			{Path: "/work", Kind: "dir", Name: "work", Description: "Disposable run-local scratchpad and staged drafts"},
		}
		return vshListPage{Path: "/", Entries: entries, TotalShown: len(entries), Complete: true}, nil
	}
	switch parts[0] {
	case "files":
		rel := strings.Join(parts[1:], "/")
		wsEntries, truncated, err := env.fs.ListEntries(rel, 2)
		if err != nil {
			return vshListPage{}, err
		}
		all := make([]vshListEntry, 0, len(wsEntries))
		for _, e := range wsEntries {
			kind := "file"
			if e.IsDir {
				kind = "dir"
			}
			all = append(all, vshListEntry{
				Path: "/files/" + e.Path,
				Kind: kind,
				Name: path.Base(e.Path),
				Meta: map[string]any{"size": e.Size},
			})
		}
		return paginateVSH(clean, all, cursor, limit, truncated), nil

	case "tools":
		if len(parts) > 1 {
			return vshListPage{}, fmt.Errorf("/tools/%s is a tool descriptor, not a directory; use vfs.read('/tools/%s')", parts[1], parts[1])
		}
		statuses := env.reg.Statuses()
		all := make([]vshListEntry, 0, len(statuses))
		for _, st := range statuses {
			all = append(all, env.toolListEntry(st))
		}
		return paginateVSH("/tools", all, cursor, limit, false), nil

	case "skills":
		if len(parts) >= 2 {
			skillName := parts[1]
			sub := strings.Join(parts[2:], "/")
			entries, truncated, err := env.reg.Skills().ListEntries(skillName, sub)
			if err != nil {
				return vshListPage{}, err
			}
			all := make([]vshListEntry, 0, len(entries))
			for _, e := range entries {
				kind := "file"
				if e.IsDir {
					kind = "dir"
				}
				all = append(all, vshListEntry{
					Path: "/skills/" + skillName + "/" + e.Path,
					Kind: kind,
					Name: path.Base(e.Path),
					Meta: map[string]any{"size": e.Size},
				})
			}
			return paginateVSH(clean, all, cursor, limit, truncated), nil
		}
		sums := env.reg.Skills().Summaries()
		all := make([]vshListEntry, 0, len(sums))
		for _, sk := range sums {
			mainFile := sk.MainFile
			if mainFile == "" {
				mainFile = "SKILL.md"
			}
			meta := map[string]any{
				"integration":    sk.Integration,
				"entry_path":     "/skills/" + sk.Name + "/" + mainFile,
				"has_references": sk.HasReferences,
			}
			if sk.HasReferences {
				meta["references_path"] = "/skills/" + sk.Name + "/references"
			}
			all = append(all, vshListEntry{
				Path:        "/skills/" + sk.Name,
				Kind:        "skill",
				ID:          sk.Name,
				Name:        sk.Name,
				Description: sk.Description,
				Meta:        meta,
			})
		}
		return paginateVSH("/skills", all, cursor, limit, false), nil

	case "evidence":
		if len(parts) > 1 {
			return vshListPage{}, fmt.Errorf("/evidence/%s is an evidence record, not a directory; use vfs.read('/evidence/%s')", parts[1], parts[1])
		}
		evs := env.vshState.listEvidence()
		all := make([]vshListEntry, 0, len(evs))
		for _, e := range evs {
			meta := map[string]any{
				"kind":       e.Kind,
				"source":     e.Source,
				"truncated":  e.Truncated,
				"parent_ids": e.ParentIDs,
				"sha256":     e.SHA256,
			}
			if e.TotalRows != nil {
				meta["total_rows"] = *e.TotalRows
			}
			if len(e.Columns) > 0 {
				meta["columns"] = e.Columns
			}
			all = append(all, vshListEntry{
				Path:        "/evidence/" + e.EvidenceID,
				Kind:        "evidence",
				ID:          e.EvidenceID,
				Name:        e.EvidenceID,
				Description: e.Summary,
				Meta:        meta,
			})
		}
		return paginateVSH("/evidence", all, cursor, limit, false), nil

	case "work":
		files := env.vshState.work.list()
		if len(parts) > 1 {
			prefix := clean + "/"
			var matched []vshListEntry
			for _, f := range files {
				p, _ := f["path"].(string)
				if p == clean {
					return vshListPage{}, fmt.Errorf("%s is a work file, not a directory; use work.read(%q)", clean, clean)
				}
				if strings.HasPrefix(p, prefix) {
					matched = append(matched, vshListEntry{Path: p, Kind: "work_file", Name: path.Base(p), Meta: f})
				}
			}
			return paginateVSH(clean, matched, cursor, limit, false), nil
		}
		all := make([]vshListEntry, 0, len(files))
		for _, f := range files {
			p, _ := f["path"].(string)
			all = append(all, vshListEntry{Path: p, Kind: "work_file", Name: path.Base(p), Meta: f})
		}
		return paginateVSH("/work", all, cursor, limit, false), nil

	default:
		return vshListPage{}, fmt.Errorf("unknown VFS root %q (use /files, /tools, /skills, /evidence, or /work)", clean)
	}
}

func (env *vshExecEnv) vfsRead(rawPath string, startLine, endLine int) (map[string]any, error) {
	if err := env.chargeHostCall(false); err != nil {
		return nil, err
	}
	clean, err := normalizeVFSPath(rawPath)
	if err != nil {
		return nil, err
	}
	parts := splitVFSPath(clean)
	if len(parts) < 2 {
		return nil, fmt.Errorf("vfs.read requires a path under /files, /tools, /skills, /evidence, or /work (got %q)", clean)
	}
	switch parts[0] {
	case "files":
		rel := strings.Join(parts[1:], "/")
		relSlash, fullText, shaHex, fileTrunc, err := env.fs.ReadFileRaw(rel)
		if err != nil {
			return nil, err
		}
		callID := env.nextCallID("file_read")
		ev, err := env.recordEvidence(vshEvidenceEntry{
			CallID:    callID,
			Kind:      "file",
			Source:    "/files/" + relSlash,
			Summary:   fmt.Sprintf("Read /files/%s (%d bytes)", relSlash, len(fullText)),
			SHA256:    shaHex,
			Truncated: fileTrunc,
			RawText:   fullText,
		})
		if err != nil {
			return nil, err
		}
		preview, previewTrunc := sliceLinesPreview(fullText, startLine, endLine, vshMaxPreviewTextBytes)
		totalLines := countTextLines(fullText)
		return map[string]any{
			"path":        "/files/" + relSlash,
			"evidence_id": ev.EvidenceID,
			"call_id":     callID,
			"sha256":      shaHex,
			"bytes":       len(fullText),
			"total_lines": totalLines,
			"truncated":   fileTrunc || previewTrunc,
			"content":     preview,
		}, nil

	case "tools":
		name := strings.ToLower(strings.TrimSpace(parts[1]))
		snap := env.reg.cat.Load()
		if snap == nil {
			return nil, fmt.Errorf("unknown tool %q", name)
		}
		ig, ok := snap.byName[name]
		if !ok {
			return nil, fmt.Errorf("unknown tool %q", name)
		}
		var st IntegrationStatus
		for _, s := range env.reg.Statuses() {
			if s.Name == ig.Name {
				st = s
				break
			}
		}
		needsConnect := st.Ready && st.AuthSupported && !st.Connected
		info := map[string]any{
			"path":           "/tools/" + ig.Name,
			"name":           ig.Name,
			"label":          ig.Label,
			"description":    ig.Description,
			"type":           ig.Type,
			"ready":          st.Ready,
			"status_note":    st.StatusNote,
			"auth_supported": st.AuthSupported,
			"connected":      st.Connected,
			"needs_connect":  needsConnect,
			"has_skill":      st.HasSkill,
		}
		if st.HasSkill {
			info["skill_path"] = "/skills/" + ig.Name + "/SKILL.md"
		}
		if ig.Type == "cli" {
			info["read_only_subcommands"] = ig.ReadOnlySubcommands
			info["allow_subcommands"] = ig.AllowSubcommands
			info["confirm_subcommands"] = ig.ConfirmSubcommands
			info["callable_in_exec"] = env.toolCallableInExec(st, ig)
		}
		if ig.Type == "http" {
			eps := make([]map[string]any, 0, len(ig.Endpoints))
			for _, ep := range ig.Endpoints {
				isConfirm := ep.mutates() || env.isAskMode()
				eps = append(eps, map[string]any{
					"name":        ep.Name,
					"method":      ep.methodName(),
					"path":        ep.Path,
					"description": ep.Description,
					"confirm":     isConfirm,
					"params":      ep.Params,
				})
			}
			info["endpoints"] = eps
			info["callable_in_exec"] = env.toolCallableInExec(st, ig)
		}
		return info, nil

	case "skills":
		name := parts[1]
		relFile := strings.Join(parts[2:], "/")
		body, err := env.reg.Skills().Read(name, relFile)
		if err != nil {
			return nil, err
		}
		preview, trunc := truncateTextPreview(body, vshMaxPreviewTextBytes)
		return map[string]any{
			"path":      clean,
			"skill":     name,
			"file":      relFile,
			"truncated": trunc,
			"content":   preview,
		}, nil

	case "evidence":
		e, err := env.lookupEvidence(parts[1])
		if err != nil {
			return nil, err
		}
		m := env.evidenceHandleMap(e)
		// Bind loaded evidence to a fresh execution-namespaced citation ID while preserving
		// original_call_id so cross-turn evidence reads never collide with earlier run call IDs.
		freshCID := env.nextCallID("load_ev")
		m["original_call_id"] = e.CallID
		m["call_id"] = freshCID
		m["loaded_call_id"] = freshCID
		return m, nil

	case "work":
		norm, content, err := env.vshState.work.read(clean)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"path":    norm,
			"bytes":   len(content),
			"content": content,
		}, nil

	default:
		return nil, fmt.Errorf("unknown VFS path %q", clean)
	}
}

func (env *vshExecEnv) vfsFind(ctx context.Context, rawPath, query, cursor string, limit int) (vshListPage, error) {
	if err := env.chargeHostCall(false); err != nil {
		return vshListPage{}, err
	}
	if err := ctx.Err(); err != nil {
		return vshListPage{}, err
	}
	clean, err := normalizeVFSPath(rawPath)
	if err != nil {
		return vshListPage{}, err
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return vshListPage{}, errors.New("vfs.find requires a non-empty query")
	}
	parts := splitVFSPath(clean)
	if len(parts) == 0 || parts[0] == "files" {
		sub := ""
		if len(parts) > 1 {
			sub = strings.Join(parts[1:], "/")
		}
		raw, err := env.fs.SearchFilesContext(ctx, q, sub)
		if err != nil {
			return vshListPage{}, err
		}
		if strings.HasPrefix(raw, "No matches for ") {
			return vshListPage{Path: clean, Entries: []vshListEntry{}, TotalShown: 0, Complete: true}, nil
		}
		lines := strings.Split(raw, "\n")
		capped := false
		var all []vshListEntry
		for _, ln := range lines {
			if strings.HasPrefix(ln, "…(capped") {
				capped = true
				continue
			}
			// Format from SearchFiles: "rel/path:line: snippet"
			filePart, rest, ok := strings.Cut(ln, ":")
			if !ok {
				continue
			}
			linePart, snippet, ok2 := strings.Cut(rest, ":")
			if !ok2 {
				continue
			}
			lineNum, _ := strconv.Atoi(strings.TrimSpace(linePart))
			all = append(all, vshListEntry{
				Path:        "/files/" + filePart,
				Kind:        "match",
				Name:        path.Base(filePart),
				Description: strings.TrimSpace(snippet),
				Meta:        map[string]any{"line": lineNum},
			})
		}
		return paginateVSH(clean, all, cursor, limit, capped), nil
	}
	if parts[0] == "tools" {
		if len(parts) > 1 {
			return vshListPage{}, fmt.Errorf("vfs.find does not search inside /tools/%s; use vfs.show('/tools/%s') or vfs.read('/tools/%s')", parts[1], parts[1], parts[1])
		}
		needle := strings.ToLower(q)
		var all []vshListEntry
		for _, st := range env.reg.Statuses() {
			hay := strings.ToLower(st.Name + " " + st.Label + " " + st.Description + " " + strings.Join(st.Subcommands, " "))
			if strings.Contains(hay, needle) {
				all = append(all, env.toolListEntry(st))
			}
		}
		return paginateVSH("/tools", all, cursor, limit, false), nil
	}
	if parts[0] == "skills" {
		needle := strings.ToLower(q)
		var all []vshListEntry
		if len(parts) == 1 {
			for _, sk := range env.reg.Skills().Summaries() {
				if strings.Contains(strings.ToLower(sk.Name+" "+sk.Description), needle) {
					mainFile := sk.MainFile
					if mainFile == "" {
						mainFile = "SKILL.md"
					}
					all = append(all, vshListEntry{
						Path:        "/skills/" + sk.Name,
						Kind:        "skill",
						ID:          sk.Name,
						Name:        sk.Name,
						Description: sk.Description,
						Meta: map[string]any{
							"integration":    sk.Integration,
							"entry_path":     "/skills/" + sk.Name + "/" + mainFile,
							"has_references": sk.HasReferences,
						},
					})
				}
			}
		}
		skillName := ""
		sub := ""
		if len(parts) >= 2 {
			skillName = parts[1]
			sub = strings.Join(parts[2:], "/")
		}
		matches, capped, err := env.reg.Skills().SearchContext(ctx, skillName, sub, q, 80)
		if err != nil {
			return vshListPage{}, err
		}
		for _, m := range matches {
			all = append(all, vshListEntry{
				Path:        "/skills/" + m.Skill + "/" + m.Path,
				Kind:        "match",
				Name:        path.Base(m.Path),
				Description: m.Snippet,
				Meta:        map[string]any{"skill": m.Skill, "line": m.Line},
			})
		}
		return paginateVSH(clean, all, cursor, limit, capped), nil
	}
	return vshListPage{}, fmt.Errorf("vfs.find supports /files, /tools, or /skills (got %q)", clean)
}

func (env *vshExecEnv) toolListEntry(st IntegrationStatus) vshListEntry {
	needsConnect := st.Ready && st.AuthSupported && !st.Connected
	meta := map[string]any{
		"type":           st.Type,
		"ready":          st.Ready,
		"status_note":    st.StatusNote,
		"auth_supported": st.AuthSupported,
		"connected":      st.Connected,
		"needs_connect":  needsConnect,
		"has_skill":      st.HasSkill,
	}
	if st.HasSkill {
		meta["skill_path"] = "/skills/" + st.Name + "/SKILL.md"
	}
	callableInExec := false
	if snap := env.reg.cat.Load(); snap != nil {
		if ig, ok := snap.byName[st.Name]; ok {
			switch ig.Type {
			case "cli":
				meta["read_only_subcommands"] = ig.ReadOnlySubcommands
				meta["confirm_subcommands"] = ig.ConfirmSubcommands
			case "http":
				var roEps, confirmEps []string
				for _, ep := range ig.Endpoints {
					if !ep.mutates() {
						roEps = append(roEps, ep.Name)
					} else {
						confirmEps = append(confirmEps, ep.Name)
					}
				}
				meta["read_only_endpoints"] = roEps
				meta["confirm_endpoints"] = confirmEps
			}
			callableInExec = env.toolCallableInExec(st, ig)
		}
	}
	meta["callable_in_exec"] = callableInExec
	return vshListEntry{
		Path:        "/tools/" + st.Name,
		Kind:        "tool",
		ID:          st.Name,
		Name:        st.Label,
		Description: st.Description,
		Meta:        meta,
	}
}

// vfsShow renders a compact human/model-readable inspection view of any VFS resource (always str):
// compact Markdown for tools & skills, bounded line slices for files/work, and numbered TSV
// (falling back to compact JSONL on tabs/newlines/nested values/ambiguous "null") for tables.
func (env *vshExecEnv) vfsShow(rawPath string, startLine, endLine, maxRows int) (string, error) {
	if err := env.chargeHostCall(false); err != nil {
		return "", err
	}
	return env.renderVFSShowUncharged(rawPath, startLine, endLine, maxRows, vshMaxShowBytes)
}

func appendTruncatedWithinBudget(body, suffix string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(body)+len(suffix) <= maxBytes {
		return body + suffix
	}
	if len(suffix) >= maxBytes {
		out, _ := truncateTextPreview(body, maxBytes)
		return out
	}
	cut, _ := truncateTextPreview(body, maxBytes-len(suffix))
	return cut + suffix
}

func (env *vshExecEnv) renderVFSShowUncharged(rawPath string, startLine, endLine, maxRows, maxBytes int) (string, error) {
	out, _, err := env.renderVFSShowWithTrunc(rawPath, startLine, endLine, maxRows, maxBytes)
	return out, err
}

func (env *vshExecEnv) renderVFSShowWithTrunc(rawPath string, startLine, endLine, maxRows, maxBytes int) (string, bool, error) {
	if maxBytes <= 0 || maxBytes > vshMaxShowBytes {
		maxBytes = vshMaxShowBytes
	}
	if maxRows <= 0 {
		maxRows = 20
	}
	if maxRows > 50 {
		maxRows = 50
	}
	clean, err := normalizeVFSPath(rawPath)
	if err != nil {
		return "", false, err
	}
	parts := splitVFSPath(clean)
	if len(parts) < 2 {
		return "", false, fmt.Errorf("vfs.show expects a resource path (e.g. /files/..., /tools/<name>, /skills/<name>/SKILL.md, /evidence/<id>, /work/...); use vfs.ls(%q) for directories", clean)
	}
	switch parts[0] {
	case "files":
		rel := strings.Join(parts[1:], "/")
		_, fullText, _, fileTrunc, err := env.fs.ReadFileRaw(rel)
		if err != nil {
			return "", false, err
		}
		totalLines := countTextLines(fullText)
		hdr := fmt.Sprintf("# %s (%d lines)\n", clean, totalLines)
		if startLine > 0 || endLine > 0 {
			effStart := max(1, startLine)
			effEnd := endLine
			if effEnd <= 0 || effEnd > totalLines {
				effEnd = totalLines
			}
			hdr = fmt.Sprintf("# %s (lines %d..%d of %d)\n", clean, effStart, effEnd, totalLines)
		}
		suffix := "\n…(truncated; pass start_line/end_line or use vfs.text)"
		bodyCap := max(0, maxBytes-len(hdr))
		body, prevTrunc := sliceLinesPreview(fullText, startLine, endLine, bodyCap)
		trunc := fileTrunc || prevTrunc
		out := hdr + body
		if trunc {
			out = appendTruncatedWithinBudget(out, suffix, maxBytes)
		}
		if len(out) > maxBytes {
			out, _ = truncateTextPreview(out, maxBytes)
			trunc = true
		}
		return out, trunc, nil

	case "tools":
		name := strings.ToLower(strings.TrimSpace(parts[1]))
		snap := env.reg.cat.Load()
		if snap == nil {
			return "", false, fmt.Errorf("unknown tool %q", name)
		}
		ig, ok := snap.byName[name]
		if !ok {
			return "", false, fmt.Errorf("unknown tool %q", name)
		}
		var st IntegrationStatus
		for _, s := range env.reg.Statuses() {
			if s.Name == ig.Name {
				st = s
				break
			}
		}
		needsConnect := st.Ready && st.AuthSupported && !st.Connected
		askMode := env.isAskMode()
		callable := env.toolCallableInExec(st, ig)
		var b strings.Builder
		fmt.Fprintf(&b, "# Tool: %s (/tools/%s · type=%s)\n", ig.Label, ig.Name, ig.Type)
		if ig.Description != "" {
			fmt.Fprintf(&b, "%s\n", ig.Description)
		}
		statusStr := "ready"
		if !st.Ready {
			statusStr = "unavailable (" + st.StatusNote + ")"
		} else if needsConnect {
			statusStr = "needs user Connect in Skills"
		} else if st.AuthSupported && st.Connected {
			statusStr = "connected (" + st.Account + ")"
		}
		fmt.Fprintf(&b, "Status: %s\n", statusStr)
		if st.HasSkill {
			fmt.Fprintf(&b, "Skill: /skills/%s/SKILL.md\n", ig.Name)
		}
		if askMode {
			fmt.Fprintf(&b, "Callable in exec: false (Ask permission mode — stage via ops.prepare_changes)\n")
		} else {
			fmt.Fprintf(&b, "Callable in exec: %v\n", callable)
		}
		switch ig.Type {
		case "cli":
			if len(ig.ReadOnlySubcommands) > 0 {
				label := "Read-only (ops.cli)"
				if askMode {
					label = "Read-only (stage via ops.prepare_changes in Ask mode)"
				}
				fmt.Fprintf(&b, "%s: %s\n", label, strings.Join(ig.ReadOnlySubcommands, ", "))
			}
			if len(ig.ConfirmSubcommands) > 0 {
				fmt.Fprintf(&b, "Approval-gated (ops.prepare_changes): %s\n", strings.Join(ig.ConfirmSubcommands, ", "))
			}
		case "http":
			b.WriteString("Endpoints:\n")
			for _, ep := range ig.Endpoints {
				mode := "ops.http"
				if ep.mutates() || askMode {
					mode = "ops.prepare_changes"
				}
				var pNames []string
				for _, p := range ep.Params {
					tag := p.Name
					if p.Required {
						tag += "*"
					}
					pNames = append(pNames, tag)
				}
				fmt.Fprintf(&b, "- %s [%s %s · %s] params(%s)", ep.Name, ep.methodName(), ep.Path, mode, strings.Join(pNames, ", "))
				if ep.Description != "" {
					fmt.Fprintf(&b, ": %s", ep.Description)
				}
				b.WriteByte('\n')
			}
		}
		raw := b.String()
		if len(raw) <= maxBytes {
			return raw, false, nil
		}
		return appendTruncatedWithinBudget(raw, "\n…(truncated)", maxBytes), true, nil

	case "skills":
		name := parts[1]
		relFile := strings.Join(parts[2:], "/")
		body, err := env.reg.Skills().Read(name, relFile)
		if err != nil {
			return "", false, err
		}
		skillTrunc := strings.HasSuffix(body, "\n…(truncated)")
		out, sliceTrunc := sliceLinesPreview(body, startLine, endLine, maxBytes)
		trunc := skillTrunc || sliceTrunc
		if trunc {
			out = appendTruncatedWithinBudget(out, "\n…(truncated; pass start_line/end_line or use vfs.find)", maxBytes)
		}
		return out, trunc, nil

	case "work":
		_, content, err := env.vshState.work.read(clean)
		if err != nil {
			return "", false, err
		}
		out, trunc := sliceLinesPreview(content, startLine, endLine, maxBytes)
		if trunc {
			out = appendTruncatedWithinBudget(out, "\n…(truncated)", maxBytes)
		}
		return out, trunc, nil

	case "evidence":
		e, err := env.lookupEvidence(parts[1])
		if err != nil {
			return "", false, err
		}
		loadedCID := env.nextCallID("show_ev")
		rendered := formatEvidenceCompact(e, loadedCID, maxRows, maxBytes)
		trunc := e.Truncated || strings.Contains(rendered, "…(truncated") || strings.Contains(rendered, "more rows")
		return rendered, trunc, nil

	default:
		return "", false, fmt.Errorf("unknown VFS path %q", clean)
	}
}

// vfsText ALWAYS returns a plain string so Python callers can safely slice vfs.text(...)[:N]
// without risking TypeError on structured dicts.
func (env *vshExecEnv) vfsText(rawPath string, startLine, endLine int) (string, error) {
	if err := env.chargeHostCall(false); err != nil {
		return "", err
	}
	txt, _, err := env.readVFSTextUncharged(rawPath, startLine, endLine, vshMaxPreviewTextBytes)
	return txt, err
}

func (env *vshExecEnv) readVFSTextUncharged(rawPath string, startLine, endLine, maxBytes int) (string, bool, error) {
	if maxBytes <= 0 || maxBytes > vshMaxPreviewTextBytes {
		maxBytes = vshMaxPreviewTextBytes
	}
	clean, err := normalizeVFSPath(rawPath)
	if err != nil {
		return "", false, err
	}
	parts := splitVFSPath(clean)
	if len(parts) < 2 {
		return "", false, fmt.Errorf("vfs.text expects a resource path (got %q)", clean)
	}
	switch parts[0] {
	case "files":
		rel := strings.Join(parts[1:], "/")
		_, fullText, _, fileTrunc, err := env.fs.ReadFileRaw(rel)
		if err != nil {
			return "", false, err
		}
		out, sliceTrunc := sliceLinesPreview(fullText, startLine, endLine, maxBytes)
		return out, fileTrunc || sliceTrunc, nil
	case "skills":
		name := parts[1]
		relFile := strings.Join(parts[2:], "/")
		body, err := env.reg.Skills().Read(name, relFile)
		if err != nil {
			return "", false, err
		}
		skillTrunc := strings.HasSuffix(body, "\n…(truncated)")
		out, sliceTrunc := sliceLinesPreview(body, startLine, endLine, maxBytes)
		return out, skillTrunc || sliceTrunc, nil
	case "work":
		_, content, err := env.vshState.work.read(clean)
		if err != nil {
			return "", false, err
		}
		out, sliceTrunc := sliceLinesPreview(content, startLine, endLine, maxBytes)
		return out, sliceTrunc, nil
	case "tools":
		return env.renderVFSShowWithTrunc(clean, startLine, endLine, 20, min(maxBytes, vshMaxShowBytes))
	case "evidence":
		e, err := env.lookupEvidence(parts[1])
		if err != nil {
			return "", false, err
		}
		if e.RawText != "" {
			out, sliceTrunc := sliceLinesPreview(e.RawText, startLine, endLine, maxBytes)
			return out, e.Truncated || sliceTrunc, nil
		}
		var src any = e.Data
		if e.Rows != nil {
			src = e.Rows
		}
		b, _ := json.Marshal(src)
		out, sliceTrunc := truncateTextPreview(string(b), maxBytes)
		return out, e.Truncated || sliceTrunc, nil
	default:
		return "", false, fmt.Errorf("unknown VFS path %q", clean)
	}
}

// vfsReadMany reads up to vshMaxReadManyPaths resources in one suspension while charging
// every path against host-call budgets, emitting explicit per-entry truncated metadata, and
// strictly bounding the entire serialized response within vshMaxPreviewTextBytes (32 KiB).
func (env *vshExecEnv) vfsReadMany(ctx context.Context, paths []string) ([]map[string]any, error) {
	if len(paths) == 0 {
		return nil, errors.New("vfs.read_many requires at least one path")
	}
	if len(paths) > vshMaxReadManyPaths {
		return nil, fmt.Errorf("vfs.read_many supports at most %d paths per call (got %d)", vshMaxReadManyPaths, len(paths))
	}
	out := make([]map[string]any, 0, len(paths))
	remaining := vshMaxPreviewTextBytes - 2 // outer '[' and ']'
	for i, rawP := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := env.chargeHostCall(false); err != nil {
			return nil, err
		}
		left := len(paths) - i
		share := remaining / left
		dispPath := rawP
		if len(dispPath) > 256 {
			prev, _ := truncateTextPreview(dispPath, 256)
			dispPath = strings.Clone(prev) + "…"
		}
		skeleton := map[string]any{
			"path":      dispPath,
			"ok":        true,
			"truncated": false,
			"content":   "",
		}
		skelJSON, _ := json.Marshal(skeleton)
		envBytes := len(skelJSON) + 1 // +1 for JSON comma separator
		if share <= envBytes+32 || remaining <= envBytes+32 {
			errEntry := map[string]any{
				"path":      dispPath,
				"ok":        false,
				"truncated": true,
				"error":     "aggregate read_many byte budget reached",
			}
			eb, merr := json.Marshal(errEntry)
			if merr == nil && len(eb)+1 <= remaining {
				remaining -= len(eb) + 1
				out = append(out, errEntry)
			}
			continue
		}
		contentBudget := share - envBytes
		txt, trunc, err := env.readVFSTextUncharged(rawP, 0, 0, contentBudget)
		if err != nil {
			errMsg := sanitizeSingleLine(err.Error(), min(240, max(32, share-envBytes)))
			errEntry := map[string]any{
				"path":  dispPath,
				"ok":    false,
				"error": errMsg,
			}
			if eb, merr := json.Marshal(errEntry); merr == nil {
				for len(eb)+1 > min(share, remaining) && len(errMsg) > 16 {
					errMsg, _ = truncateTextPreview(errMsg, len(errMsg)/2)
					errEntry["error"] = errMsg
					eb, merr = json.Marshal(errEntry)
					if merr != nil {
						break
					}
				}
				if merr == nil && len(eb)+1 <= remaining {
					remaining -= len(eb) + 1
					out = append(out, errEntry)
				}
			}
			continue
		}
		entry := map[string]any{
			"path":      dispPath,
			"ok":        true,
			"truncated": trunc,
			"content":   txt,
		}
		eb, merr := json.Marshal(entry)
		maxEntryBytes := min(share, remaining)
		if merr == nil && len(eb)+1 > maxEntryBytes {
			// Shrink content proportionally to account for JSON escaping expansion (\n, \", <, unicode).
			availContent := max(0, maxEntryBytes-envBytes)
			actualContent := max(1, len(eb)-envBytes)
			nextCap := (len(txt) * availContent) / actualContent
			if nextCap >= len(txt) {
				nextCap = max(0, len(txt)-((len(eb)+1)-maxEntryBytes)-16)
			}
			for attempt := 0; attempt < 6 && len(eb)+1 > maxEntryBytes; attempt++ {
				txt, _ = truncateTextPreview(txt, nextCap)
				trunc = true
				entry["content"] = txt
				entry["truncated"] = true
				eb, merr = json.Marshal(entry)
				if merr != nil || nextCap == 0 {
					break
				}
				nextCap /= 2
			}
		}
		if merr == nil && len(eb)+1 <= remaining {
			remaining -= len(eb) + 1
			out = append(out, entry)
		}
	}
	return out, nil
}

func sanitizeSingleLine(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	cleaned := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	prev, trunc := truncateTextPreview(cleaned, maxBytes)
	if !trunc {
		return strings.Clone(prev)
	}
	if maxBytes <= 3 {
		return strings.Clone(prev)
	}
	cut, _ := truncateTextPreview(cleaned, maxBytes-3)
	return strings.Clone(cut) + "…"
}

// formatEvidenceCompact renders a compact, unambiguous view of an evidence entry guaranteed
// never to exceed maxBytes. Tabular data renders as numbered TSV only when both column names
// and cell values are flat and TSV-safe; otherwise it falls back to compact JSONL per row.
func formatEvidenceCompact(e *vshEvidenceEntry, loadedCallID string, maxRows, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = vshMaxShowBytes
	}
	if maxRows <= 0 {
		maxRows = 20
	}
	summary := sanitizeSingleLine(e.Summary, min(160, max(24, maxBytes/4)))
	var hdr strings.Builder
	fmt.Fprintf(&hdr, "# %s (%s)", e.EvidenceID, summary)
	if loadedCallID != "" && loadedCallID != e.CallID {
		fmt.Fprintf(&hdr, " [call=%s, original=%s]", loadedCallID, e.CallID)
	}
	hdr.WriteByte('\n')
	if hdr.Len() >= maxBytes {
		out, _ := truncateTextPreview(hdr.String(), maxBytes)
		return out
	}

	var b strings.Builder
	b.WriteString(hdr.String())

	if e.Rows != nil {
		total := len(e.Rows)
		if e.TotalRows != nil {
			total = *e.TotalRows
		}
		cols := e.Columns
		// Render bounded, sanitized column metadata line before checking budget.
		var metaLine strings.Builder
		fmt.Fprintf(&metaLine, "rows=%d", total)
		if len(cols) > 0 {
			colCap := max(48, (maxBytes-b.Len())/4)
			metaLine.WriteString(" cols=")
			shownCols := 0
			for i, c := range cols {
				sc := sanitizeSingleLine(c, 48)
				sep := ""
				if i > 0 {
					sep = ", "
				}
				if i > 0 && metaLine.Len()+len(sep)+len(sc)+16 > colCap {
					fmt.Fprintf(&metaLine, "…(+%d cols)", len(cols)-shownCols)
					break
				}
				metaLine.WriteString(sep)
				metaLine.WriteString(sc)
				shownCols++
			}
		}
		metaLine.WriteByte('\n')
		if b.Len()+metaLine.Len() <= maxBytes {
			b.WriteString(metaLine.String())
		}

		n := min(len(e.Rows), maxRows)
		useTSV := len(cols) > 0 && canRenderTSV(e.Rows[:n], cols)
		if useTSV {
			tsvHdr := "#\t" + strings.Join(cols, "\t") + "\n"
			if b.Len()+len(tsvHdr) > maxBytes {
				useTSV = false
			} else {
				b.WriteString(tsvHdr)
			}
		}

		shownRows := 0
		truncatedRows := false
		if useTSV {
			for i := 0; i < n; i++ {
				row := e.Rows[i]
				var line strings.Builder
				line.WriteString(strconv.Itoa(i + 1))
				for _, c := range cols {
					line.WriteByte('\t')
					v, exists := row[c]
					if !exists || v == nil {
						line.WriteString("null")
					} else {
						line.WriteString(fmt.Sprint(v))
					}
				}
				line.WriteByte('\n')
				truncNote := fmt.Sprintf("…(truncated; %d/%d rows)\n", i, total)
				reserve := 0
				if i+1 < total {
					reserve = len(truncNote)
				}
				if b.Len()+line.Len()+reserve > maxBytes {
					if b.Len()+len(truncNote) <= maxBytes {
						b.WriteString(truncNote)
					}
					truncatedRows = true
					break
				}
				b.WriteString(line.String())
				shownRows++
			}
		} else {
			for i := 0; i < n; i++ {
				rb, _ := json.Marshal(e.Rows[i])
				line := fmt.Sprintf("%d: %s\n", i+1, string(rb))
				truncNote := fmt.Sprintf("…(truncated; %d/%d rows)\n", i, total)
				reserve := 0
				if i+1 < total {
					reserve = len(truncNote)
				}
				if b.Len()+len(line)+reserve > maxBytes {
					if i == 0 && maxBytes-b.Len() > 24 {
						rem := maxBytes - b.Len()
						partial := appendTruncatedWithinBudget(line, "…\n", rem)
						b.WriteString(partial)
					} else if b.Len()+len(truncNote) <= maxBytes {
						b.WriteString(truncNote)
					}
					truncatedRows = true
					break
				}
				b.WriteString(line)
				shownRows++
			}
		}
		if !truncatedRows && shownRows < total {
			longFooter := fmt.Sprintf("…(%d more rows; use ops.query_rows(%q, ...) to filter/aggregate)\n", total-shownRows, e.EvidenceID)
			shortFooter := fmt.Sprintf("…(+%d rows)\n", total-shownRows)
			if b.Len()+len(longFooter) <= maxBytes {
				b.WriteString(longFooter)
			} else if b.Len()+len(shortFooter) <= maxBytes {
				b.WriteString(shortFooter)
			}
		}
		res := b.String()
		if len(res) > maxBytes {
			res, _ = truncateTextPreview(res, maxBytes)
		}
		return res
	}

	rem := maxBytes - b.Len()
	if rem <= 0 {
		res, _ := truncateTextPreview(b.String(), maxBytes)
		return res
	}
	var body string
	if e.Data != nil {
		raw, _ := json.Marshal(e.Data)
		body = string(raw)
	} else {
		body = e.RawText
	}
	if len(body) <= rem {
		b.WriteString(body)
	} else {
		b.WriteString(appendTruncatedWithinBudget(body, "\n…(truncated)", rem))
	}
	res := b.String()
	if len(res) > maxBytes {
		res, _ = truncateTextPreview(res, maxBytes)
	}
	return res
}

func canRenderTSV(rows []map[string]any, cols []string) bool {
	if len(cols) == 0 {
		return false
	}
	for _, c := range cols {
		if c == "" || c == "null" || strings.ContainsAny(c, "\t\r\n") || len(c) > 80 {
			return false
		}
	}
	for _, r := range rows {
		for _, c := range cols {
			v, exists := r[c]
			if !exists || v == nil {
				continue
			}
			switch x := v.(type) {
			case string:
				if x == "null" || strings.ContainsAny(x, "\t\r\n") || len(x) > 160 {
					return false
				}
			case json.Number:
				if strings.ContainsAny(string(x), "\t\r\n") {
					return false
				}
			case int, int64, float64, bool:
			default:
				// Nested maps, slices, or structured values fall back to JSONL.
				return false
			}
		}
	}
	return true
}

func sliceLinesPreview(text string, startLine, endLine, maxBytes int) (string, bool) {
	if startLine <= 0 && endLine <= 0 {
		return truncateTextPreview(text, maxBytes)
	}
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) > 1 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	total := len(lines)
	if startLine <= 0 {
		startLine = 1
	}
	if startLine > total {
		return "", false
	}
	if endLine <= 0 || endLine > total {
		endLine = total
	}
	if endLine < startLine {
		endLine = startLine
	}
	sliced := strings.Join(lines[startLine-1:endLine], "\n")
	truncBySlice := startLine > 1 || endLine < total
	out, truncByBytes := truncateTextPreview(sliced, maxBytes)
	return out, truncBySlice || truncByBytes
}

func truncateTextPreview(text string, maxBytes int) (string, bool) {
	if len(text) <= maxBytes {
		return text, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], true
}

func countTextLines(text string) int {
	if text == "" {
		return 0
	}
	n := strings.Count(text, "\n")
	if !strings.HasSuffix(text, "\n") {
		n++
	}
	return n
}
