package adapter

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// codexBackground is protected by CodexAdapter.mu.
type codexBackground struct {
	commands        map[string]codexCommand
	commandRevision uint64
	agents          map[string]core.SubagentInfo
}

type codexCommand struct {
	turnID string // empty after the originating turn ends
	info   core.BgTaskInfo
}

func (c *CodexAdapter) trackCodexCommand(event codexItemEvent, started bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item := event.Item
	if event.ThreadID != c.threadID || item.ID == "" {
		return
	}
	if !started {
		// A command can finish while a resume-time terminal snapshot is in flight,
		// including commands we did not see start.
		c.background.commandRevision++
		command, tracked := c.background.commands[item.ID]
		delete(c.background.commands, item.ID)
		if tracked && command.turnID == "" {
			c.emitCodexBackgroundLocked()
		}
		return
	}
	if item.ProcessID != "" && item.Source != "unifiedExecInteraction" && event.TurnID != "" {
		if _, tracked := c.background.commands[item.ID]; tracked {
			return
		}
		c.background.commandRevision++
		c.background.commands[item.ID] = codexCommand{
			turnID: event.TurnID,
			info:   core.BgTaskInfo{ID: item.ID, Command: item.Command, UpdatedAt: time.Now()},
		}
	}
}

// A PTY-backed command is ordinary tool activity until it outlives its turn.
func (c *CodexAdapter) promoteCodexCommandsLocked(turnID string) {
	if turnID == "" {
		return
	}
	changed := false
	for id, command := range c.background.commands {
		if command.turnID == turnID {
			command.turnID = ""
			c.background.commands[id] = command
			changed = true
		}
	}
	if changed {
		c.background.commandRevision++
		c.emitCodexBackgroundLocked()
	}
}

func (c *CodexAdapter) trackCodexAgents(event codexItemEvent, started bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if event.ThreadID != c.threadID {
		return
	}
	item := event.Item
	changed := false
	switch item.Type {
	case "subAgentActivity":
		switch item.Kind {
		case "started":
			changed = c.updateCodexAgentLocked(item.AgentThreadID, item.AgentPath, true)
		case "completed":
			changed = c.updateCodexAgentLocked(item.AgentThreadID, "", false)
		case "interrupted":
			changed = c.interruptCodexAgentLocked(item.AgentThreadID)
		}
	case "collabAgentToolCall":
		if started || (item.SenderThreadID != "" && item.SenderThreadID != event.ThreadID) {
			return
		}
		for id, state := range item.AgentStates {
			switch state.Status {
			case "pendingInit", "running":
				changed = c.updateCodexAgentLocked(id, "", true) || changed
			case "interrupted":
				changed = c.interruptCodexAgentLocked(id) || changed
			case "completed", "errored", "shutdown", "notFound":
				changed = c.updateCodexAgentLocked(id, "", false) || changed
			}
		}
	}
	if changed {
		c.emitCodexBackgroundLocked()
	}
}

func (c *CodexAdapter) interruptCodexAgentLocked(id string) bool {
	agent, tracked := c.background.agents[id]
	if !tracked {
		return false
	}
	delete(c.background.agents, id)
	c.emit(core.Event{Type: core.EventSystemNote, Text: "Subagent interrupted · " + core.OneLine(agent.Role, 80)})
	return true
}

func (c *CodexAdapter) removeCodexAgent(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.updateCodexAgentLocked(id, "", false) {
		c.emitCodexBackgroundLocked()
	}
}

func (c *CodexAdapter) updateCodexAgentLocked(id, role string, running bool) bool {
	if id == "" || id == c.threadID {
		return false
	}
	agent, exists := c.background.agents[id]
	if !running {
		delete(c.background.agents, id)
		return exists
	}
	if exists && (role == "" || role == agent.Role) {
		return false
	}
	if role == "" {
		role = "Subagent " + id[:min(len(id), 8)]
	}
	c.background.agents[id] = core.SubagentInfo{ID: id, Role: role, Status: "running", UpdatedAt: time.Now()}
	return true
}

func (c *CodexAdapter) emitCodexBackgroundLocked() {
	event := core.Event{Type: core.EventBackground}
	for _, command := range c.background.commands {
		if command.turnID == "" {
			event.BgTasks = append(event.BgTasks, command.info)
		}
	}
	for _, agent := range c.background.agents {
		event.Subagents = append(event.Subagents, agent)
	}
	slices.SortFunc(event.BgTasks, func(a, b core.BgTaskInfo) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(event.Subagents, func(a, b core.SubagentInfo) int { return strings.Compare(a.ID, b.ID) })
	c.emit(event)
}

// A shared daemon can have terminals that started before we subscribed or
// survived an interrupted turn. Older app servers may not support this RPC.
func (c *CodexAdapter) restoreCodexTerminals(ctx context.Context, threadID string) {
	// shortcut: give the local snapshot one second; revisit if reattaching routinely needs longer.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for ctx.Err() == nil {
		c.mu.Lock()
		peer := c.peer
		revision := c.background.commandRevision
		c.mu.Unlock()
		if peer == nil {
			return
		}

		var commands []core.BgTaskInfo
		params := map[string]string{"threadId": threadID}
		for {
			var page struct {
				Data []struct {
					ItemID  string `json:"itemId"`
					Command string `json:"command"`
				} `json:"data"`
				NextCursor string `json:"nextCursor"`
			}
			if err := peer.Call(ctx, "thread/backgroundTerminals/list", params, &page); err != nil {
				return
			}
			for _, terminal := range page.Data {
				if terminal.ItemID != "" {
					commands = append(commands, core.BgTaskInfo{ID: terminal.ItemID, Command: terminal.Command, UpdatedAt: time.Now()})
				}
			}
			if page.NextCursor == "" || page.NextCursor == params["cursor"] {
				break
			}
			params["cursor"] = page.NextCursor
		}

		c.mu.Lock()
		if c.peer != peer || c.threadID != threadID {
			c.mu.Unlock()
			return
		}
		if revision != c.background.commandRevision {
			c.mu.Unlock()
			continue
		}
		changed := false
		for _, command := range commands {
			if _, tracked := c.background.commands[command.ID]; !tracked {
				c.background.commands[command.ID] = codexCommand{info: command}
				changed = true
			}
		}
		if changed {
			c.emitCodexBackgroundLocked()
		}
		c.mu.Unlock()
		return
	}
}
