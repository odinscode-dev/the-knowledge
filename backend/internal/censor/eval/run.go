package eval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"slices"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/censor/gold"
	"github.com/odinscode-dev/the-knowledge/internal/censor/tk"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// RunConfig is what a run measures with; the result keeps it, so two runs are compared only
// when they were made alike.
type RunConfig struct {
	// Limit is the number of passages asked of each search; TK answers at most 50. The
	// documents are counted from them, so 50 passages give room for the first ten documents.
	Limit int `json:"limit"`
	// StrongDistance: for a question TK must not answer, a first hit this close (cosine
	// distance) or closer is a false positive. The same line the curator draws for a weak hit
	// (curator GapWeakDistance), seen from the other side.
	StrongDistance float64 `json:"strong_distance"`
	// Holdout includes the questions kept back; only for a release.
	Holdout bool `json:"holdout"`
}

// DefaultRunConfig are the values a run uses unless told otherwise.
func DefaultRunConfig() RunConfig {
	return RunConfig{Limit: 50, StrongDistance: 0.50}
}

// The ranks the recall is measured at, and how many documents a result keeps.
var recallAt = []int{1, 3, 10}

const rankedKept = 10

// QuestionResult is what the search answered to one question.
type QuestionResult struct {
	ID         string `json:"id"`
	Category   string `json:"category"`
	Holdout    bool   `json:"holdout,omitempty"`
	ExpectNone bool   `json:"expect_none,omitempty"`
	// Expected are the documents still in force; Skipped says why a question was not asked
	// (orphaned, not_visible) and is empty when it was.
	Expected []string `json:"expected,omitempty"`
	Skipped  string   `json:"skipped,omitempty"`
	// Ranked are the first documents in the order of their best passage.
	Ranked []string `json:"ranked,omitempty"`
	// Rank is the 1-based place of the first expected document among them, 0 for none.
	Rank int `json:"rank,omitempty"`
	// TopDistance is the vector distance of the first passage, nil for a full-text-only hit or
	// no hit at all.
	TopDistance   *float64 `json:"top_distance,omitempty"`
	FalsePositive bool     `json:"false_positive,omitempty"`
	LatencyMS     float64  `json:"latency_ms,omitempty"`
}

// Metrics sum up a set of questions. Every number names how many questions it stands on.
type Metrics struct {
	// Questions are the asked questions with an expected document, the base of recall and MRR.
	Questions int     `json:"questions"`
	Recall1   float64 `json:"recall_1"`
	Recall3   float64 `json:"recall_3"`
	Recall10  float64 `json:"recall_10"`
	// MRR is the mean reciprocal rank of the first expected document within the first ten.
	MRR float64 `json:"mrr"`
	// NoneQuestions are the asked questions TK must not answer, FalsePositives those it
	// answered strongly anyway.
	NoneQuestions     int     `json:"none_questions"`
	FalsePositives    int     `json:"false_positives"`
	FalsePositiveRate float64 `json:"false_positive_rate"`
	// Searches is the number of timed searches; the latency is over all of them.
	Searches        int     `json:"searches"`
	LatencyMedianMS float64 `json:"latency_median_ms"`
	LatencyP95MS    float64 `json:"latency_p95_ms"`
}

// RunResult is one run, as it is stored.
type RunResult struct {
	Instance  string `json:"instance"`
	BaseURL   string `json:"base_url"`
	TKVersion string `json:"tk_version"`
	// Search is how the instance ranked during the run — vector cutoff, reranking on or off
	// — so a run with reranking can be told from one without; nil for an instance
	// that did not report it, and in runs stored before.
	Search *search.Settings `json:"search,omitempty"`
	// CensorVersion is the commit of the censor that measured.
	CensorVersion string    `json:"censor_version"`
	ReadsAs       string    `json:"reads_as"`
	Role          string    `json:"role"`
	GoldSet       string    `json:"gold_set"`
	GoldSetSHA256 string    `json:"gold_set_sha256"`
	Config        RunConfig `json:"config"`
	StartedAt     time.Time `json:"started_at"`
	FinishedAt    time.Time `json:"finished_at"`
	// DurationSeconds is the whole run, the pace between searches included.
	DurationSeconds float64 `json:"duration_seconds"`
	// Orphaned and NotVisible count the questions not asked (see Check), HeldBack the holdout
	// questions left out of an everyday run.
	Orphaned   int                `json:"orphaned"`
	NotVisible int                `json:"not_visible"`
	HeldBack   int                `json:"held_back"`
	Overall    Metrics            `json:"overall"`
	ByCategory map[string]Metrics `json:"by_category"`
	Questions  []QuestionResult   `json:"questions"`
}

// Run asks every question of the set, one after another, and measures the answers. It checks
// the set first: a question whose documents are all gone or hidden from the token is not
// asked, and a question that lost some of them is measured against the rest.
func Run(ctx context.Context, c *tk.Client, set gold.Set, setPath string, setRaw []byte, cfg RunConfig, censorVersion string) (RunResult, error) {
	started := time.Now()
	check, err := Check(ctx, c, set, started)
	if err != nil {
		return RunResult{}, err
	}
	info, err := c.Info(ctx)
	if err != nil {
		return RunResult{}, err
	}
	sum := sha256.Sum256(setRaw)
	result := RunResult{
		Instance: c.Instance(), BaseURL: c.BaseURL(), TKVersion: info.Version, Search: info.Search, CensorVersion: censorVersion,
		ReadsAs: check.ReadsAs, Role: check.Role, GoldSet: setPath, GoldSetSHA256: hex.EncodeToString(sum[:]),
		Config: cfg, StartedAt: started.UTC(), ByCategory: map[string]Metrics{},
	}
	problems := map[string]QuestionCheck{}
	for _, p := range check.Problems {
		problems[p.ID] = p
	}
	for _, q := range set.Questions {
		r := QuestionResult{ID: q.ID, Category: q.Category, Holdout: q.Holdout, ExpectNone: q.ExpectNone}
		if q.Holdout && !cfg.Holdout {
			result.HeldBack++
			continue
		}
		r.Expected = usable(q.Expect, problems[q.ID])
		if p, ok := problems[q.ID]; ok && len(r.Expected) == 0 {
			switch p.State {
			case QuestionNotVisible:
				r.Skipped = "not_visible"
				result.NotVisible++
			default:
				r.Skipped = "orphaned"
				result.Orphaned++
			}
			result.Questions = append(result.Questions, r)
			continue
		}
		answer, took, err := c.Search(ctx, q.Question, cfg.Limit)
		if err != nil {
			return RunResult{}, err
		}
		r.LatencyMS = float64(took.Microseconds()) / 1000
		r.Ranked = rankDocuments(answer)
		if len(answer.Results) > 0 {
			r.TopDistance = answer.Results[0].VectorDistance
		}
		if q.ExpectNone {
			r.FalsePositive = r.TopDistance != nil && *r.TopDistance <= cfg.StrongDistance
		} else {
			r.Rank = firstRank(r.Ranked, r.Expected)
		}
		result.Questions = append(result.Questions, r)
	}
	result.Overall = summarize(result.Questions)
	for _, category := range gold.Categories {
		var in []QuestionResult
		for _, r := range result.Questions {
			if r.Category == category {
				in = append(in, r)
			}
		}
		// A category whose questions were all skipped has nothing to report.
		if m := summarize(in); m.Searches > 0 {
			result.ByCategory[category] = m
		}
	}
	finished := time.Now()
	result.FinishedAt = finished.UTC()
	result.DurationSeconds = math.Round(finished.Sub(started).Seconds()*10) / 10
	return result, nil
}

// usable are the expected documents still in force for the token.
func usable(expect []string, problem QuestionCheck) []string {
	if len(problem.Documents) == 0 {
		return expect
	}
	var out []string
	for _, d := range problem.Documents {
		if d.State == DocOK {
			out = append(out, d.ID)
		}
	}
	return out
}

// rankDocuments turns the passages of an answer into documents, each at the place of its best
// passage: several passages of one document count once.
func rankDocuments(a tk.SearchAnswer) []string {
	var docs []string
	for _, r := range a.Results {
		if !slices.Contains(docs, r.DocumentID) {
			docs = append(docs, r.DocumentID)
			if len(docs) == rankedKept {
				break
			}
		}
	}
	return docs
}

func firstRank(ranked, expected []string) int {
	for i, id := range ranked {
		if slices.Contains(expected, id) {
			return i + 1
		}
	}
	return 0
}

// summarize computes the metrics of the asked questions in rs.
func summarize(rs []QuestionResult) Metrics {
	var m Metrics
	var hits [3]int
	var reciprocal float64
	var latencies []float64
	for _, r := range rs {
		if r.Skipped != "" {
			continue
		}
		latencies = append(latencies, r.LatencyMS)
		if r.ExpectNone {
			m.NoneQuestions++
			if r.FalsePositive {
				m.FalsePositives++
			}
			continue
		}
		m.Questions++
		for i, k := range recallAt {
			if r.Rank > 0 && r.Rank <= k {
				hits[i]++
			}
		}
		if r.Rank > 0 {
			reciprocal += 1 / float64(r.Rank)
		}
	}
	if m.Questions > 0 {
		n := float64(m.Questions)
		m.Recall1, m.Recall3, m.Recall10 = round(float64(hits[0])/n), round(float64(hits[1])/n), round(float64(hits[2])/n)
		m.MRR = round(reciprocal / n)
	}
	if m.NoneQuestions > 0 {
		m.FalsePositiveRate = round(float64(m.FalsePositives) / float64(m.NoneQuestions))
	}
	m.Searches = len(latencies)
	m.LatencyMedianMS = percentile(latencies, 0.5)
	m.LatencyP95MS = percentile(latencies, 0.95)
	return m
}

// percentile is the nearest-rank percentile, 0 for no values.
func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	i := int(math.Ceil(p*float64(len(sorted)))) - 1
	return math.Round(sorted[max(i, 0)]*10) / 10
}

func round(v float64) float64 { return math.Round(v*1000) / 1000 }
