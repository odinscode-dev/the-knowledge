package graph

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/odinscode-dev/the-knowledge/internal/migrate"
)

const graphRolePassword = "graph-role-password-0123456789"

// startAGE starts a real Apache AGE instance the way docker-compose.yml does:
// the library preloaded, graph-db/init.sql applied, `graph` the bootstrap
// (super)user. Skips when Docker is not available.
func startAGE(t *testing.T) (ownerURL string) {
	t.Helper()
	initSQL, err := os.ReadFile("../../../graph-db/init.sql")
	if err != nil {
		t.Fatalf("read init.sql: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	c, err := postgres.Run(ctx, "apache/age:release_PG16_1.6.0",
		postgres.WithDatabase("knowledge_graph"), postgres.WithUsername("graph"), postgres.WithPassword("owner-pw"),
		testcontainers.WithCmd("postgres", "-c", "shared_preload_libraries=age"),
		testcontainers.WithFiles(testcontainers.ContainerFile{
			ContainerFilePath: "/docker-entrypoint-initdb.d/99-init.sql", Reader: bytesReader(initSQL), FileMode: 0o644,
		}),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(90*time.Second)),
	)
	if err != nil {
		t.Skipf("AGE container not available: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(c) })
	u, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func withUser(t *testing.T, raw, user, password string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(user, password)
	return u.String()
}

// the backend logs in to the graph database as a login that can run
// cypher() on the knowledge graph and nothing else — also over a graph that an
// older instance filled as the owner.
func TestGraphRole_WorksAndIsContained(t *testing.T) {
	ownerURL := startAGE(t)
	ctx := context.Background()

	// An existing instance: the graph already has data, written as the owner.
	owner, err := Open(ctx, ownerURL)
	if err != nil {
		t.Fatalf("open as owner: %v", err)
	}
	if err := owner.UpsertDocumentNode(ctx, "doc-old", "Alt"); err != nil {
		t.Fatalf("seed as owner: %v", err)
	}
	owner.Close()

	pool, err := pgxpool.New(ctx, ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for i := 0; i < 2; i++ { // idempotent: the migrate step runs on every start
		if err := migrate.SetupGraphRole(ctx, pool, graphRolePassword); err != nil {
			t.Fatalf("SetupGraphRole (run %d): %v", i+1, err)
		}
	}

	appURL := withUser(t, ownerURL, migrate.GraphRole, graphRolePassword)
	c, err := Open(ctx, appURL)
	if err != nil {
		t.Fatalf("open as %s: %v", migrate.GraphRole, err)
	}
	defer c.Close()

	// Everything the server does with the graph, including a label that is new.
	if err := c.UpsertDocumentNode(ctx, "doc-new", "Neu"); err != nil {
		t.Fatalf("UpsertDocumentNode: %v", err)
	}
	if err := c.UpsertEntity(ctx, Entity{ID: "person:anna", Name: "Anna", Type: "person"}); err != nil {
		t.Fatalf("UpsertEntity: %v", err)
	}
	if err := c.UpsertRelation(ctx, "doc-new", Relation{FromID: "doc-new", ToID: "person:anna", Type: "brand_new_relation_type"}); err != nil {
		t.Fatalf("UpsertRelation: %v", err)
	}
	if err := c.RenameDocumentNode(ctx, "doc-old", "Alt, umbenannt"); err != nil {
		t.Fatalf("the graph the owner filled must stay usable: %v", err)
	}
	if _, err := c.Traverse(ctx, "Anna", 2); err != nil {
		t.Fatalf("Traverse: %v", err)
	}
	if _, err := c.DocumentEdges(ctx, "doc-new"); err != nil {
		t.Fatalf("DocumentEdges: %v", err)
	}
	// The relation above names an entity that does not exist ("doc-new" is not a node id), so
	// it creates no edge; this one links the document's own node to Anna.
	if err := c.UpsertRelation(ctx, "doc-new", Relation{FromID: DocumentNodeID("doc-new"), ToID: "person:anna", Type: "mentions"}); err != nil {
		t.Fatalf("UpsertRelation from the document node: %v", err)
	}
	withEdges, err := c.DocumentsWithEdges(ctx)
	if err != nil {
		t.Fatalf("DocumentsWithEdges: %v", err)
	}
	if !contains(withEdges, "doc-new") || contains(withEdges, "doc-old") {
		t.Fatalf("DocumentsWithEdges = %v, want doc-new (it states a relation) and not doc-old (it states none)", withEdges)
	}
	if err := c.UpsertRelation(ctx, "doc-new", Relation{FromID: DocumentNodeID("doc-new"), ToID: DocumentNodeID("doc-old"), Type: "relates_to"}); err != nil {
		t.Fatalf("UpsertRelation to another document: %v", err)
	}
	refs, err := c.DocumentReferences(ctx)
	if err != nil {
		t.Fatalf("DocumentReferences: %v", err)
	}
	if len(refs) != 1 || refs[0] != (DocumentReference{From: "doc-new", To: "doc-old"}) {
		t.Fatalf("DocumentReferences = %v, want exactly doc-new -> doc-old", refs)
	}
	if err := c.DeleteDocument(ctx, "doc-new"); err != nil {
		t.Fatalf("DeleteDocument: %v", err)
	}

	// And nothing beyond that.
	conn, err := pgx.Connect(ctx, appURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	for _, stmt := range []string{
		`COPY (select 1) TO PROGRAM 'id'`,
		`select pg_read_file('/etc/passwd')`,
		`create extension file_fdw`,
		`create role intruder`,
		`create database intruder`,
		`alter role graph superuser`,
	} {
		_, err := conn.Exec(ctx, stmt)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%q must be refused (42501), got %v", stmt, err)
		}
	}
	var super bool
	if err := conn.QueryRow(ctx, `select rolsuper from pg_roles where rolname = current_user`).Scan(&super); err != nil || super {
		t.Errorf("the graph login must not be a superuser (super=%v, err=%v)", super, err)
	}
}

func bytesReader(b []byte) *bytesReaderT { return &bytesReaderT{b: b} }

type bytesReaderT struct {
	b []byte
	i int
}

func (r *bytesReaderT) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, errEOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

var errEOF = io.EOF
