package searchstats

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// Quality is what one ranked search found: the raw material of the
// curator's knowledge gap analysis. Since the soft vector cutoff a
// search practically always returns something, so the closeness of the best
// hit is the gap signal, not "no result".
type Quality struct {
	// Hits is the number of distinct documents returned.
	Hits int
	// BestDistance is the smallest vector distance among the returned chunks;
	// nil when none came through the vector arm.
	BestDistance *float64
	// FullText is true when the full-text arm matched at least one of them.
	FullText bool
	// TopDocumentID is the document of the first result; "" for none.
	TopDocumentID string
}

// QualityOf summarizes a result list as the caller received it. ok is false
// for a bare document id lookup: that fetches one document, it does not search.
func QualityOf(results []search.Result) (q Quality, ok bool) {
	docs := make(map[string]struct{}, len(results))
	for _, r := range results {
		if r.MatchedByID {
			return Quality{}, false
		}
		docs[r.DocumentID] = struct{}{}
		if r.VectorDistance != nil && (q.BestDistance == nil || *r.VectorDistance < *q.BestDistance) {
			d := *r.VectorDistance
			q.BestDistance = &d
		}
		q.FullText = q.FullText || r.FullText
	}
	q.Hits = len(docs)
	if len(results) > 0 {
		q.TopDocumentID = results[0].DocumentID
	}
	return q, true
}

// RecordQuality stores one search's quality for today (UTC). Like Record it
// keeps no user and no time of day; a query that normalizes to nothing is not
// stored.
func RecordQuality(ctx context.Context, database *db.DB, channel, query string, q Quality) error {
	term := NormalizeTerm(query)
	if term == "" {
		return nil
	}
	var top *string
	if q.TopDocumentID != "" {
		top = &q.TopDocumentID
	}
	_, err := database.Pool().Exec(ctx, `
		insert into auth_admin.search_quality (day, term, channel, hits, best_distance, full_text, top_document_id)
		values ((now() at time zone 'utc')::date, $1, $2, $3, $4, $5, $6::uuid)
	`, term, channel, q.Hits, q.BestDistance, q.FullText, top)
	return err
}

// qualityQueue bounds the searches waiting to be written. A burst beyond it is
// dropped and logged rather than held: the statistic may miss a search, a
// search must never wait for the statistic.
const qualityQueue = 256

// qualityWriteTimeout bounds one insert.
const qualityWriteTimeout = 5 * time.Second

type qualityEntry struct {
	channel, query string
	q              Quality
}

// QualityRecorder writes the search quality log in the background: a
// search hands its result over and answers at once, one goroutine writes.
type QualityRecorder struct {
	database *db.DB
	logger   *slog.Logger
	queue    chan qualityEntry
	once     sync.Once
	done     chan struct{}
}

// NewQualityRecorder starts the writer. Close stops it after the queue is
// written.
func NewQualityRecorder(database *db.DB, logger *slog.Logger) *QualityRecorder {
	r := &QualityRecorder{
		database: database,
		logger:   logger,
		queue:    make(chan qualityEntry, qualityQueue),
		done:     make(chan struct{}),
	}
	go r.run()
	return r
}

// Add queues one search's results through channel. It never blocks; a bare id
// lookup is not a search and is not recorded.
func (r *QualityRecorder) Add(channel, query string, results []search.Result) {
	q, ok := QualityOf(results)
	if !ok {
		return
	}
	select {
	case r.queue <- qualityEntry{channel: channel, query: query, q: q}:
	default:
		r.logger.Warn("search quality not recorded: queue full", "limit", qualityQueue, "channel", channel)
	}
}

// Close writes what is queued and stops the writer. The server calls it on
// shutdown, after the HTTP server stopped taking requests; no Add may follow.
func (r *QualityRecorder) Close() {
	r.once.Do(func() { close(r.queue) })
	<-r.done
}

func (r *QualityRecorder) run() {
	defer close(r.done)
	for e := range r.queue {
		ctx, cancel := context.WithTimeout(context.Background(), qualityWriteTimeout)
		if err := RecordQuality(ctx, r.database, e.channel, e.query, e.q); err != nil {
			r.logger.Error("search quality record failed", "err", err, "channel", e.channel)
		}
		cancel()
	}
}
