// Command knowledge-server starts the HTTP process that fronts Knowledge:
// the MCP endpoint for AI clients and the REST API for non-MCP clients and the
// web frontend. It is the protocol/intelligence layer in front of Supabase.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
	"github.com/odinscode-dev/the-knowledge/internal/config"
	"github.com/odinscode-dev/the-knowledge/internal/convert"
	"github.com/odinscode-dev/the-knowledge/internal/curator"
	"github.com/odinscode-dev/the-knowledge/internal/db"
	"github.com/odinscode-dev/the-knowledge/internal/embed"
	"github.com/odinscode-dev/the-knowledge/internal/extract"
	"github.com/odinscode-dev/the-knowledge/internal/gotrue"
	"github.com/odinscode-dev/the-knowledge/internal/graph"
	"github.com/odinscode-dev/the-knowledge/internal/httpapi"
	"github.com/odinscode-dev/the-knowledge/internal/ingest"
	"github.com/odinscode-dev/the-knowledge/internal/memory"
	"github.com/odinscode-dev/the-knowledge/internal/migrate"
	"github.com/odinscode-dev/the-knowledge/internal/rerank"
	"github.com/odinscode-dev/the-knowledge/internal/scanimport"
	"github.com/odinscode-dev/the-knowledge/internal/search"
	"github.com/odinscode-dev/the-knowledge/internal/searchstats"
	"github.com/odinscode-dev/the-knowledge/internal/seed"
	"github.com/odinscode-dev/the-knowledge/internal/storage"
	"github.com/odinscode-dev/the-knowledge/internal/tickets"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg := config.Load()
	if problems := cfg.DemoSecretProblems(); len(problems) > 0 {
		if !config.AllowDemoSecrets() {
			logger.Error("refusing to start: these settings still hold the PUBLIC demo values from .env.example, so anyone could sign a login or open the database; replace them with random secrets (scripts/install.sh does it on a fresh install, scripts/rotate-secrets.sh on a running one), or set KS_ALLOW_DEMO_SECRETS=true for a throwaway development setup", "settings", problems)
			os.Exit(1)
		}
		logger.Warn("running on PUBLIC demo secrets (KS_ALLOW_DEMO_SECRETS=true): development only", "settings", problems)
	}
	if len(os.Args) > 1 {
		if os.Args[1] != "migrate" {
			fmt.Fprintf(os.Stderr, "unknown command %q (the only one is `migrate`; no argument starts the server)\n", os.Args[1])
			os.Exit(2)
		}
		if err := runMigrate(cfg, logger); err != nil {
			logger.Error("migrate failed", "err", err)
			os.Exit(1)
		}
		return
	}

	if cfg.DatabaseURL == "" {
		logger.Error("KS_DATABASE_URL is required")
		os.Exit(1)
	}
	if cfg.JWTSecret == "" {
		logger.Error("JWT_SECRET is required (Supabase JWT secret, used to sign per-request tokens)")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	database, err := db.Open(ctx, cfg.DatabaseURL)
	cancel()
	if err != nil {
		logger.Error("database connection failed", "err", err)
		os.Exit(1)
	}
	defer database.Close()

	// The server runs as the restricted ks_app role and cannot change the
	// schema; `knowledge-server migrate` (the compose `migrate` service) does
	// that with the administrative connection. Starting against an older schema
	// would fail in ways that are hard to trace, so stop with the reason.
	pendingCtx, pendingCancel := context.WithTimeout(context.Background(), 10*time.Second)
	pending, err := migrate.Pending(pendingCtx, database.Pool())
	pendingCancel()
	if err != nil {
		logger.Error("cannot read the schema version", "err", err)
		os.Exit(1)
	}
	if len(pending) > 0 {
		logger.Error("the database schema is behind this server: run `knowledge-server migrate` first (the compose `migrate` service does)", "pending", pending)
		os.Exit(1)
	}

	signer := auth.NewSigner(cfg.JWTSecret, cfg.JWTIssuer, cfg.TokenTTL)
	authr := auth.NewAuthenticator(database, signer)
	embedder := embed.New(cfg.EmbedURL, cfg.EmbedDim)
	files, err := storage.New(cfg.StorageURL, storage.DocumentsBucket, cfg.JWTSecret, cfg.JWTIssuer)
	if err != nil {
		logger.Error("storage client setup failed", "err", err)
		os.Exit(1)
	}
	converter := convert.New(cfg.Office2PDFBin)
	fileExtractor := extract.New(cfg.TesseractBin, cfg.PdftoppmBin)

	// GraphRAG (internal/graph): a connection failure here is never fatal to
	// the rest of the server — document ingest/search must keep working even
	// if the optional graph sidecar is unreachable, degrading to no graph
	// enrichment rather than refusing to start.
	graphCtx, graphCancel := context.WithTimeout(context.Background(), 10*time.Second)
	graphClient, err := graph.Open(graphCtx, cfg.GraphDatabaseURL)
	graphCancel()
	switch {
	case errors.Is(err, graph.ErrUnreachable):
		// The pool connects on the next call; GraphRAG returns by itself.
		logger.Warn("graph database not reachable yet, GraphRAG retries on use", "err", err)
		defer graphClient.Close()
	case err != nil:
		logger.Error("graph database configuration unusable, GraphRAG disabled", "err", err)
		graphClient = nil
	case graphClient != nil:
		defer graphClient.Close()
	}
	ingestSvc := ingest.New(database, embedder, files, converter, graphClient, logger, cfg.ChunkSize, cfg.ChunkOverlap, cfg.MaxChunkChars)
	searchSvc := search.New(database, embedder, logger, cfg.SearchCandidatePoolMultiplier, cfg.SearchCandidatePoolMin)
	if cfg.SearchVectorMaxDistance != 0 {
		if err := searchSvc.SetVectorMaxDistance(cfg.SearchVectorMaxDistance); err != nil {
			logger.Error("KS_SEARCH_VECTOR_MAX_DISTANCE", "err", err)
			os.Exit(1)
		}
		logger.Info("search vector cutoff set", "max_distance", cfg.SearchVectorMaxDistance)
	}
	// Optional cross-encoder reranking. Not checked at start: a
	// reranker that is down only means the RRF order, and it may come up later.
	if cfg.RerankURL != "" {
		searchSvc.SetReranker(rerank.New(cfg.RerankURL), cfg.RerankTopN, cfg.RerankTimeout)
		st := searchSvc.Settings()
		logger.Info("search reranking on", "url", cfg.RerankURL, "top_n", st.RerankTopN, "timeout_ms", st.RerankTimeoutMS)
	}
	// Every search's best-hit quality, written in the background.
	searchQuality := searchstats.NewQualityRecorder(database, logger)
	// The login pseudo-domain: as set, else the one the existing accounts use, else
	// the default of a new installation.
	if cfg.LoginDomain == "" {
		d, err := seed.DetectLoginDomain(context.Background(), database)
		if err != nil {
			logger.Error("reading the login domain of existing accounts failed", "err", err)
			os.Exit(1)
		}
		if d == "" {
			d = config.DefaultLoginDomain
		}
		cfg.LoginDomain = d
	}
	logger.Info("login domain", "domain", cfg.LoginDomain)
	srv := httpapi.New(cfg, logger, database, authr, ingestSvc, searchSvc, graphClient, files, fileExtractor, searchQuality)

	// Best-effort, blocking (fast: GoTrue + one DB insert, no embeddings
	// service involved): an admin may not exist yet on a fresh deployment, in
	// which case seed.Admin is a no-op. Retried with the same backoff as
	// applyMigrationsWithRetry in case GoTrue is momentarily still starting.
	gt := gotrue.New(cfg.GoTrueURL)
	seed.SetLoginDomain(cfg.LoginDomain)
	seedWithRetry(context.Background(), logger, 10*time.Second, "bootstrap admin", func(ctx context.Context) error {
		return seed.Admin(ctx, database, gt, cfg.JWTSecret, cfg.JWTIssuer, cfg.BootstrapAdminLogin, cfg.BootstrapAdminPassword, logger)
	})

	// The operator's language choice (KS_DEFAULT_LANGUAGE) on a fresh deployment:
	// before the seeds below, so the User Guide is sown in that language. Does
	// nothing once a document exists.
	seedWithRetry(context.Background(), logger, 10*time.Second, "initial default language", func(ctx context.Context) error {
		return seed.InitialLanguage(ctx, database, cfg.DefaultLanguage, logger)
	})

	// Backgrounded, NOT blocking startup, and a much longer per-attempt
	// timeout than the above: these two need the embeddings service, whose
	// per-call latency on constrained hardware can run into the tens of
	// seconds on its own (measured ~12s for a single short sentence on the
	// documented "Minimum" sizing profile) before even accounting for a
	// multi-chunk document needing several such calls. Waiting on that before
	// ListenAndServe would make a slow-hardware deployment look down for
	// minutes on every restart, for content that is onboarding nicety, not
	// core functionality — so this runs after the server is already serving
	// requests, whenever it finishes.
	go seedWithRetry(context.Background(), logger, 5*time.Minute, "agent guide seed", func(ctx context.Context) error {
		return seed.AgentGuide(ctx, database, ingestSvc, signer, logger)
	})
	go seedWithRetry(context.Background(), logger, 5*time.Minute, "user guide seed", func(ctx context.Context) error {
		return seed.UserGuide(ctx, database, ingestSvc, signer, logger)
	})

	// Same non-blocking reasoning as the two seeds above: needs the embedding
	// service, which can be slow to answer on constrained hardware. Warns (never
	// fails startup) if KS_CHUNK_SIZE is set high enough that dense, non-Latin
	// text could realistically exceed the service's own configured token limit
	// — the two are supposed to stay comfortably apart but nothing enforced
	// that before. This is an early warning on top
	// of the real safety net: Ingest/Update now reject (not silently truncate)
	// any chunk the service actually rejects, naming it directly.
	go seedWithRetry(context.Background(), logger, 5*time.Minute, "chunk size vs embedding token limit check",
		checkChunkSizeAgainstEmbeddingLimit(embedder, cfg.ChunkSize, logger))

	// The search counter keeps a year and a bit (searchstats.RetentionDays); an
	// agent's sentences make it grow fast, so old days are dropped once a day.
	go searchstats.RunRetention(context.Background(), database, logger)

	// A deleted document waits in the trash for app_settings.trash_retention_days
	// (30 by default), then this removes it for good.
	go ingestSvc.RunTrashRetention(context.Background())

	// Agents' working-memory entries expire after KS_MEMORY_TTL_DAYS without a recall;
	// this frees their rows, hourly like the trash.
	go memory.New(database, cfg.MemoryTTLDays, logger).RunRetention(context.Background())

	// A write answers once the document and its chunks are stored; this embeds the
	// chunks and writes the graph links from the queue in the database, retrying while
	// the embedding service or the graph database is down.
	go ingestSvc.RunIndexQueue(context.Background())
	// Scan import: reads uploaded scans and photos page by page.
	go scanimport.New(database, files, fileExtractor, ingestSvc, logger).Run(context.Background())

	// Checks in YouTrack whether tickets linked to documents are resolved, when
	// KS_YOUTRACK_URL and KS_YOUTRACK_TOKEN are set.
	if ticketSvc, err := tickets.New(database, logger, cfg.YouTrackURL, cfg.YouTrackToken, cfg.OutboundCAFile); err != nil {
		logger.Error("ticket check disabled", "err", err)
	} else {
		go ticketSvc.Run(context.Background())
	}

	// The curator checks the corpus at the interval set in the dashboard, if it is switched on;
	// it only reports, it never changes a document.
	go curator.New(database, graphClient, curator.DefaultThresholds()).RunScheduled(context.Background(), logger)

	// Tells the configured webhook about problems: backups, the off-site copy, the services,
	// documents waiting for approval or about to expire, hidden-hit patterns.
	go httpapi.NewNotifier(cfg, logger, database).Run(context.Background())

	go func() {
		logger.Info("knowledge-server listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("shutting down")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "err", err)
		os.Exit(1)
	}
	// Security shadow queries still running in the background (each bounded
	// by its own short timeout) get to record their event.
	searchSvc.Wait()
	// The search quality entries still queued get written.
	searchQuality.Close()
}

// applyMigrationsWithRetry retries migrate.Apply for a bounded time, since a
// fresh docker-compose boot can start this backend before storage-api has
// finished bootstrapping the `storage` schema that migration 0002 depends on.
// A failure once storage-api is actually up (a real, non-transient migration
// error) still surfaces once retries are exhausted.
func applyMigrationsWithRetry(ctx context.Context, database *db.DB, logger *slog.Logger) error {
	const (
		attempts = 15
		delay    = 2 * time.Second
		// One attempt may run a long migration (an index over millions of chunks takes
		// minutes), and waits for another migrator holding the lock. A cut at 10 s
		// would roll such a migration back every time and never let it finish.
		attemptTimeout = 30 * time.Minute
	)
	var lastErr error
	for i := 1; i <= attempts; i++ {
		applyCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		applied, err := migrate.Apply(applyCtx, database.Pool(), logger)
		cancel()
		if err == nil {
			if len(applied) > 0 {
				logger.Info("migrations applied", "count", len(applied), "versions", applied)
			} else {
				logger.Info("no pending migrations")
			}
			return nil
		}
		lastErr = err
		logger.Warn("migration attempt failed, retrying", "attempt", i, "of", attempts, "err", err)
		time.Sleep(delay)
	}
	return lastErr
}

// seedWithRetry runs a best-effort startup seed step (bootstrap admin, one of
// the guide documents) with the same bounded retry/backoff pattern as
// applyMigrationsWithRetry, since these depend on services (GoTrue, or the
// much slower embeddings service for the guide documents) that can still be
// starting or briefly CPU-starved at boot — attemptTimeout is per caller,
// not shared, because those two cases differ by an order of magnitude. Every
// step it wraps already treats "not ready yet" (no admin to own a document,
// etc.) as success (nil, logged elsewhere), so a real, still-failing error
// after all attempts is logged here and swallowed — never fatal to startup.
func seedWithRetry(ctx context.Context, logger *slog.Logger, attemptTimeout time.Duration, name string, fn func(context.Context) error) {
	const (
		attempts = 10
		delay    = 3 * time.Second
	)
	for i := 1; i <= attempts; i++ {
		attemptCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		err := fn(attemptCtx)
		cancel()
		if err == nil {
			return
		}
		if i == attempts {
			logger.Warn(name+" failed, giving up", "attempts", attempts, "err", err)
			return
		}
		logger.Warn(name+" attempt failed, retrying", "attempt", i, "of", attempts, "err", err)
		time.Sleep(delay)
	}
}

// checkChunkSizeAgainstEmbeddingLimit returns a seedWithRetry step that warns
// if KS_CHUNK_SIZE is set high enough that dense, non-Latin text (which needs
// far more tokens per character than English/German with BGE-M3's tokenizer)
// could realistically exceed the embedding service's own configured token
// limit. There is no reliable characters-per-token
// ratio to compute this from statically — it varies by script — so this asks
// the service's own tokenizer (TEI's /tokenize endpoint) directly, on a
// worst-case-density synthetic probe (a CJK character repeated ChunkSize
// times) rather than guessing. This is an early warning on top of the actual
// safety net (embed.TooLargeError, surfaced as ingest.ErrChunkTooLarge): even
// if this check is never reached (embeddings unreachable at boot) or wrongly
// concludes "fine" for some script it didn't probe, a real oversized chunk is
// still rejected loudly at ingest/update time, never silently truncated.
func checkChunkSizeAgainstEmbeddingLimit(embedder *embed.Client, chunkSize int, logger *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		maxTokens, err := embedder.MaxInputTokens(ctx)
		if err != nil {
			return fmt.Errorf("query embedding service /info: %w", err)
		}
		probe := strings.Repeat("測", chunkSize)
		tokens, err := embedder.TokenCount(ctx, probe)
		if err != nil {
			return fmt.Errorf("query embedding service /tokenize: %w", err)
		}
		if tokens > maxTokens {
			logger.Warn(
				"KS_CHUNK_SIZE may exceed the embedding service's token limit for dense (e.g. CJK) text — such a chunk is now rejected at ingest time rather than silently truncated, but consider lowering KS_CHUNK_SIZE or raising EMBED_MAX_BATCH_TOKENS to match",
				"chunk_size_runes", chunkSize, "worst_case_probe_tokens", tokens, "embedding_service_max_tokens", maxTokens,
			)
			return nil
		}
		logger.Info("KS_CHUNK_SIZE checked against the embedding service's token limit",
			"chunk_size_runes", chunkSize, "worst_case_probe_tokens", tokens, "embedding_service_max_tokens", maxTokens)
		return nil
	}
}

// runMigrate is `knowledge-server migrate`: with the ADMINISTRATIVE connection
// (KS_DATABASE_URL points at the database owner here, not at ks_app) it applies
// every pending migration and sets the password of the ks_app role that the
// server then connects with. It runs as its own one-shot container so the
// long-running server never holds the administrative credentials.
func runMigrate(cfg config.Config, logger *slog.Logger) error {
	if cfg.DatabaseURL == "" {
		return errors.New("KS_DATABASE_URL is required (the administrative connection)")
	}
	if cfg.AppDBPassword == "" {
		return errors.New("KS_APP_DB_PASSWORD is required: it is the password the server logs in with as ks_app (openssl rand -hex 24)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	database, err := db.Open(ctx, cfg.DatabaseURL)
	cancel()
	if err != nil {
		return fmt.Errorf("database connection failed: %w", err)
	}
	defer database.Close()

	if err := applyMigrationsWithRetry(context.Background(), database, logger); err != nil {
		return fmt.Errorf("database migration failed: %w", err)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := migrate.SetAppRolePassword(ctx, database.Pool(), cfg.AppDBPassword); err != nil {
		return err
	}
	if cfg.GraphOwnerDatabaseURL != "" {
		if cfg.GraphAppPassword == "" {
			return errors.New("KS_GRAPH_APP_PASSWORD is required with KS_GRAPH_OWNER_DATABASE_URL: it is the password the server logs in with as ks_graph (openssl rand -hex 24)")
		}
		gctx, gcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer gcancel()
		gpool, err := pgxpool.New(gctx, cfg.GraphOwnerDatabaseURL)
		if err != nil {
			return fmt.Errorf("graph database connection failed: %w", err)
		}
		defer gpool.Close()
		if err := migrate.SetupGraphRole(gctx, gpool, cfg.GraphAppPassword); err != nil {
			return err
		}
		logger.Info("graph role ready", "graph_role", migrate.GraphRole)
	}
	logger.Info("migrate finished", "app_role", migrate.AppRole)
	return nil
}
