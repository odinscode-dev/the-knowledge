package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// writeCuratorReport answers the report as the API's JSON, or as a file to save: format=json
// is the same JSON as an attachment, format=markdown a readable list (the curator export).
func writeCuratorReport(w http.ResponseWriter, format string, report curatorReport) {
	stamp := time.Now().UTC().Format("2006-01-02")
	switch format {
	case "json":
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="curator-%s.json"`, stamp))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	case "markdown":
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="curator-%s.md"`, stamp))
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(curatorMarkdown(report)))
	default:
		writeJSON(w, http.StatusOK, report)
	}
}

// curatorMarkdown renders the report as a list to read or keep: the open findings by
// severity, then what the last run resolved and what is muted. Kinds appear by their ids, the
// same names the API and the MCP tool use.
func curatorMarkdown(r curatorReport) string {
	var b strings.Builder
	b.WriteString("# Curator report\n\n")
	if !r.Enabled {
		b.WriteString("The curator is switched off.\n")
		return b.String()
	}
	if r.LastRun == nil {
		b.WriteString("No run yet.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "Last run: %s", r.LastRun.StartedAt.UTC().Format(time.RFC3339))
	if r.LastRun.Error != "" {
		fmt.Fprintf(&b, " (failed: %s)", r.LastRun.Error)
	}
	fmt.Fprintf(&b, "\n\nOpen findings: %d; muted: %d.\n", r.Total, r.Muted)

	severity := ""
	for _, f := range r.Findings {
		if string(f.Severity) != severity {
			severity = string(f.Severity)
			fmt.Fprintf(&b, "\n## %s\n\n", severity)
		}
		mark := ""
		if f.New {
			mark = " (new)"
		}
		fmt.Fprintf(&b, "- `%s` %s%s%s\n", f.Kind, markdownTitle(f.Title, f.DocumentID), markdownDetail(f.Detail), mark)
	}
	if len(r.Findings) < r.Total {
		fmt.Fprintf(&b, "\n%d more not listed.\n", r.Total-len(r.Findings))
	}
	if len(r.Resolved) > 0 {
		b.WriteString("\n## Resolved in the last run\n\n")
		for _, f := range r.Resolved {
			fmt.Fprintf(&b, "- `%s` %s\n", f.Kind, markdownTitle(f.Title, f.DocumentID))
		}
	}
	if len(r.Mutes) > 0 {
		b.WriteString("\n## Muted\n\n")
		for _, m := range r.Mutes {
			fmt.Fprintf(&b, "- `%s` %s until %s by %s: %s\n", m.Kind, markdownTitle(m.Title, m.DocumentID),
				m.Until.UTC().Format("2006-01-02"), m.MutedByName, m.Reason)
		}
	}
	return b.String()
}

func markdownTitle(title, id string) string {
	if title == "" {
		return fmt.Sprintf("(document %s)", id)
	}
	return fmt.Sprintf("%s (%s)", title, id)
}

// markdownDetail renders a finding's numbers as "key value" pairs, in a fixed order.
func markdownDetail(raw json.RawMessage) string {
	var d map[string]any
	if json.Unmarshal(raw, &d) != nil || len(d) == 0 {
		return ""
	}
	parts := []string{}
	for _, k := range []string{"chars", "chunks", "at_limit", "heading_only", "torn", "valid_until", "since"} {
		if v, ok := d[k]; ok {
			parts = append(parts, fmt.Sprintf("%s %v", k, v))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " — " + strings.Join(parts, ", ")
}
