package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/bridge"
	"github.com/dexianta/dxh/internal/core"
)

// reorderFlags moves flags defined on fs ahead of positional arguments so both
// `dxh send target "msg" --no-wait` and `dxh send --no-wait target "msg"` work.
func reorderFlags(fs *flag.FlagSet, args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			trimmed := strings.TrimLeft(a, "-")
			name := trimmed
			hasEq := false
			if eq := strings.IndexByte(trimmed, '='); eq >= 0 {
				name = trimmed[:eq]
				hasEq = true
			}
			flags = append(flags, a)
			if !hasEq {
				if f := fs.Lookup(name); f != nil {
					type boolFlagger interface{ IsBoolFlag() bool }
					isBool := false
					if bf, ok := f.Value.(boolFlagger); ok && bf.IsBoolFlag() {
						isBool = true
					}
					if !isBool && i+1 < len(args) {
						i++
						flags = append(flags, args[i])
					}
				}
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func writePrettyJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func shortHomeDir(p string) string {
	if p == "" {
		return "-"
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func runBridgeSessions(client *bridge.Client, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Output raw JSON")
	timeout := fs.Duration("timeout", 10*time.Second, "Request timeout")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	res, err := client.ListSessions(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(out, res)
	}
	if len(res.Sessions) == 0 {
		fmt.Fprintln(out, "No active sessions in dxh.")
		return nil
	}

	selfID := strings.TrimSpace(os.Getenv("DXH_TASK_ID"))
	byID := make(map[string]bridge.SessionInfo, len(res.Sessions))
	children := make(map[string][]bridge.SessionInfo)
	var roots []bridge.SessionInfo
	for _, s := range res.Sessions {
		byID[s.ID] = s
	}
	for _, s := range res.Sessions {
		if s.ParentTaskID != "" {
			if _, ok := byID[s.ParentTaskID]; ok {
				children[s.ParentTaskID] = append(children[s.ParentTaskID], s)
				continue
			}
		}
		roots = append(roots, s)
	}

	fmt.Fprintf(out, "  %-24s %-7s %-11s %-12s %s\n", "NAME", "HARNESS", "STATE", "ID", "CWD")
	var printNode func(s bridge.SessionInfo, prefix string)
	printNode = func(s bridge.SessionInfo, prefix string) {
		mark := " "
		if selfID != "" && s.ID == selfID {
			mark = "*"
		}
		label := prefix + s.Name
		if len([]rune(label)) > 24 {
			label = string([]rune(label)[:23]) + "…"
		}
		fmt.Fprintf(out, "%s %-24s %-7s %-11s %-12s %s\n",
			mark, label, s.Harness, s.State, s.ID, shortHomeDir(s.Cwd))
		for _, ch := range children[s.ID] {
			printNode(ch, prefix+"└─ ")
		}
	}
	for _, r := range roots {
		printNode(r, "")
	}
	return nil
}

func runBridgeRead(client *bridge.Client, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("read", flag.ContinueOnError)
	limit := fs.Int("limit", 12, "Max recent timeline items to read")
	asJSON := fs.Bool("json", false, "Output raw JSON")
	timeout := fs.Duration("timeout", 15*time.Second, "Request timeout")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: dxh read <session> [--limit N] [--json]")
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	res, err := client.ReadSession(ctx, pos[0], *limit)
	if err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(out, res)
	}

	fmt.Fprintf(out, "[%s · %s · %s]\n", res.Session, res.Harness, res.State)
	if len(res.Items) == 0 {
		fmt.Fprintln(out, "(no messages yet)")
		return nil
	}
	for _, it := range res.Items {
		fmt.Fprintf(out, "\n%s: %s\n", it.Kind, it.Text)
	}
	return nil
}

func runBridgeSend(client *bridge.Client, args []string, stdin io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	wait := fs.Bool("wait", true, "Wait for the target session to finish its turn and print reply")
	noWait := fs.Bool("no-wait", false, "Send asynchronously without waiting for a reply")
	from := fs.String("from", "", "Sender label (defaults to $DXH_SESSION_NAME or $DXH_TASK_ID; ignored for calls from a dxh session, which are labelled with the real session name)")
	timeout := fs.Duration("timeout", 5*time.Minute, "Timeout while waiting for reply")
	asJSON := fs.Bool("json", false, "Output raw JSON")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: dxh send <session> <message...> [--no-wait] [--from name] [--json]")
	}
	target := pos[0]
	msg := strings.TrimSpace(strings.Join(pos[1:], " "))
	shouldReadStdin := msg == "-"
	if msg == "" && stdin != nil {
		if f, ok := stdin.(*os.File); ok {
			if st, err := f.Stat(); err == nil && (st.Mode()&os.ModeCharDevice) == 0 {
				shouldReadStdin = true
			}
		} else {
			shouldReadStdin = true
		}
	}
	if shouldReadStdin && stdin != nil {
		b, err := io.ReadAll(stdin)
		if err != nil {
			return fmt.Errorf("read message from stdin: %w", err)
		}
		msg = strings.TrimSpace(string(b))
	}
	if msg == "" {
		return fmt.Errorf("message cannot be empty (pass as args or pipe via stdin)")
	}

	sender := strings.TrimSpace(*from)
	if sender == "" {
		sender = strings.TrimSpace(os.Getenv("DXH_SESSION_NAME"))
	}
	if sender == "" {
		sender = strings.TrimSpace(os.Getenv("DXH_TASK_ID"))
	}

	shouldWait := *wait && !*noWait
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	res, err := client.SendMessage(ctx, bridge.SendRequest{
		Session: target,
		From:    sender,
		Message: msg,
		Wait:    &shouldWait,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(out, res)
	}
	if !res.Waited {
		fmt.Fprintf(out, "Sent to %s (%s)\n", res.Session, res.Harness)
		return nil
	}
	if res.Reply != "" {
		fmt.Fprintln(out, res.Reply)
	}
	return nil
}

func runBridgeSpawn(client *bridge.Client, args []string, stdin io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("spawn", flag.ContinueOnError)
	name := fs.String("name", "", "Short descriptive name for the new session")
	topic := fs.String("topic", "", "HQ topic slug to create or link the session to")
	parent := fs.String("parent", "", "Parent session name or ID (defaults to $DXH_TASK_ID when set)")
	noParent := fs.Bool("no-parent", false, "Do not inherit $DXH_TASK_ID as parent session")
	cwd := fs.String("cwd", "", "Working directory (defaults to parent's cwd or current directory)")
	model := fs.String("model", "", "Optional model override")
	effort := fs.String("effort", "", "Optional reasoning effort override")
	wait := fs.Bool("wait", false, "Wait for the initial prompt reply before returning")
	timeout := fs.Duration("timeout", 5*time.Minute, "Timeout while waiting for reply")
	asJSON := fs.Bool("json", false, "Output raw JSON")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 1 {
		return fmt.Errorf("usage: dxh spawn <agy|codex|claude> [prompt...] [--name ...] [--parent ...] [--cwd ...] [--topic <slug>] [--wait] [--json]")
	}
	h, ok := core.ParseHarness(pos[0])
	if !ok {
		return fmt.Errorf("unknown harness %q (expected agy, codex, or claude)", pos[0])
	}

	prompt := strings.TrimSpace(strings.Join(pos[1:], " "))
	if prompt == "-" && stdin != nil {
		b, err := io.ReadAll(stdin)
		if err != nil {
			return fmt.Errorf("read prompt from stdin: %w", err)
		}
		prompt = strings.TrimSpace(string(b))
	}

	parentRef := strings.TrimSpace(*parent)
	parentFromEnv := false
	if parentRef == "" && !*noParent {
		parentRef = strings.TrimSpace(os.Getenv("DXH_TASK_ID"))
		parentFromEnv = parentRef != ""
	}
	dir := strings.TrimSpace(*cwd)
	if dir == "" && parentRef == "" {
		if wd, err := os.Getwd(); err == nil {
			dir = wd
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	res, err := client.SpawnSession(ctx, bridge.SpawnRequest{
		Name:          strings.TrimSpace(*name),
		Harness:       string(h),
		ParentSession: parentRef,
		Cwd:           dir,
		Model:         strings.TrimSpace(*model),
		Effort:        strings.TrimSpace(*effort),
		TopicSlug:     strings.TrimSpace(*topic),
		Prompt:        prompt,
		Wait:          *wait,
	})
	if err != nil {
		if parentFromEnv && strings.HasPrefix(err.Error(), "parent session:") {
			return fmt.Errorf("%w (parent defaulted from $DXH_TASK_ID; pass --parent <session> or --no-parent)", err)
		}
		return err
	}
	if *asJSON {
		return writePrettyJSON(out, res)
	}
	fmt.Fprintf(out, "Spawned %s (%s, id=%s, cwd=%s)\n", res.Name, res.Harness, res.ID, shortHomeDir(res.Cwd))
	if res.Reply != "" {
		fmt.Fprintf(out, "\n%s\n", res.Reply)
	}
	return nil
}
