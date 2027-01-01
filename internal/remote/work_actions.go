package remote

import "strings"

// handleWorkAction runs after frame authentication and the Work allowlist.
// The decoded frame belongs to this request, including its JSON and RunSetup.
func (a *Agent) handleWorkAction(clientID string, msg ClientEnvelope) {
	unavailable := func(reason string) { a.sendActionResult(clientID, msg.ReqID, false, reason, "", "") }
	run := func(broadcast bool, action func() (ClientEnvelope, error)) {
		a.spawn(func() {
			result, err := action()
			if err != nil {
				// Admin setup and detection may include useful output on failure.
				var output string
				if msg.Type == "work_admin_save_integration" || msg.Type == "work_admin_detect_skill" {
					output = result.Message
				}
				a.sendActionResult(clientID, msg.ReqID, false, err.Error(), "", output)
				return
			}
			result.Type, result.ReqID, result.OK = "action_result", msg.ReqID, true
			a.sendToClient(clientID, result)
			if broadcast {
				a.BroadcastFullState()
			}
		})
	}

	switch msg.Type {
	case "work_connect_integration":
		if a.cfg.WorkConnectIntegration == nil {
			unavailable("integration sign-in is not available on this server")
			return
		}
		name := strings.TrimSpace(msg.Name)
		redirectURI := strings.TrimSpace(msg.RedirectURI)
		run(true, func() (ClientEnvelope, error) {
			authURL, _, authType, err := a.cfg.WorkConnectIntegration(a.ctx, name, redirectURI)
			return ClientEnvelope{
				Name:     name,
				AuthType: authType,
				Message:  authURL,
			}, err
		})

	case "work_oauth_complete":
		if a.cfg.WorkCompleteOAuth == nil {
			unavailable("OAuth sign-in is not available on this server")
			return
		}
		name := strings.TrimSpace(msg.Name)
		code := strings.TrimSpace(msg.OAuthCode)
		oauthState := strings.TrimSpace(msg.OAuthState)
		run(true, func() (ClientEnvelope, error) {
			igName, account, err := a.cfg.WorkCompleteOAuth(a.ctx, name, code, oauthState)
			if err != nil {
				return ClientEnvelope{}, err
			}
			summary := "Connected"
			if igName != "" && account != "" {
				summary = "Connected " + igName + " (" + account + ")"
			} else if account != "" {
				summary = "Connected (" + account + ")"
			}
			return ClientEnvelope{
				Name:    igName,
				Message: summary,
			}, nil
		})

	case "work_disconnect_integration":
		if a.cfg.WorkDisconnectIntegration == nil {
			unavailable("integration disconnect is not available on this server")
			return
		}
		name := strings.TrimSpace(msg.Name)
		run(true, func() (ClientEnvelope, error) {
			err := a.cfg.WorkDisconnectIntegration(a.ctx, name)
			return ClientEnvelope{Message: "Disconnected"}, err
		})

	case "work_admin_save_integration":
		if a.cfg.WorkAdminSaveIntegration == nil {
			unavailable("admin access required")
			return
		}
		run(false, func() (ClientEnvelope, error) {
			out, err := a.cfg.WorkAdminSaveIntegration(a.ctx, msg.WorkIntegration, msg.SetupScript, msg.RunSetup, msg.OAuthClientID, msg.OAuthClientSecret)
			return ClientEnvelope{Message: out}, err
		})

	case "work_admin_detect_skill":
		if a.cfg.WorkAdminDetectSkill == nil {
			unavailable("admin access required")
			return
		}
		setupScript := msg.SetupScript
		run(false, func() (ClientEnvelope, error) {
			rawIg, source, summary, out, err := a.cfg.WorkAdminDetectSkill(a.ctx, setupScript)
			return ClientEnvelope{
				Message:          out,
				WorkIntegration:  rawIg,
				WorkDetectSource: source,
				WorkDetectNote:   summary,
			}, err
		})

	case "work_admin_discover_mcp":
		if a.cfg.WorkAdminDiscoverMCP == nil {
			unavailable("admin access required")
			return
		}
		mcpURL := strings.TrimSpace(msg.MCPURL)
		authHeader := strings.TrimSpace(msg.AuthHeader)
		authEnv := strings.TrimSpace(msg.AuthEnv)
		run(false, func() (ClientEnvelope, error) {
			rawIg, note, err := a.cfg.WorkAdminDiscoverMCP(a.ctx, mcpURL, authHeader, authEnv)
			return ClientEnvelope{
				WorkIntegration:  rawIg,
				WorkDetectSource: "mcp",
				WorkDetectNote:   note,
				Message:          note,
			}, err
		})

	case "work_get_memory":
		if a.cfg.WorkGetMemory == nil {
			unavailable("personal memory is not available on this server")
			return
		}
		run(false, func() (ClientEnvelope, error) {
			content, err := a.cfg.WorkGetMemory(a.ctx)
			return ClientEnvelope{Memory: content}, err
		})

	case "work_save_memory":
		if a.cfg.WorkSaveMemory == nil {
			unavailable("personal memory is not available on this server")
			return
		}
		content := msg.Memory
		run(false, func() (ClientEnvelope, error) {
			err := a.cfg.WorkSaveMemory(a.ctx, content)
			return ClientEnvelope{
				Memory:  content,
				Message: "Saved personal memory",
			}, err
		})

	case "work_list_todos":
		if a.cfg.WorkListTodos == nil {
			unavailable("todos are not available on this server")
			return
		}
		run(false, func() (ClientEnvelope, error) {
			todos, err := a.cfg.WorkListTodos(a.ctx)
			return ClientEnvelope{Todos: todos}, err
		})

	case "work_create_todo":
		if a.cfg.WorkCreateTodo == nil {
			unavailable("todos are not available on this server")
			return
		}
		title := strings.TrimSpace(msg.Title)
		detail := strings.TrimSpace(msg.TodoDetail)
		priority := strings.TrimSpace(msg.TodoPriority)
		dueAt := strings.TrimSpace(msg.TodoDueAt)
		run(true, func() (ClientEnvelope, error) {
			td, err := a.cfg.WorkCreateTodo(a.ctx, title, detail, priority, dueAt)
			return ClientEnvelope{
				Todo:    &td,
				Message: "Added todo",
			}, err
		})

	case "work_update_todo":
		if a.cfg.WorkUpdateTodo == nil {
			unavailable("todos are not available on this server")
			return
		}
		id := strings.TrimSpace(msg.TodoID)
		status := strings.TrimSpace(msg.TodoStatus)
		taskID := strings.TrimSpace(msg.TaskID)
		run(true, func() (ClientEnvelope, error) {
			td, err := a.cfg.WorkUpdateTodo(a.ctx, id, status, taskID)
			return ClientEnvelope{
				Todo: &td,
			}, err
		})

	case "work_scan_todos":
		if a.cfg.WorkScanTodos == nil {
			unavailable("todo scanning is not available on this server")
			return
		}
		run(true, func() (ClientEnvelope, error) {
			taskID, err := a.cfg.WorkScanTodos(a.ctx)
			return ClientEnvelope{
				TaskID:  taskID,
				Message: "Scanning your connected tools…",
			}, err
		})

	case "work_do_todo":
		if a.cfg.WorkDoTodo == nil {
			unavailable("todos are not available on this server")
			return
		}
		id := strings.TrimSpace(msg.TodoID)
		cwd := strings.TrimSpace(msg.Cwd)
		if a.isWorkMode() {
			if resolved, _, err := a.resolveWorkProjectCwd(cwd, false); err == nil {
				cwd = resolved
			} else {
				cwd = a.cfg.DefaultCwd
			}
		}
		run(true, func() (ClientEnvelope, error) {
			taskID, td, err := a.cfg.WorkDoTodo(a.ctx, id, cwd)
			if err != nil {
				return ClientEnvelope{}, err
			}
			a.setClientTaskIfConnected(clientID, taskID)
			return ClientEnvelope{
				TaskID:  taskID,
				Todo:    &td,
				Message: "Started " + td.Title,
			}, nil
		})

	case "work_admin_delete_integration":
		if a.cfg.WorkAdminDeleteIntegration == nil {
			unavailable("admin access required")
			return
		}
		name := strings.TrimSpace(msg.Name)
		run(false, func() (ClientEnvelope, error) {
			err := a.cfg.WorkAdminDeleteIntegration(a.ctx, name)
			return ClientEnvelope{Message: "Removed " + name}, err
		})
	}
}
