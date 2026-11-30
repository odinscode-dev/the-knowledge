package links

import (
	"context"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
)

// DocRef names a document a link stands in.
type DocRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Link is one target with its check and the documents that name it.
type Link struct {
	Target
	Result
	Documents []DocRef `json:"documents"`
}

// Report is one check of every link an instance's documents name.
type Report struct {
	Instance  string `json:"instance"`
	BaseURL   string `json:"base_url"`
	TKVersion string `json:"tk_version"`
	ReadsAs   string `json:"reads_as"`
	Role      string `json:"role"`
	// Documents counts the documents read, WithLinks those naming at least one target.
	Documents       int           `json:"documents"`
	WithLinks       int           `json:"with_links"`
	StartedAt       time.Time     `json:"started_at"`
	DurationSeconds float64       `json:"duration_seconds"`
	Counts          map[Class]int `json:"counts"`
	Links           []Link        `json:"links"`
}

// Findings are the links to fix, broken first.
func (r Report) Findings() []Link {
	order := []Class{ClassBroken, ClassServerError, ClassUnreachable, ClassMoved}
	var out []Link
	for _, class := range order {
		for _, l := range r.Links {
			if l.Class == class {
				out = append(out, l)
			}
		}
	}
	return out
}

// retryAfter is how long a link that failed for a passing reason (a timeout, a 5xx) waits for
// its second and last try.
const retryAfter = 5 * time.Second

// Scan reads every document the token may see, pulls the links from their texts and checks
// each distinct target once, sequentially.
func Scan(ctx context.Context, c *tk.Client, checker *Checker) (Report, error) {
	started := time.Now()
	me, err := c.Me(ctx)
	if err != nil {
		return Report{}, err
	}
	version, err := c.Version(ctx)
	if err != nil {
		return Report{}, err
	}
	list, err := c.Documents(ctx)
	if err != nil {
		return Report{}, err
	}
	report := Report{
		Instance: c.Instance(), BaseURL: c.BaseURL(), TKVersion: version, ReadsAs: me.UserID, Role: me.Role,
		Documents: len(list), StartedAt: started.UTC(), Counts: map[Class]int{}, Links: []Link{},
	}
	index := map[string]int{}
	for _, d := range list {
		detail, err := c.Document(ctx, d.DocumentID)
		if tk.IsNotFound(err) {
			continue // gone since the list was read
		}
		if err != nil {
			return Report{}, err
		}
		text := ""
		if detail.Text != nil {
			text = *detail.Text
		} else {
			parts := make([]string, 0, len(detail.Chunks))
			for _, ch := range detail.Chunks {
				parts = append(parts, ch.Content)
			}
			text = strings.Join(parts, "\n")
		}
		targets := Extract(text)
		if len(targets) > 0 {
			report.WithLinks++
		}
		for _, t := range targets {
			key := string(t.Kind) + " " + strings.ToLower(t.Value)
			i, ok := index[key]
			if !ok {
				i = len(report.Links)
				index[key] = i
				report.Links = append(report.Links, Link{Target: t})
			}
			report.Links[i].Documents = append(report.Links[i].Documents, DocRef{ID: d.DocumentID, Title: d.Title})
		}
	}
	// Take the hosts in turn, so the pause per host rarely holds the run up.
	report.Links = interleave(report.Links)
	for i := range report.Links {
		l := &report.Links[i]
		l.Result = check(ctx, checker, l.Target)
		if l.Class == ClassUnreachable || l.Class == ClassServerError {
			if err := checker.sleep(ctx, retryAfter); err != nil {
				return Report{}, err
			}
			l.Result = check(ctx, checker, l.Target)
		}
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		report.Counts[l.Class]++
	}
	report.DurationSeconds = math.Round(time.Since(started).Seconds()*10) / 10
	return report, nil
}

func check(ctx context.Context, checker *Checker, t Target) Result {
	if t.Kind == KindDOI {
		return checker.CheckDOI(ctx, t.Value)
	}
	return checker.CheckURL(ctx, t.Value)
}

// interleave orders the links round-robin by host (all DOIs share the resolver's host), each
// host's links in their first-seen order.
func interleave(links []Link) []Link {
	var hosts []string
	byHost := map[string][]Link{}
	for _, l := range links {
		h := "doi.org"
		if l.Kind == KindURL {
			if u, err := url.Parse(l.Value); err == nil {
				h = strings.ToLower(u.Host)
			}
		}
		if _, ok := byHost[h]; !ok {
			hosts = append(hosts, h)
		}
		byHost[h] = append(byHost[h], l)
	}
	out := make([]Link, 0, len(links))
	for len(out) < len(links) {
		for _, h := range hosts {
			if q := byHost[h]; len(q) > 0 {
				out = append(out, q[0])
				byHost[h] = q[1:]
			}
		}
	}
	return out
}
