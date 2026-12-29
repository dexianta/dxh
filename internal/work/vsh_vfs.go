// Virtual Filesystem router (/files, /tools, /skills, /evidence, /work) for DXH Work VSH.
// Every listing returns explicit cursor and completeness metadata, and every read routes
// through jailed WorkspaceFS, live Registry/SkillStore snapshots, or immutable /evidence.

package work

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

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
			info["callable_in_exec"] = st.Ready && !needsConnect && len(ig.ReadOnlySubcommands) > 0
		}
		if ig.Type == "http" {
			eps := make([]map[string]any, 0, len(ig.Endpoints))
			hasRO := false
			for _, ep := range ig.Endpoints {
				method := strings.ToUpper(strings.TrimSpace(ep.Method))
				if method == "" {
					method = "GET"
				}
				isConfirm := ep.Confirm || method != "GET"
				if !isConfirm {
					hasRO = true
				}
				eps = append(eps, map[string]any{
					"name":        ep.Name,
					"method":      method,
					"path":        ep.Path,
					"description": ep.Description,
					"confirm":     isConfirm,
					"params":      ep.Params,
				})
			}
			info["endpoints"] = eps
			info["callable_in_exec"] = st.Ready && hasRO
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
		return env.evidenceHandleMap(e), nil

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

func (env *vshExecEnv) vfsFind(rawPath, query, cursor string, limit int) (vshListPage, error) {
	if err := env.chargeHostCall(false); err != nil {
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
		raw, err := env.fs.SearchFiles(q, sub)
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
		matches, capped, err := env.reg.Skills().Search(skillName, sub, q, 80)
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
		"subcommands":    st.Subcommands,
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
				callableInExec = st.Ready && !needsConnect && len(ig.ReadOnlySubcommands) > 0
			case "http":
				var roEps, confirmEps []string
				for _, ep := range ig.Endpoints {
					m := strings.ToUpper(strings.TrimSpace(ep.Method))
					if m == "" {
						m = "GET"
					}
					if !ep.Confirm && m == "GET" {
						roEps = append(roEps, ep.Name)
					} else {
						confirmEps = append(confirmEps, ep.Name)
					}
				}
				meta["read_only_endpoints"] = roEps
				meta["confirm_endpoints"] = confirmEps
				callableInExec = st.Ready && len(roEps) > 0
			}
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
