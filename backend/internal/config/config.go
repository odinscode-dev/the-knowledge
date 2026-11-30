// Package config loads runtime configuration from the environment.
package config

import (
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds the process configuration. All values come from the environment
// so the same binary runs unchanged in dev and in a customer deployment.
// DefaultLoginDomain is the login pseudo-domain of a new installation.
const DefaultLoginDomain = "knowledge.local"

type Config struct {
	// Addr is the listen address for the HTTP server (MCP + REST).
	Addr string
	// DatabaseURL is the Postgres connection string (Supabase Postgres). The
	// connection role must be able to `SET ROLE authenticated` and to read
	// auth_admin.mcp_tokens — i.e. the superuser/postgres role in self-hosted
	// Supabase. Per-request RLS is then entered via SET LOCAL inside a tx.
	DatabaseURL string
	// JWTSecret is the Supabase JWT secret (env JWT_SECRET). Short-lived
	// per-request JWTs are signed with it (HS256). It is NOT the service_role
	// key — the backend never authenticates data access as service_role.
	JWTSecret string
	// JWTIssuer is the `iss` claim of the minted per-request JWTs.
	JWTIssuer string
	// TokenTTL is the lifetime of a minted per-request JWT. Kept short because
	// it only has to survive a single request/transaction.
	TokenTTL time.Duration
	// EmbedURL is the /embed endpoint of the embedding service (TEI, BGE-M3).
	EmbedURL string
	// EmbedDim is the expected embedding dimension; must match the pgvector
	// column in migration 0001 (BGE-M3 = 1024). A mismatch is a fatal misconfig.
	EmbedDim int
	// ChunkSize / ChunkOverlap control how document text is split before
	// embedding, in runes. Overlap keeps context across chunk boundaries.
	// Only applies to the algorithmic fallback (chunk.Split) for callers with
	// no agent in the loop — see MaxChunkChars for the agent-supplied path.
	ChunkSize    int
	ChunkOverlap int
	// MaxChunkChars caps a single caller-supplied chunk's size, in runes,
	// rejected outright if exceeded —
	// NOT the same thing as the embedding service's own token limit
	// (ErrChunkTooLarge, enforced unconditionally regardless of this value).
	// This is a deliberately much smaller backstop against topic dilution
	// (several unrelated ideas sharing one embedding vector, observed live in
	// the real corpus) — a topic too long for one chunk is meant to become
	// several sequential chunks, not one large one. 0 disables the check.
	// Chosen as a reasoned starting value, not a measured one — there is no
	// real agent-chunked corpus yet to measure against; revisit once one exists.
	MaxChunkChars int
	// SearchCandidatePoolMultiplier / SearchCandidatePoolMin size the internal
	// candidate pool each hybrid-search arm (vector, full-text) considers
	// before RRF fusion: candidatePool =
	// max(limit * SearchCandidatePoolMultiplier, SearchCandidatePoolMin). Kept
	// as env knobs instead of a hardcoded constant so the pool can be widened
	// as the corpus grows without a code change — there is no formula that
	// derives a "correct" pool size from corpus size alone, so this needs
	// periodic human review (watch internal/search's truncation signal),
	// not automation.
	SearchCandidatePoolMultiplier int
	SearchCandidatePoolMin        int
	// SearchVectorMaxDistance is the vector arm's cutoff (search.DefaultVectorMaxDistance
	// unless KS_SEARCH_VECTOR_MAX_DISTANCE says otherwise; 0 keeps the default). A value
	// to measure with the censor before it stays.
	SearchVectorMaxDistance float64
	// RerankURL is the /rerank endpoint of the optional cross-encoder service
	// (TEI, BAAI/bge-reranker-v2-m3). Empty, the default, leaves the
	// reranking stage off and search exactly as without it. RerankTopN is how
	// many fused candidates it reorders (0 = search.DefaultRerankTopN),
	// RerankTimeout its budget per search, after which the RRF order stands.
	// Measure with the censor before keeping it on.
	RerankURL     string
	RerankTopN    int
	RerankTimeout time.Duration
	// GoTrueURL is the base URL of the Supabase Auth (GoTrue) service, used for
	// the human web session login (email/password). It signs sessions with the
	// same JWT_SECRET, so the backend verifies them locally.
	GoTrueURL string
	// CookieSecure controls the Secure flag on the session cookie. Off for local
	// http dev, on behind HTTPS in production.
	CookieSecure bool
	// StorageURL is the base URL of Supabase Storage (storage-api), used to
	// persist the original bytes of an uploaded document (internal/storage).
	StorageURL string
	// Office2PDFBin is the office2pdf binary path (internal/convert), used to
	// render a DOCX/XLSX/PPTX to a PDF preview at ingest time. The Dockerfile
	// places it at the default.
	Office2PDFBin string
	// TesseractBin is the tesseract binary path (internal/extract), used to
	// OCR standalone scanned images. The Dockerfile places it at the default.
	TesseractBin string
	// PdftoppmBin is the Poppler pdftoppm binary path (internal/extract),
	// used to rasterize a fully-scanned PDF's pages before OCRing them. The
	// Dockerfile places it at the default.
	PdftoppmBin string
	// GraphDatabaseURL is the connection string for the SEPARATE Apache AGE
	// Postgres instance (internal/graph) — never the Supabase database. Empty
	// disables GraphRAG entirely (Service is nil-safe throughout). Entities/
	// relations are always caller-supplied (the add_knowledge/update_knowledge
	// MCP tools require them); there is no
	// server-side extraction call, so no LLM API key is needed for this.
	GraphDatabaseURL string
	// BootstrapAdminLogin/BootstrapAdminPassword create the first admin
	// account on a completely fresh deployment (internal/seed's Admin), if
	// set and no admin exists yet. Otherwise unset — every other path into
	// public.profiles requires an existing admin caller, so a fresh, empty
	// database would have no way to ever create its first admin at all.
	// DefaultLanguage (KS_DEFAULT_LANGUAGE: en, de or es) is the instance's
	// default interface language on a FRESH deployment; it also decides the
	// language of the seeded User Guide. Empty leaves the built-in
	// default (English).
	DefaultLanguage        string
	BootstrapAdminLogin    string
	BootstrapAdminPassword string
	// LoginDomain (KS_LOGIN_DOMAIN) is the pseudo-domain behind every account's
	// GoTrue email (<login>@<domain>). It must never change once accounts exist:
	// every existing account would be stranded. Empty: the domain the existing
	// accounts use, or DefaultLoginDomain on a fresh installation.
	LoginDomain string
	// Rate limiting. In-memory token buckets, per
	// user for API/MCP and per IP+username for login. Enabled by default; the
	// per-minute rates and burst sizes are generous enough for normal human and
	// agent use while capping runaway loops, cost-explosions and brute force.
	// BackupDir is where the backup container writes its sets (KS_BACKUP_DIR),
	// mounted read-only so the dashboard can show their state. Empty when the
	// backup container is not part of the deployment.
	BackupDir string
	// SecretsKey (KS_SECRETS_KEY, base64 of 32 random bytes) seals credentials the
	// admin stores in the database, such as the off-site backup target.
	// Empty disables storing them.
	SecretsKey string
	// MonitorToken (KS_MONITOR_TOKEN) opens GET /api/v1/status for an uptime monitor and
	// nothing else. Empty switches the endpoint off. At least 24 characters
	// (`openssl rand -hex 24`); a shorter one is refused at start.
	MonitorToken string

	RateLimitEnabled bool
	// TrustProxy makes the server believe the X-Forwarded-For header a reverse
	// proxy in front of it appends. Off by default: a directly reachable server
	// must take the address of the TCP peer, because every client can send that
	// header. Turn it on only when the port is reachable by the proxy alone.
	TrustProxy bool
	// AppDBPassword is the login password of the ks_app database role (migration
	// 0034). Only `knowledge-server migrate` reads it, to set it; the server gets
	// it inside KS_DATABASE_URL.
	AppDBPassword string
	// GraphOwnerDatabaseURL and GraphAppPassword: `knowledge-server migrate` uses the
	// owner connection to the graph database to set up the restricted ks_graph login;
	// the server gets that login inside KS_GRAPH_DATABASE_URL.
	GraphOwnerDatabaseURL string
	GraphAppPassword      string
	RateLimitReadPerMin   int
	RateLimitReadBurst    int
	RateLimitWritePerMin  int
	RateLimitWriteBurst   int
	RateLimitLoginPerMin  int
	RateLimitLoginBurst   int
	// MemoryTTLDays is how long an agent's working-memory entry lives after it was
	// written or last recalled (KS_MEMORY_TTL_DAYS, 1..3650, default 30).
	MemoryTTLDays int
	// OutboundCAFile (KS_OUTBOUND_CA_FILE) is a PEM file of extra root certificates
	// that requests sent with an agent's secret (call_with_secret) trust, on top
	// of the system's — for services in the own network behind a private CA. Empty:
	// the system's roots only.
	OutboundCAFile string
	// YouTrackURL (KS_YOUTRACK_URL, e.g. https://youtrack.example.com) and YouTrackToken
	// (KS_YOUTRACK_TOKEN, a permanent token with read access) let the backend check
	// whether tickets linked to documents are resolved. Either empty: no check.
	YouTrackURL   string
	YouTrackToken string
	// Repository mirroring: Forgejo's address and a read token, the webhook
	// secret, the department mirrored documents go to and the file patterns
	// (KS_FORGEJO_URL, KS_FORGEJO_TOKEN, KS_GITDOCS_SECRET, KS_GITDOCS_DEPARTMENT,
	// KS_GITDOCS_PATHS). Off unless the first four are set.
	ForgejoURL    string
	ForgejoToken  string
	GitDocsSecret string
	GitDocsDept   string
	GitDocsPaths  string
}

// Load reads the configuration from the environment, applying dev defaults.
func Load() Config {
	return Config{
		Addr:                          getenv("KS_ADDR", ":8080"),
		DatabaseURL:                   os.Getenv("KS_DATABASE_URL"),
		JWTSecret:                     os.Getenv("JWT_SECRET"),
		JWTIssuer:                     getenv("KS_JWT_ISSUER", "knowledge-server"),
		TokenTTL:                      getdur("KS_TOKEN_TTL", 5*time.Minute),
		EmbedURL:                      getenv("KS_EMBED_URL", "http://embeddings/embed"),
		EmbedDim:                      getint("KS_EMBED_DIM", 1024),
		ChunkSize:                     getint("KS_CHUNK_SIZE", 1000),
		ChunkOverlap:                  getint("KS_CHUNK_OVERLAP", 150),
		MaxChunkChars:                 getint("KS_MAX_CHUNK_CHARS", 800),
		SearchCandidatePoolMultiplier: getint("KS_SEARCH_CANDIDATE_POOL_MULTIPLIER", 5),
		SearchCandidatePoolMin:        getint("KS_SEARCH_CANDIDATE_POOL_MIN", 50),
		SearchVectorMaxDistance:       getfloat("KS_SEARCH_VECTOR_MAX_DISTANCE", 0),
		RerankURL:                     strings.TrimSpace(os.Getenv("KS_RERANK_URL")),
		RerankTopN:                    getint("KS_RERANK_TOP_N", 0),
		RerankTimeout:                 getdur("KS_RERANK_TIMEOUT", 0),
		GoTrueURL:                     getenv("KS_GOTRUE_URL", "http://auth:9999"),
		CookieSecure:                  getbool("KS_COOKIE_SECURE", false),
		StorageURL:                    getenv("KS_STORAGE_URL", "http://storage:5000"),
		Office2PDFBin:                 getenv("KS_OFFICE2PDF_BIN", "/usr/local/bin/office2pdf"),
		TesseractBin:                  getenv("KS_TESSERACT_BIN", "/usr/bin/tesseract"),
		PdftoppmBin:                   getenv("KS_PDFTOPPM_BIN", "/usr/bin/pdftoppm"),
		GraphDatabaseURL:              os.Getenv("KS_GRAPH_DATABASE_URL"),
		DefaultLanguage:               strings.TrimSpace(os.Getenv("KS_DEFAULT_LANGUAGE")),
		BootstrapAdminLogin:           os.Getenv("KS_BOOTSTRAP_ADMIN_LOGIN"),
		LoginDomain:                   os.Getenv("KS_LOGIN_DOMAIN"),
		BootstrapAdminPassword:        os.Getenv("KS_BOOTSTRAP_ADMIN_PASSWORD"),
		BackupDir:                     getenv("KS_BACKUP_DIR", ""),
		SecretsKey:                    getenv("KS_SECRETS_KEY", ""),
		MonitorToken:                  strings.TrimSpace(os.Getenv("KS_MONITOR_TOKEN")),
		RateLimitEnabled:              getbool("KS_RATE_LIMIT_ENABLED", true),
		TrustProxy:                    getbool("KS_TRUST_PROXY", false),
		AppDBPassword:                 os.Getenv("KS_APP_DB_PASSWORD"),
		GraphOwnerDatabaseURL:         os.Getenv("KS_GRAPH_OWNER_DATABASE_URL"),
		GraphAppPassword:              os.Getenv("KS_GRAPH_APP_PASSWORD"),
		RateLimitReadPerMin:           getint("KS_RATE_LIMIT_READ_PER_MIN", 600),
		RateLimitReadBurst:            getint("KS_RATE_LIMIT_READ_BURST", 120),
		RateLimitWritePerMin:          getint("KS_RATE_LIMIT_WRITE_PER_MIN", 120),
		RateLimitWriteBurst:           getint("KS_RATE_LIMIT_WRITE_BURST", 40),
		RateLimitLoginPerMin:          getint("KS_RATE_LIMIT_LOGIN_PER_MIN", 10),
		RateLimitLoginBurst:           getint("KS_RATE_LIMIT_LOGIN_BURST", 5),
		MemoryTTLDays:                 getint("KS_MEMORY_TTL_DAYS", 30),
		OutboundCAFile:                getenv("KS_OUTBOUND_CA_FILE", ""),
		YouTrackURL:                   getenv("KS_YOUTRACK_URL", ""),
		YouTrackToken:                 getenv("KS_YOUTRACK_TOKEN", ""),
		ForgejoURL:                    getenv("KS_FORGEJO_URL", ""),
		ForgejoToken:                  getenv("KS_FORGEJO_TOKEN", ""),
		GitDocsSecret:                 getenv("KS_GITDOCS_SECRET", ""),
		GitDocsDept:                   getenv("KS_GITDOCS_DEPARTMENT", ""),
		GitDocsPaths:                  getenv("KS_GITDOCS_PATHS", ""),
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getdur(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return fallback
}

func getint(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

// getfloat reads a number. Unlike getint, a value that is not one is not
// replaced by the fallback but kept as NaN, so the consumer refuses it loudly.
func getfloat(key string, fallback float64) float64 {
	if v := os.Getenv(key); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return math.NaN()
		}
		return f
	}
	return fallback
}

func getbool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return fallback
}
