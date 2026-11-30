// censor checks a TK instance from the outside: does the search
// find the right documents for a fixed list of real questions, and do the documents' external
// links still work. It reads as a person does, with a personal access token, and never writes.
//
//	censor docs               read the whole list of documents the token may see and count it
//	censor eval check FILE    check the gold set FILE: is every expected document still an
//	                          answer (exit 2 when not)
//	censor eval run [-out DIR] [-holdout] FILE
//	                          ask every question of FILE, measure recall, MRR, false positives
//	                          and latency, store the result as JSON in DIR (censor/runs)
//	censor eval diff A B      compare two stored runs question by question (needs no
//	                          instance, it reads the files)
//	censor links [-out DIR]   check every external URL and DOI the documents name, from this
//	                          machine; store the report in DIR (censor/runs), exit 2 on findings
//
// The instance is named on every call, so results of the book TK and of production never mix:
//
//	CENSOR_TOKEN=ks_... censor -instance prod -url https://knowledge docs
//
// The token comes from the environment only, never from a flag, so it stays out of the shell
// history. Give the censor a token limited to read.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/censor/eval"
	"github.com/odinscode-dev/the-knowledge/internal/censor/gold"
	"github.com/odinscode-dev/the-knowledge/internal/censor/links"
	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
)

// errFindings ends a run that worked and found something to fix: exit status 2, so a script
// tells it from a failure (1).
var errFindings = errors.New("findings")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout)
	switch {
	case errors.Is(err, errFindings):
		os.Exit(2)
	case err != nil:
		fmt.Fprintln(os.Stderr, "censor:", err)
		os.Exit(1)
	}
}

const usage = `usage: CENSOR_TOKEN=... censor -instance NAME -url URL COMMAND

commands:
  docs               read the whole list of documents the token may see and count it
  eval check FILE    check the gold set FILE against the instance (exit 2 on findings)
  eval run [-out DIR] [-holdout] FILE
                     measure the search with the gold set FILE, store the result in DIR
                     (default censor/runs); -holdout includes the questions kept back
  eval diff A B      compare two stored runs, question by question (no -instance needed)
  links [-out DIR]   check the external URLs and DOIs of all documents (exit 2 on findings)`

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	flags := flag.NewFlagSet("censor", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	instance := flags.String("instance", "", "name of the instance (prod, book, ...)")
	baseURL := flags.String("url", "", "where the instance answers, e.g. https://knowledge")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%w\n%s", err, usage)
	}
	if flags.NArg() == 0 {
		return errors.New(usage)
	}
	// Comparing two stored runs reads files only.
	if command := flags.Args(); len(command) == 4 && command[0] == "eval" && command[1] == "diff" {
		return evalDiff(command[2], command[3], out)
	}
	client, err := tk.New(tk.Config{Instance: *instance, BaseURL: *baseURL, Token: getenv("CENSOR_TOKEN")})
	if err != nil {
		return fmt.Errorf("%w\n%s", err, usage)
	}
	switch command := flags.Args(); {
	case len(command) == 1 && command[0] == "docs":
		return docs(ctx, client, out)
	case len(command) == 3 && command[0] == "eval" && command[1] == "check":
		return evalCheck(ctx, client, command[2], out)
	case len(command) >= 3 && command[0] == "eval" && command[1] == "run":
		return evalRun(ctx, client, command[2:], out)
	case len(command) >= 1 && command[0] == "links":
		return checkLinks(ctx, client, command[1:], out)
	default:
		return fmt.Errorf("unknown command %q\n%s", strings.Join(command, " "), usage)
	}
}

// docs reads the full document list once: the proof that the client reaches the instance,
// reads as whom it should and gets every page.
func docs(ctx context.Context, c *tk.Client, out io.Writer) error {
	started := time.Now()
	me, err := c.Me(ctx)
	if err != nil {
		return err
	}
	list, err := c.Documents(ctx)
	if err != nil {
		return err
	}
	byStatus := map[string]int{}
	invalid, expired := 0, 0
	for _, d := range list {
		byStatus[d.Status]++
		if !d.Valid {
			invalid++
		}
		if d.Expired {
			expired++
		}
	}
	fmt.Fprintf(out, "instance  %s (%s)\n", c.Instance(), c.BaseURL())
	fmt.Fprintf(out, "reads as  %s, role %s\n", me.UserID, me.Role)
	fmt.Fprintf(out, "documents %d\n", len(list))
	statuses := make([]string, 0, len(byStatus))
	for s := range byStatus {
		statuses = append(statuses, s)
	}
	slices.Sort(statuses)
	for _, s := range statuses {
		fmt.Fprintf(out, "  %-9s %d\n", s, byStatus[s])
	}
	fmt.Fprintf(out, "  invalid   %d\n  expired   %d\n", invalid, expired)
	fmt.Fprintf(out, "took      %s\n", time.Since(started).Round(time.Millisecond))
	return nil
}

// evalCheck checks a gold set against the instance and prints the questions whose documents
// are not all fine: orphaned (the gold set needs fixing) apart from not visible (the token's
// view).
func evalCheck(ctx context.Context, c *tk.Client, path string, out io.Writer) error {
	set, err := gold.Load(path)
	if err != nil {
		return err
	}
	report, err := eval.Check(ctx, c, set, time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "instance  %s (%s)\n", report.Instance, report.BaseURL)
	fmt.Fprintf(out, "reads as  %s, role %s\n", report.ReadsAs, report.Role)
	if !report.SeesAll {
		fmt.Fprintln(out, "          (not admin or supervisor: a gone document shows as not visible)")
	}
	fmt.Fprintf(out, "gold set  %s: %d questions, %d documents\n", path, report.Questions, report.Documents)
	if report.Clean() {
		fmt.Fprintln(out, "every expected document is an answer")
		return nil
	}
	fmt.Fprintf(out, "%d questions to look at:\n", len(report.Problems))
	for _, q := range report.Problems {
		fmt.Fprintf(out, "  %s: %s\n", q.ID, q.State)
		for _, d := range q.Documents {
			line := fmt.Sprintf("    %s %s", d.ID, d.State)
			if d.Title != "" {
				line += fmt.Sprintf(" „%s“", d.Title)
			}
			if d.Detail != "" {
				line += " (" + d.Detail + ")"
			}
			fmt.Fprintln(out, line)
		}
	}
	return errFindings
}

// evalRun measures the search with a gold set and stores the result.
func evalRun(ctx context.Context, c *tk.Client, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("eval run", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("out", filepath.Join("censor", "runs"), "where the result is stored")
	holdout := flags.Bool("holdout", false, "include the questions kept back (for a release)")
	if err := flags.Parse(args); err != nil || flags.NArg() != 1 {
		return fmt.Errorf("eval run [-out DIR] [-holdout] FILE\n%s", usage)
	}
	path := flags.Arg(0)
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	set, err := gold.Parse(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	cfg := eval.DefaultRunConfig()
	cfg.Holdout = *holdout
	result, err := eval.Run(ctx, c, set, path, raw, cfg, censorVersion())
	if err != nil {
		return err
	}
	file := filepath.Join(*dir, fmt.Sprintf("%s-%s.json", result.Instance, result.StartedAt.Format("20060102T150405Z")))
	if err := writeJSON(*dir, file, result); err != nil {
		return err
	}
	printRun(out, result, file)
	return nil
}

func printRun(out io.Writer, r eval.RunResult, file string) {
	fmt.Fprintf(out, "instance  %s (%s), TK %s, censor %s\n", r.Instance, r.BaseURL, r.TKVersion, r.CensorVersion)
	fmt.Fprintf(out, "ranking   %s\n", eval.SearchLabel(r.Search))
	fmt.Fprintf(out, "reads as  %s, role %s\n", r.ReadsAs, r.Role)
	fmt.Fprintf(out, "gold set  %s (sha256 %s)\n", r.GoldSet, r.GoldSetSHA256[:12])
	fmt.Fprintf(out, "skipped   %d orphaned, %d not visible, %d held back\n", r.Orphaned, r.NotVisible, r.HeldBack)
	fmt.Fprintf(out, "took      %.1f s\n\n", r.DurationSeconds)
	fmt.Fprintf(out, "%-9s %4s  %5s %5s %6s %5s   %4s %3s  %8s %8s\n", "", "n", "R@1", "R@3", "R@10", "MRR", "none", "FP", "median", "p95")
	row := func(name string, m eval.Metrics) {
		fmt.Fprintf(out, "%-9s %4d  %5.2f %5.2f %6.2f %5.2f   %4d %3d  %6.0fms %6.0fms\n", name, m.Questions,
			m.Recall1, m.Recall3, m.Recall10, m.MRR, m.NoneQuestions, m.FalsePositives, m.LatencyMedianMS, m.LatencyP95MS)
	}
	row("all", r.Overall)
	for _, c := range gold.Categories {
		if m, ok := r.ByCategory[c]; ok {
			row(c, m)
		}
	}
	fmt.Fprintf(out, "\nstored    %s\n", file)
}

// censorVersion is the commit this censor was built from, as Go records it.
func censorVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	var revision string
	modified := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if revision == "" {
		return "unknown"
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if modified {
		revision += "-dirty"
	}
	return revision
}

// evalDiff compares two stored runs and prints what changed. It is a report: worse questions
// do not change the exit status, so a script may show it but never stop on it.
func evalDiff(pathA, pathB string, out io.Writer) error {
	a, err := eval.LoadRun(pathA)
	if err != nil {
		return err
	}
	b, err := eval.LoadRun(pathB)
	if err != nil {
		return err
	}
	d := eval.Compare(a, b)
	fmt.Fprintf(out, "A  %s, TK %s, %s, %s\n", a.Instance, a.TKVersion, a.StartedAt.Format("2006-01-02 15:04Z"), eval.SearchLabel(a.Search))
	fmt.Fprintf(out, "B  %s, TK %s, %s, %s\n", b.Instance, b.TKVersion, b.StartedAt.Format("2006-01-02 15:04Z"), eval.SearchLabel(b.Search))
	for _, w := range d.Warnings {
		fmt.Fprintf(out, "!  %s\n", w)
	}
	fmt.Fprintf(out, "\n%-9s %9s %13s %13s %13s %13s %9s\n", "", "n", "R@1", "R@3", "R@10", "MRR", "FP")
	row := func(name string, ma, mb eval.Metrics) {
		pair := func(x, y float64) string { return fmt.Sprintf("%.2f→%.2f", x, y) }
		fmt.Fprintf(out, "%-9s %4d→%-4d %13s %13s %13s %13s %4d→%-4d\n", name, ma.Questions, mb.Questions,
			pair(ma.Recall1, mb.Recall1), pair(ma.Recall3, mb.Recall3), pair(ma.Recall10, mb.Recall10),
			pair(ma.MRR, mb.MRR), ma.FalsePositives, mb.FalsePositives)
	}
	row("all", a.Overall, b.Overall)
	for _, c := range gold.Categories {
		ma, okA := a.ByCategory[c]
		mb, okB := b.ByCategory[c]
		if okA || okB {
			row(c, ma, mb)
		}
	}
	fmt.Fprintf(out, "\nper question: %d better, %d worse, %d same, %d not comparable\n", d.Better, d.Worse, d.Same, d.Skipped)
	for _, q := range d.Changed() {
		if q.ExpectNone {
			fmt.Fprintf(out, "  %-6s %-28s false positive %v → %v\n", q.Change, q.ID, q.FalsePositiveA, q.FalsePositiveB)
			continue
		}
		fmt.Fprintf(out, "  %-6s %-28s rank %s → %s\n", q.Change, q.ID, rankText(q.RankA), rankText(q.RankB))
	}
	return nil
}

func rankText(r int) string {
	if r == 0 {
		return "–"
	}
	return fmt.Sprint(r)
}

// checkLinks checks the external links of all documents and stores the report.
func checkLinks(ctx context.Context, c *tk.Client, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("links", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("out", filepath.Join("censor", "runs"), "where the report is stored")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return fmt.Errorf("links [-out DIR]\n%s", usage)
	}
	report, err := links.Scan(ctx, c, links.NewChecker())
	if err != nil {
		return err
	}
	file := filepath.Join(*dir, fmt.Sprintf("links-%s-%s.json", report.Instance, report.StartedAt.Format("20060102T150405Z")))
	if err := writeJSON(*dir, file, report); err != nil {
		return err
	}
	fmt.Fprintf(out, "instance  %s (%s), TK %s\n", report.Instance, report.BaseURL, report.TKVersion)
	fmt.Fprintf(out, "documents %d read, %d with links; %d distinct targets in %.0f s\n",
		report.Documents, report.WithLinks, len(report.Links), report.DurationSeconds)
	for _, class := range []links.Class{links.ClassOK, links.ClassMoved, links.ClassBroken, links.ClassServerError,
		links.ClassUnreachable, links.ClassRestricted, links.ClassInternal} {
		fmt.Fprintf(out, "  %-13s %d\n", class, report.Counts[class])
	}
	findings := report.Findings()
	for _, l := range findings {
		detail := ""
		switch {
		case l.Error != "":
			detail = l.Error
		case l.Status != 0:
			detail = fmt.Sprint(l.Status)
		}
		if l.Final != "" {
			detail += " → " + l.Final
		}
		fmt.Fprintf(out, "  %-12s %s (%s)\n", l.Class, l.Value, strings.TrimSpace(detail))
		for _, d := range l.Documents {
			fmt.Fprintf(out, "               in „%s“ %s\n", d.Title, d.ID)
		}
	}
	fmt.Fprintf(out, "stored    %s\n", file)
	if len(findings) > 0 {
		return errFindings
	}
	return nil
}

// writeJSON stores v indented in file, creating dir.
func writeJSON(dir, file string, v any) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(file, append(encoded, '\n'), 0o644)
}
