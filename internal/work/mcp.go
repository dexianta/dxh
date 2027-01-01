package work

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

const (
	mcpProtocolVersion = "2025-03-26"
	maxMCPToolPages    = 4
	maxMCPToolsPerSrv  = 256
	maxMCPListBytes    = 2 << 20
)

type mcpSessionState struct {
	sessionID    string
	tools        []MCPToolSpec
	fetchedAt    time.Time
	gen, authGen uint64
}

// A session state is immutable once published. Pointer identity also fences
// concurrent refreshes within the same catalog and credential generations.
type mcpLease struct {
	name         string
	gen, authGen uint64
	state        *mcpSessionState
}

var errMCPChanged = errors.New("MCP configuration, credentials or session changed; retry")

func (r *Registry) mcpLease(name string, gen uint64) mcpLease {
	r.mu.Lock()
	defer r.mu.Unlock()
	return mcpLease{name, gen, r.gen[name], r.mcpSessions[name]}
}

// publishMCP validates without writing when next is nil.
func (r *Registry) publishMCP(l *mcpLease, next *mcpSessionState) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	cat := r.cat.Load()
	if cat == nil || cat.gen != l.gen || r.gen[l.name] != l.authGen || r.mcpSessions[l.name] != l.state || r.closeCtx.Err() != nil {
		return false
	}
	if next != nil {
		next.gen, next.authGen = l.gen, l.authGen
		r.mcpSessions[l.name] = next
		l.state = next
	}
	return true
}

type mcpRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// mcpAuthHeaders resolves the per-user OAuth Bearer token or static server header for an MCP integration.
func (r *Registry) mcpAuthHeaders(ctx context.Context, ig IntegrationConfig, forceRefresh bool) (headerName, headerVal string, secrets []string, err error) {
	if r.integrationUsesOAuth(ig) {
		tok, secs, err := r.oauthAccessToken(ctx, ig, forceRefresh)
		if err != nil {
			return "", "", nil, err
		}
		return "Authorization", "Bearer " + tok, secs, nil
	}
	if ig.AuthEnv != "" {
		tok := strings.TrimSpace(os.Getenv(ig.AuthEnv))
		if tok == "" {
			return "", "", nil, fmt.Errorf("integration %q is missing server secret env %s", ig.Name, ig.AuthEnv)
		}
		if len(tok) >= 6 {
			secrets = append(secrets, tok)
		}
		hdr := ig.AuthHeader
		if hdr == "" {
			hdr = "Authorization"
		}
		prefix := ig.AuthPrefix
		if prefix == "" && strings.EqualFold(hdr, "Authorization") {
			prefix = "Bearer "
		}
		return hdr, prefix + tok, secrets, nil
	}
	return "", "", nil, nil
}

func (r *Registry) mcpDoRPC(
	ctx context.Context,
	ig IntegrationConfig,
	authHeader, authVal, sessionID string,
	reqID int64,
	method string,
	params any,
	maxBytes int,
) (result json.RawMessage, nextSessionID string, statusCode int, wwwAuth string, truncated bool, err error) {
	payload, err := json.Marshal(mcpRPCRequest{
		JSONRPC: "2.0",
		ID:      reqID,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, sessionID, 0, "", false, err
	}
	timeout := time.Duration(ig.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultHTTPTimeout
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, ig.MCPURL, bytes.NewReader(payload))
	if err != nil {
		return nil, sessionID, 0, "", false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", mcpProtocolVersion)
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	if authHeader != "" {
		req.Header.Set(authHeader, authVal)
	}

	resp, err := r.noRedirectHTTPClient.Do(req)
	if err != nil {
		return nil, sessionID, 0, "", false, fmt.Errorf("MCP %s request failed: %w", ig.Label, err)
	}
	defer resp.Body.Close()

	nextSessionID = sessionID
	if sid := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); sid != "" {
		nextSessionID = sid
	}
	wwwAuth = resp.Header.Get("WWW-Authenticate")
	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent {
		return nil, nextSessionID, resp.StatusCode, wwwAuth, false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		msg := strings.TrimSpace(string(errBody))
		if msg == "" {
			msg = resp.Status
		}
		return nil, nextSessionID, resp.StatusCode, wwwAuth, false, fmt.Errorf("MCP %s returned HTTP %d: %s", ig.Label, resp.StatusCode, msg)
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		res, trunc, serr := readMCPSSEMessage(resp.Body, reqID, maxBytes)
		return res, nextSessionID, resp.StatusCode, wwwAuth, trunc, serr
	}

	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
	if rerr != nil {
		return nil, nextSessionID, resp.StatusCode, wwwAuth, false, rerr
	}
	if len(raw) > maxBytes {
		return nil, nextSessionID, resp.StatusCode, wwwAuth, true, nil
	}
	res, perr := parseMCPRPCResponse(raw)
	return res, nextSessionID, resp.StatusCode, wwwAuth, false, perr
}

func parseMCPRPCResponse(raw []byte) (json.RawMessage, error) {
	var msg mcpRPCResponse
	if err := json.Unmarshal(bytes.TrimSpace(raw), &msg); err != nil {
		return nil, fmt.Errorf("decode MCP JSON-RPC response: %w", err)
	}
	if msg.Error != nil {
		return nil, fmt.Errorf("MCP error (%d): %s", msg.Error.Code, msg.Error.Message)
	}
	return msg.Result, nil
}

func readMCPSSEMessage(r io.Reader, wantID int64, maxBytes int) (json.RawMessage, bool, error) {
	wantStr := fmt.Sprintf("%d", wantID)
	limited := io.LimitReader(r, int64(maxBytes)+1)
	scanner := bufio.NewScanner(limited)
	scanner.Buffer(make([]byte, 32<<10), min(maxBytes+1024, maxResultBytes+4096))
	var dataBuf strings.Builder
	totalRead := 0

	flushEvent := func() (json.RawMessage, bool, error) {
		payload := strings.TrimSpace(dataBuf.String())
		dataBuf.Reset()
		if payload == "" {
			return nil, false, nil
		}
		var msg mcpRPCResponse
		if err := json.Unmarshal([]byte(payload), &msg); err != nil {
			return nil, false, nil
		}
		if len(msg.ID) == 0 {
			return nil, false, nil // server notification / ping
		}
		idTrim := strings.Trim(strings.TrimSpace(string(msg.ID)), `"`)
		if idTrim != wantStr {
			return nil, false, nil
		}
		if msg.Error != nil {
			return nil, true, fmt.Errorf("MCP error (%d): %s", msg.Error.Code, msg.Error.Message)
		}
		return msg.Result, true, nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		totalRead += len(line) + 1
		if totalRead > maxBytes {
			return nil, true, nil
		}
		if line == "" {
			if res, done, err := flushEvent(); done {
				return res, false, err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimPrefix(data, " "))
		}
	}
	if res, done, err := flushEvent(); done {
		return res, false, err
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return nil, false, errors.New("MCP SSE stream ended without a matching JSON-RPC response")
}

func (r *Registry) initAndListMCPTools(ctx context.Context, ig IntegrationConfig, authHeader, authVal string) (string, []MCPToolSpec, int, string, error) {
	initParams := map[string]any{
		"protocolVersion": mcpProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "dxh-work",
			"version": core.Version,
		},
	}
	_, sid, status, wwwAuth, _, err := r.mcpDoRPC(ctx, ig, authHeader, authVal, "", r.mcpReqSeq.Add(1), "initialize", initParams, 256<<10)
	if err != nil {
		return "", nil, status, wwwAuth, err
	}
	// Best-effort notifications/initialized (per Streamable HTTP spec).
	notifPayload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if nreq, nerr := http.NewRequestWithContext(ctx, http.MethodPost, ig.MCPURL, bytes.NewReader(notifPayload)); nerr == nil {
		nreq.Header.Set("Content-Type", "application/json")
		nreq.Header.Set("Accept", "application/json, text/event-stream")
		nreq.Header.Set("MCP-Protocol-Version", mcpProtocolVersion)
		if sid != "" {
			nreq.Header.Set("Mcp-Session-Id", sid)
		}
		if authHeader != "" {
			nreq.Header.Set(authHeader, authVal)
		}
		if nresp, nerr := r.noRedirectHTTPClient.Do(nreq); nerr == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(nresp.Body, 4096))
			nresp.Body.Close()
		}
	}

	var tools []MCPToolSpec
	cursor := ""
	for page := 0; page < maxMCPToolPages && len(tools) < maxMCPToolsPerSrv; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		raw, nextSID, status, wwwAuth, _, err := r.mcpDoRPC(ctx, ig, authHeader, authVal, sid, r.mcpReqSeq.Add(1), "tools/list", params, maxMCPListBytes)
		if err != nil {
			return sid, tools, status, wwwAuth, err
		}
		if nextSID != "" {
			sid = nextSID
		}
		var listRes struct {
			Tools []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
				Annotations *struct {
					ReadOnlyHint    *bool `json:"readOnlyHint"`
					DestructiveHint *bool `json:"destructiveHint"`
				} `json:"annotations"`
			} `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &listRes); err != nil {
			return sid, tools, status, wwwAuth, fmt.Errorf("decode MCP tools/list: %w", err)
		}
		for _, t := range listRes.Tools {
			tName := strings.TrimSpace(t.Name)
			if tName == "" {
				continue
			}
			ro := t.Annotations != nil && t.Annotations.ReadOnlyHint != nil && *t.Annotations.ReadOnlyHint
			tools = append(tools, MCPToolSpec{
				Name:        tName,
				Description: strings.TrimSpace(t.Description),
				InputSchema: t.InputSchema,
				ReadOnly:    ro,
			})
			if len(tools) >= maxMCPToolsPerSrv {
				break
			}
		}
		if strings.TrimSpace(listRes.NextCursor) == "" {
			break
		}
		cursor = listRes.NextCursor
	}
	return sid, tools, http.StatusOK, "", nil
}

// RefreshMCPTools initializes a session and refreshes the live per-user MCP tool list.
func (r *Registry) RefreshMCPTools(ctx context.Context, name string) ([]MCPToolSpec, error) {
	snap := r.cat.Load()
	if snap == nil {
		return nil, errors.New("catalog unavailable")
	}
	ig, ok := snap.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok || ig.Type != "mcp" {
		return nil, fmt.Errorf("unknown MCP integration %q", name)
	}
	ig = cloneIntegration(ig)
	lease := r.mcpLease(ig.Name, snap.gen)
	var sid string
	var tools []MCPToolSpec
	for attempt := 0; attempt < 2; attempt++ {
		ah, av, _, err := r.mcpAuthHeaders(ctx, ig, attempt == 1)
		if err != nil {
			return nil, err
		}
		var status int
		sid, tools, status, _, err = r.initAndListMCPTools(ctx, ig, ah, av)
		if err == nil {
			break
		}
		if attempt == 0 && status == http.StatusUnauthorized && r.integrationUsesOAuth(ig) {
			continue
		}
		return nil, err
	}
	if !r.publishMCP(&lease, &mcpSessionState{sessionID: sid, tools: append([]MCPToolSpec(nil), tools...), fetchedAt: time.Now()}) {
		return nil, errMCPChanged
	}
	return tools, nil
}

// effectiveMCPTools merges live per-user discovered MCP tools with any admin-saved catalog tools.
func (r *Registry) effectiveMCPTools(ig IntegrationConfig) []MCPToolSpec {
	r.mu.Lock()
	st := r.mcpSessions[ig.Name]
	var live []MCPToolSpec
	if cat := r.cat.Load(); cat != nil && st != nil && st.gen == cat.gen && st.authGen == r.gen[ig.Name] && len(st.tools) > 0 {
		live = append([]MCPToolSpec(nil), st.tools...)
	}
	r.mu.Unlock()
	if len(live) > 0 {
		return live
	}
	if len(ig.MCPTools) > 0 {
		return append([]MCPToolSpec(nil), ig.MCPTools...)
	}
	// Synthesize minimal tool specs from admin lists when no schema cache is present.
	var out []MCPToolSpec
	seen := make(map[string]bool)
	for _, t := range ig.ReadOnlyTools {
		if !seen[t] {
			seen[t] = true
			out = append(out, MCPToolSpec{Name: t, ReadOnly: true})
		}
	}
	for _, t := range append(append([]string(nil), ig.AllowTools...), ig.ConfirmTools...) {
		if !seen[t] {
			seen[t] = true
			out = append(out, MCPToolSpec{Name: t, ReadOnly: false})
		}
	}
	return out
}

// classifyMCPTool resolves whether a tool on ig is read-only (Python SDK) or an action (native)
// and whether mandatory confirmation applies. Admin lists always win over server annotations.
func classifyMCPTool(ig IntegrationConfig, spec MCPToolSpec) (readOnly, needConfirm bool) {
	if slices.Contains(ig.ConfirmTools, spec.Name) {
		return false, true
	}
	if slices.Contains(ig.ReadOnlyTools, spec.Name) {
		return true, false
	}
	if slices.Contains(ig.AllowTools, spec.Name) {
		return false, false
	}
	if spec.ReadOnly {
		return true, false
	}
	// Fail-safe for uncategorized newly discovered mutating MCP tools.
	return false, true
}

// MCPConfirmationCheckSnapshot validates an MCP tool call against one immutable catalog snapshot.
func (r *Registry) MCPConfirmationCheckSnapshot(name, toolName string) (uint64, IntegrationConfig, MCPToolSpec, bool, bool, error) {
	snap := r.cat.Load()
	var ig IntegrationConfig
	var ok bool
	if snap != nil {
		ig, ok = snap.byName[strings.ToLower(strings.TrimSpace(name))]
	}
	if !ok || ig.Type != "mcp" {
		return 0, IntegrationConfig{}, MCPToolSpec{}, false, false, fmt.Errorf("unknown MCP integration %q", name)
	}
	ig = cloneIntegration(ig)
	toolName = strings.TrimSpace(toolName)
	if toolName == "" {
		return 0, IntegrationConfig{}, MCPToolSpec{}, false, false, errors.New("MCP tool name is required")
	}
	tools := r.effectiveMCPTools(ig)
	for _, t := range tools {
		if t.Name == toolName {
			ro, needConf := classifyMCPTool(ig, t)
			return snap.gen, ig, t, needConf, ro, nil
		}
	}
	var avail []string
	for _, t := range tools {
		avail = append(avail, t.Name)
	}
	if len(avail) == 0 {
		return 0, IntegrationConfig{}, MCPToolSpec{}, false, false, fmt.Errorf("%s has no loaded tools yet — connect %s in Skills first", ig.Label, ig.Label)
	}
	return 0, IntegrationConfig{}, MCPToolSpec{}, false, false, fmt.Errorf("unknown tool %q on %s (available: %s)", toolName, ig.Label, strings.Join(avail, ", "))
}

// FormatMCPConfirmation renders a concise, sanitized summary for human approval prompts.
func (r *Registry) FormatMCPConfirmation(ig IntegrationConfig, toolName string, args map[string]any) string {
	summary := fmt.Sprintf("%s · %s", ig.Label, toolName)
	if len(args) == 0 {
		return summary
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var parts []string
	for _, k := range keys {
		low := strings.ToLower(k)
		val := fmt.Sprint(args[k])
		if strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") || strings.Contains(low, "key") || strings.Contains(low, "auth") {
			val = "[REDACTED]"
		} else if len(val) > 80 {
			val = val[:80] + "…"
		}
		parts = append(parts, k+"="+val)
	}
	return summary + " (" + strings.Join(parts, ", ") + ")"
}

// CallMCPSnapshot executes an already-validated MCP action tool bounded at maxHTTPRespBytes.
func (r *Registry) CallMCPSnapshot(ctx context.Context, expectedGen uint64, ig IntegrationConfig, toolName string, args map[string]any) (string, error) {
	out, short, err := r.callMCPLimited(ctx, expectedGen, ig, toolName, args, maxHTTPRespBytes)
	if short {
		out += "\n…(truncated at 64 KB)"
	}
	return out, err
}

func (r *Registry) callMCPLimited(ctx context.Context, expectedGen uint64, ig IntegrationConfig, toolName string, args map[string]any, limit int) (string, bool, error) {
	if cur := r.cat.Load(); cur == nil || cur.gen != expectedGen {
		return "", false, errors.New("integration catalog changed since validation/approval; retry with the updated configuration")
	}
	if args == nil {
		args = map[string]any{}
	}

	var rawResult json.RawMessage
	var secrets []string
	var truncated bool
	var lastErr error

	lease := r.mcpLease(ig.Name, expectedGen)
	forceRefresh := false
	for attempt := 0; attempt < 2; attempt++ {
		ah, av, secs, err := r.mcpAuthHeaders(ctx, ig, forceRefresh)
		forceRefresh = false
		if err != nil {
			return "", false, err
		}
		secrets = secs
		var sid string
		if st := lease.state; st != nil && st.gen == lease.gen && st.authGen == lease.authGen {
			sid = st.sessionID
		}
		if sid == "" {
			newSID, tools, status, _, ierr := r.initAndListMCPTools(ctx, ig, ah, av)
			if ierr != nil {
				if attempt == 0 && status == http.StatusUnauthorized && r.integrationUsesOAuth(ig) {
					forceRefresh = true
					continue
				}
				return "", false, ierr
			}
			sid = newSID
			if !r.publishMCP(&lease, &mcpSessionState{sessionID: sid, tools: tools, fetchedAt: time.Now()}) {
				return "", false, errMCPChanged
			}
		}

		if !r.publishMCP(&lease, nil) {
			return "", false, errMCPChanged
		}
		res, nextSID, status, _, trunc, err := r.mcpDoRPC(ctx, ig, ah, av, sid, r.mcpReqSeq.Add(1), "tools/call", map[string]any{
			"name":      toolName,
			"arguments": args,
		}, limit)
		if err == nil && nextSID != "" && nextSID != sid {
			next := *lease.state
			next.sessionID = nextSID
			r.publishMCP(&lease, &next)
		}
		if err != nil {
			lastErr = err
			if attempt == 0 && status == http.StatusUnauthorized && r.integrationUsesOAuth(ig) {
				forceRefresh = true
				continue
			}
			if attempt == 0 && status == http.StatusNotFound && sid != "" {
				// Stale MCP session ID — clear and re-initialize once.
				next := *lease.state
				next.sessionID = ""
				if !r.publishMCP(&lease, &next) {
					return "", false, errMCPChanged
				}
				continue
			}
			return "", false, err
		}
		rawResult = res
		truncated = trunc
		lastErr = nil
		break
	}
	if lastErr != nil {
		return "", false, lastErr
	}
	if truncated {
		return "", true, nil
	}
	text, err := formatMCPCallResult(rawResult)
	text = redactSecrets(text, secrets)
	if err != nil {
		return "", false, errors.New(redactSecrets(err.Error(), secrets))
	}
	return text, false, nil
}

func formatMCPCallResult(raw json.RawMessage) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", nil
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		IsError           bool            `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return strings.TrimSpace(string(raw)), nil
	}
	var textParts []string
	for _, c := range res.Content {
		if t := strings.TrimSpace(c.Text); t != "" {
			textParts = append(textParts, t)
		}
	}
	joined := strings.Join(textParts, "\n")
	if res.IsError {
		if joined == "" {
			joined = "MCP tool returned an error"
		}
		return "", errors.New(joined)
	}
	if len(bytes.TrimSpace(res.StructuredContent)) > 0 && string(bytes.TrimSpace(res.StructuredContent)) != "null" {
		return string(bytes.TrimSpace(res.StructuredContent)), nil
	}
	return joined, nil
}

// AdminDiscoverMCPResult is returned when an admin probes a remote MCP URL before saving.
type AdminDiscoverMCPResult struct {
	Integration  IntegrationConfig `json:"integration"`
	Note         string            `json:"note"`
	RequiresAuth bool              `json:"requires_auth"`
}

// DiscoverMCP lets a bootstrap admin paste a remote MCP server URL to probe its tools or
// OAuth 2.1 metadata and draft an IntegrationConfig ready for review.
func (m *AdminManager) DiscoverMCP(ctx context.Context, actorID, actorEmail, rawURL, authHeader, authEnv string) (AdminDiscoverMCPResult, error) {
	if !m.IsAdmin(actorID, actorEmail) {
		return AdminDiscoverMCPResult{}, errors.New("only the server admin can configure skills")
	}
	rawURL = strings.TrimSpace(rawURL)
	if !isHTTPSOrLoopbackURL(rawURL) {
		return AdminDiscoverMCPResult{}, errors.New("MCP URL must start with https://")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return AdminDiscoverMCPResult{}, fmt.Errorf("invalid MCP URL: %w", err)
	}
	authHeader = strings.TrimSpace(authHeader)
	authEnv = strings.TrimSpace(authEnv)
	if authEnv != "" && !envVarNameRe.MatchString(authEnv) {
		return AdminDiscoverMCPResult{}, fmt.Errorf("invalid auth_env %q", authEnv)
	}

	hostBase := strings.Split(strings.TrimPrefix(strings.ToLower(u.Hostname()), "mcp."), ".")[0]
	if hostBase == "" || hostBase == "api" || hostBase == "www" {
		parts := strings.Split(strings.ToLower(u.Hostname()), ".")
		if len(parts) >= 2 {
			hostBase = parts[len(parts)-2]
		}
	}
	id := sanitizeSkillID(hostBase)
	ig := IntegrationConfig{
		Name:        id,
		Label:       titleCaseLabel(id),
		Description: fmt.Sprintf("Connected MCP tools from %s", u.Hostname()),
		Type:        "mcp",
		MCPURL:      rawURL,
		AuthHeader:  authHeader,
		AuthEnv:     authEnv,
	}
	if authEnv != "" {
		ig.MCPAuth = "header"
	}

	probeReg := NewRegistry(m.baseCfg)
	defer probeReg.Close()

	var ah, av string
	if authEnv != "" {
		ah, av, _, err = probeReg.mcpAuthHeaders(ctx, ig, false)
		if err != nil {
			return AdminDiscoverMCPResult{}, err
		}
	}
	_, tools, status, wwwAuth, perr := probeReg.initAndListMCPTools(ctx, ig, ah, av)
	if perr == nil && len(tools) > 0 {
		if ig.MCPAuth == "" {
			ig.MCPAuth = "none"
		}
		for _, t := range tools {
			if t.ReadOnly {
				ig.ReadOnlyTools = append(ig.ReadOnlyTools, t.Name)
			} else {
				// Default all detected non-read MCP tools to automatic (admin can uncheck any before publishing).
				ig.AllowTools = append(ig.AllowTools, t.Name)
			}
		}
		ig.MCPTools = tools
		NormalizeIntegration(m.baseCfg.ManagedSkillsDir(), &ig)
		return AdminDiscoverMCPResult{
			Integration: ig,
			Note:        fmt.Sprintf("Discovered %d tools (%d read-only, %d automatic actions) from %s — review and publish.", len(tools), len(ig.ReadOnlyTools), len(ig.AllowTools), u.Hostname()),
		}, nil
	}

	// If unauthorized (or OAuth-protected), discover OAuth 2.1 metadata cleanly.
	if authEnv == "" {
		meta, derr := probeReg.discoverOAuthForMCP(ctx, rawURL, wwwAuth)
		if derr == nil {
			ig.MCPAuth = "oauth"
			ig.OAuth = &OAuthConfig{
				AuthorizeURL: meta.AuthorizeURL,
				TokenURL:     meta.TokenURL,
				RevokeURL:    meta.RevokeURL,
				Scopes:       meta.ScopesSupported,
			}
			NormalizeIntegration(m.baseCfg.ManagedSkillsDir(), &ig)
			note := fmt.Sprintf("Detected OAuth 2.1 MCP server at %s", u.Hostname())
			if meta.RegistrationEndpoint != "" {
				note += " (supports automatic client registration) — publish, then click Connect to sign in and load tools."
			} else {
				note += " — set oauth.client_id (and client_secret_env if needed) in Advanced JSON, publish, then click Connect."
			}
			return AdminDiscoverMCPResult{
				Integration:  ig,
				Note:         note,
				RequiresAuth: true,
			}, nil
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			ig.MCPAuth = "oauth"
			NormalizeIntegration(m.baseCfg.ManagedSkillsDir(), &ig)
			return AdminDiscoverMCPResult{
				Integration:  ig,
				Note:         fmt.Sprintf("%s requires authentication — configure OAuth or an auth_env token in Advanced JSON before publishing.", u.Hostname()),
				RequiresAuth: true,
			}, nil
		}
	}
	if perr != nil {
		return AdminDiscoverMCPResult{}, fmt.Errorf("could not reach MCP server at %s: %w", rawURL, perr)
	}
	NormalizeIntegration(m.baseCfg.ManagedSkillsDir(), &ig)
	return AdminDiscoverMCPResult{
		Integration: ig,
		Note:        fmt.Sprintf("Connected to %s (no tools returned yet — review and publish).", u.Hostname()),
	}, nil
}
