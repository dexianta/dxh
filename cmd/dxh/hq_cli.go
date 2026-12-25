package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/bridge"
	"github.com/dexianta/dxh/internal/core"
)

const hqUsage = `Usage:
  dxh hq index
  dxh hq topics [--status active|blocked|parked|done|all]
  dxh hq topic set <slug> [--title "..."] [--status active|blocked|parked|done]
      [--summary "..."] [--next "..."] [--decision "..."] [--question "..."]
      [--ref "..."] [--keyword "..."] [--task <id>]
  dxh hq show <slug>
  dxh hq search <query> [--limit N]
  dxh hq log <slug> "<summary>" [--kind milestone|decision|note|handoff] [--details "..."]

All commands accept --cwd <dir> and --json. Use - as the log slug for a general entry.`

func runBridgeHQ(client *bridge.Client, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		fmt.Fprintln(out, hqUsage)
		return nil
	}
	command, args := args[0], args[1:]
	if command == "topic" && len(args) > 0 && args[0] == "set" {
		command, args = "topic set", args[1:]
	}

	fs := flag.NewFlagSet("hq "+command, flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprintln(out, hqUsage) }
	cwd := fs.String("cwd", "", "Project directory")
	asJSON := fs.Bool("json", false, "Output JSON")
	var patch core.HQTopicPatch
	var status string
	var limit int
	var entry core.HQTopicEntry
	switch command {
	case "index", "show":
	case "topics", "topic set":
		fs.StringVar(&status, "status", "", "Topic status")
		if command == "topic set" {
			for _, field := range []struct {
				flag string
				dst  **string
			}{{"title", &patch.Title}, {"summary", &patch.Summary}, {"next", &patch.NextStep}} {
				fs.Func(field.flag, "Set topic "+field.flag, func(s string) error {
					*field.dst = &s
					return nil
				})
			}
			for _, field := range []struct {
				flag string
				dst  *[]string
			}{{"decision", &patch.AddDecisions}, {"question", &patch.AddQuestions}, {"ref", &patch.AddRefs}, {"keyword", &patch.AddKeywords}, {"task", &patch.LinkTaskIDs}} {
				fs.Func(field.flag, "Append "+field.flag+" (repeatable)", func(value string) error {
					*field.dst = append(*field.dst, value)
					return nil
				})
			}
		}
	case "search":
		fs.IntVar(&limit, "limit", 20, "Maximum topic hits")
	case "log":
		fs.StringVar(&entry.Kind, "kind", "note", "Ledger entry kind")
		fs.StringVar(&entry.Details, "details", "", "Additional details")
	default:
		return fmt.Errorf("unknown HQ command %q\n%s", command, hqUsage)
	}
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	pos := fs.Args()
	dir := strings.TrimSpace(*cwd)
	if dir != "" {
		var err error
		dir, err = filepath.Abs(core.ExpandHome(dir))
		if err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	switch command {
	case "index":
		if len(pos) != 0 {
			return fmt.Errorf("usage: dxh hq index [--cwd <dir>] [--json]")
		}
		result, err := client.HQIndex(ctx, dir)
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, result)
		}
		if result.Index == "" {
			fmt.Fprintln(out, "No HQ topics")
		} else {
			fmt.Fprintln(out, result.Index)
		}
	case "topics":
		if len(pos) != 0 {
			return fmt.Errorf("usage: dxh hq topics [--status <status>] [--cwd <dir>] [--json]")
		}
		topics, err := client.HQTopics(ctx, dir, status)
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, topics)
		}
		for _, t := range topics {
			printHQTopicLine(out, t)
		}
	case "topic set":
		if len(pos) != 1 {
			return fmt.Errorf("usage: dxh hq topic set <slug> [flags]")
		}
		patch.ProjectRoot, patch.Slug = dir, pos[0]
		if status != "" {
			value, ok := core.ParseHQTopicStatus(status)
			if !ok {
				return fmt.Errorf("invalid HQ topic status %q", status)
			}
			patch.Status = &value
		}
		topic, err := client.HQTopicSet(ctx, patch)
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, topic)
		}
		printHQTopicLine(out, topic)
	case "show":
		if len(pos) != 1 {
			return fmt.Errorf("usage: dxh hq show <slug> [--cwd <dir>] [--json]")
		}
		result, err := client.HQShow(ctx, dir, pos[0])
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, result)
		}
		printHQTopic(out, result.Topic)
		for _, e := range result.Entries {
			printHQEntry(out, e)
		}
	case "search":
		if len(pos) == 0 || limit < 1 {
			return fmt.Errorf("usage: dxh hq search <query> [--limit N] [--cwd <dir>] [--json]")
		}
		hits, err := client.HQSearch(ctx, dir, strings.Join(pos, " "), limit)
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, hits)
		}
		for _, hit := range hits {
			printHQTopicLine(out, hit.Topic)
			for _, e := range hit.Entries {
				printHQEntry(out, e)
			}
		}
	case "log":
		if len(pos) < 2 {
			return fmt.Errorf("usage: dxh hq log <slug> \"<summary>\" [flags]")
		}
		switch entry.Kind {
		case "milestone", "decision", "note", "handoff":
		default:
			return fmt.Errorf("invalid HQ log kind %q", entry.Kind)
		}
		entry.ProjectRoot, entry.Summary = dir, strings.Join(pos[1:], " ")
		if pos[0] != "-" {
			entry.TopicSlug = pos[0]
		}
		result, err := client.HQLog(ctx, entry)
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, result)
		}
		printHQEntry(out, result)
	}
	return nil
}

func printHQTopicLine(out io.Writer, topic core.HQTopic) {
	if topic.Slug == "" {
		fmt.Fprintln(out, topic.Title)
		return
	}
	fmt.Fprintf(out, "[%s] %s — %s\n", topic.Status, topic.Slug, topic.Title)
}

func printHQTopic(out io.Writer, topic core.HQTopic) {
	printHQTopicLine(out, topic)
	if topic.Summary != "" {
		fmt.Fprintln(out, topic.Summary)
	}
	for _, field := range []struct {
		label  string
		values []string
	}{
		{"Next", []string{topic.NextStep}}, {"Decision", topic.Decisions}, {"Open question", topic.OpenQuestions},
		{"Ref", topic.Refs}, {"Keyword", topic.Keywords}, {"Task", topic.TaskIDs},
	} {
		for _, value := range field.values {
			if value != "" {
				fmt.Fprintf(out, "  %s  %s\n", field.label, value)
			}
		}
	}
}

func printHQEntry(out io.Writer, entry core.HQTopicEntry) {
	fmt.Fprintf(out, "  %s [%s] %s", entry.CreatedAt.Format(time.DateOnly), entry.Kind, entry.Summary)
	if entry.Actor != "" {
		fmt.Fprintf(out, " — %s", entry.Actor)
	}
	fmt.Fprintln(out)
	if entry.Details != "" {
		fmt.Fprintf(out, "    %s\n", entry.Details)
	}
}
