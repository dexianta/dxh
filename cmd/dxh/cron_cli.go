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
	"github.com/dexianta/dxh/internal/cron"
)

const cronUsage = `Usage:
  dxh cron [list] [--project <dir> | --all]
  dxh cron add "<schedule>" "<prompt>" --harness agy|codex|claude [settings]
  dxh cron edit <job> [settings]
  dxh cron enable|disable|run|rm <job>
  dxh cron history <job> [--limit N]

A job is named by its ID, or by its name if only one job has it. All commands accept --json.

Schedules (quote them):
  "0 9 * * 1-5"         minute hour day month weekday; names (MON-FRI, JAN), lists, ranges, */15
  "0 9 * * *; 30 14 * * *; 0 19 * * *"   multiple schedules on one job (or repeat --schedule)
  @hourly @daily @weekly @monthly @yearly
  "every 30m"           an interval of at least 1m
  "2026-01-31 09:00"    once (or RFC 3339)

Settings:
  --name <name>         Names the job and the sessions it starts
  --schedule, --prompt  In place of the arguments of add; to change them in edit (- reads stdin)
  --harness, --model, --effort <value>
  --permission auto|ask
  --cwd <dir>           Working directory (add: the current one)
  --project <dir>       Project it is listed under (the working directory's)
  --tz <zone>           Timezone such as Europe/Berlin (this machine's)
  --topic <slug>        Link its sessions to a project topic
  --session reuse|fresh Keep using one session across runs (default), or start a new one each run
  --session-id <id>     Reuse this existing session
  --overlap skip|queue  While the previous run is still going: skip (default) or run anyway
  --once                Run only at the next scheduled time (edit: --once=false undoes it)
  --disabled            Add it turned off

Jobs run in the dxh server, which stays up while any are on.`

func runBridgeCron(client *bridge.Client, args []string, stdin io.Reader, out io.Writer) error {
	command := "list"
	if len(args) > 0 {
		if args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
			fmt.Fprintln(out, cronUsage)
			return nil
		}
		if !strings.HasPrefix(args[0], "-") {
			command, args = args[0], args[1:]
		}
	}

	fs := flag.NewFlagSet("cron "+command, flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprintln(out, cronUsage) }
	asJSON := fs.Bool("json", false, "Output JSON")
	var input core.CronJobInput
	var project string
	var all bool
	var limit int
	switch command {
	case "list", "ls":
		command = "list"
		fs.StringVar(&project, "project", "", "Project directory")
		fs.BoolVar(&all, "all", false, "Every project's jobs")
	case "add", "edit":
		cronInputFlags(fs, &input, command == "add")
	case "history":
		fs.IntVar(&limit, "limit", 20, "Maximum runs (0: all kept)")
	case "enable", "disable", "run", "rm":
	default:
		return fmt.Errorf("unknown cron command %q\n%s", command, cronUsage)
	}
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	pos := fs.Args()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if command == "list" {
		if len(pos) != 0 || all && project != "" {
			return fmt.Errorf("usage: dxh cron list [--project <dir> | --all] [--json]")
		}
		dir, err := absDir(project)
		if err != nil {
			return err
		}
		jobs, err := client.CronList(ctx, dir, all)
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, jobs)
		}
		printCronJobs(out, jobs, all)
		return nil
	}

	if command == "add" {
		if len(pos) > 0 && input.Schedule == nil {
			input.Schedule, pos = &pos[0], pos[1:]
		}
		if len(pos) > 0 && input.Prompt == nil {
			prompt := strings.Join(pos, " ")
			input.Prompt, pos = &prompt, nil
		}
		if input.Schedule == nil || input.Prompt == nil || len(pos) > 0 {
			return fmt.Errorf("usage: dxh cron add \"<schedule>\" \"<prompt>\" --harness agy|codex|claude [settings] (see dxh cron --help)")
		}
	} else if len(pos) != 1 {
		return fmt.Errorf("usage: dxh cron %s <job> [flags] (see dxh cron --help)", command)
	}
	if input.Prompt != nil && strings.TrimSpace(*input.Prompt) == "-" && stdin != nil {
		b, err := io.ReadAll(stdin)
		if err != nil {
			return fmt.Errorf("read prompt from stdin: %w", err)
		}
		prompt := string(b)
		input.Prompt = &prompt
	}

	var job core.CronJob
	var err error
	done := ""
	switch command {
	case "add":
		job, err = client.CronAdd(ctx, input)
		done = "Added"
	case "edit":
		if input == (core.CronJobInput{}) {
			return fmt.Errorf("nothing to change: pass the settings to edit (see dxh cron --help)")
		}
		job, err = client.CronUpdate(ctx, pos[0], input)
		done = "Updated"
	case "enable", "disable":
		job, err = client.CronSetEnabled(ctx, pos[0], command == "enable")
		done = "Turned " + map[bool]string{true: "on", false: "off"}[command == "enable"]
	case "rm":
		job, err = client.CronDelete(ctx, pos[0])
		done = "Deleted"
	case "run":
		run, err := client.CronRun(ctx, pos[0])
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, run)
		}
		if run.Status == core.CronRunSkipped {
			fmt.Fprintf(out, "Skipped: %s\n", run.Error)
			return nil
		}
		fmt.Fprintf(out, "Started in session %s (read it with: dxh read %s)\n", run.TaskID, run.TaskID)
		return nil
	case "history":
		res, err := client.CronHistory(ctx, pos[0], limit)
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(out, res)
		}
		printCronHistory(out, res)
		return nil
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(out, job)
	}
	fmt.Fprintf(out, "%s %s (%s): %s", done, job.Name, job.ID, cronSchedule(job))
	if command != "rm" {
		fmt.Fprintf(out, ", next run: %s", cronNext(job))
	}
	fmt.Fprintln(out)
	return nil
}

// cronInputFlags defines the settings of a job; the ones not given stay nil.
func cronInputFlags(fs *flag.FlagSet, in *core.CronJobInput, add bool) {
	text := func(name, usage string, dst **string) {
		fs.Func(name, usage, func(s string) error {
			*dst = &s
			return nil
		})
	}
	dir := func(name, usage string, dst **string) {
		fs.Func(name, usage, func(s string) error {
			abs, err := absDir(s)
			if err == nil && abs != "" {
				*dst = &abs
			}
			return err
		})
	}
	text("name", "Job name", &in.Name)
	var schedules []string
	fs.Func("schedule", "When to run (repeatable, or separate with ';')", func(s string) error {
		schedules = append(schedules, s)
		joined := strings.Join(schedules, "; ")
		in.Schedule = &joined
		return nil
	})
	text("prompt", "What to ask the agent", &in.Prompt)
	text("model", "Model override", &in.Model)
	text("effort", "Reasoning effort override", &in.Effort)
	text("tz", "Timezone", &in.Timezone)
	text("topic", "Topic slug", &in.TopicSlug)
	text("session-id", "Existing session to reuse", &in.ReuseTaskID)
	dir("cwd", "Working directory", &in.Cwd)
	dir("project", "Project directory", &in.ProjectRoot)
	fs.Func("harness", "agy, codex, or claude", func(s string) error {
		h, ok := core.ParseHarness(s)
		if !ok {
			return fmt.Errorf("expected agy, codex, or claude")
		}
		in.Harness = &h
		return nil
	})
	fs.Func("permission", "auto or ask", func(s string) error {
		mode := core.PermissionMode(s)
		in.Permission = &mode
		return nil
	})
	fs.Func("session", "fresh or reuse", func(s string) error {
		mode := core.CronSessionMode(s)
		in.SessionMode = &mode
		return nil
	})
	fs.Func("overlap", "skip or queue", func(s string) error {
		policy := core.CronOverlapPolicy(s)
		in.OverlapPolicy = &policy
		return nil
	})
	fs.BoolFunc("once", "Run once", func(s string) error {
		once := s != "false"
		in.OneShot = &once
		return nil
	})
	if add {
		fs.BoolFunc("disabled", "Add it turned off", func(s string) error {
			enabled := s == "false"
			in.Enabled = &enabled
			return nil
		})
	}
}

// absDir makes a directory given on the command line absolute; "" stays "".
func absDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", nil
	}
	return filepath.Abs(core.ExpandHome(dir))
}

func cronSchedule(job core.CronJob) string {
	s := cron.Describe(job.Schedule)
	if job.OneShot && !strings.HasPrefix(s, "Once") {
		s += " (once)"
	}
	if job.Timezone != "" {
		s += " " + job.Timezone
	}
	return s
}

func cronNext(job core.CronJob) string {
	switch {
	case !job.Enabled:
		return "off"
	case job.NextRunAt.IsZero():
		return "-"
	}
	return cronTime(job.NextRunAt)
}

func cronTime(t time.Time) string { return t.Local().Format("Mon Jan 2 15:04") }

func printCronJobs(out io.Writer, jobs []core.CronJob, all bool) {
	if len(jobs) == 0 {
		if all {
			fmt.Fprintln(out, "No scheduled jobs.")
		} else {
			fmt.Fprintln(out, "No scheduled jobs in this project (--all lists every project's).")
		}
		return
	}
	fmt.Fprintf(out, "%-15s %-24s %-7s %-30s %-17s %s\n", "ID", "NAME", "HARNESS", "SCHEDULE", "NEXT", "LAST")
	for _, job := range jobs {
		last := "-"
		if job.LastRunStatus != "" {
			last = fmt.Sprintf("%s, %s", job.LastRunStatus, cronTime(job.LastRunAt))
		}
		if all {
			last += "  " + shortHomeDir(job.ProjectRoot)
		}
		fmt.Fprintf(out, "%-15s %-24s %-7s %-30s %-17s %s\n", job.ID, core.OneLine(job.Name, 24), job.Harness,
			core.OneLine(cronSchedule(job), 30), cronNext(job), last)
	}
}

func printCronHistory(out io.Writer, res bridge.CronHistoryResponse) {
	fmt.Fprintf(out, "%s (%s): %s, next run: %s\n", res.Job.Name, res.Job.ID, cronSchedule(res.Job), cronNext(res.Job))
	if len(res.Runs) == 0 {
		fmt.Fprintln(out, "No runs yet.")
		return
	}
	for _, run := range res.Runs {
		took := ""
		if d := run.FinishedAt.Sub(run.StartedAt).Round(time.Second); !run.FinishedAt.IsZero() && d > 0 {
			took = " in " + d.String()
		}
		fmt.Fprintf(out, "  %s  %-9s %s%s", cronTime(run.StartedAt), run.Status, run.Trigger, took)
		if run.TaskID != "" {
			fmt.Fprintf(out, "  %s", run.TaskID)
		}
		fmt.Fprintln(out)
		for _, text := range []string{run.Error, run.Summary} {
			if text != "" {
				fmt.Fprintf(out, "    %s\n", text)
			}
		}
	}
}
