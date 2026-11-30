package rlstest

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/odinscode-dev/the-knowledge/internal/graph"
)

// The graph database (Apache AGE, the same image and init script as
// docker-compose.yml) is started only by the tests that need it, once.
var (
	graphOnce   sync.Once
	graphClient *graph.Client
	graphSkip   string
)

// requireGraph returns a client for a throwaway AGE graph database, or skips
// the calling test when it could not be started.
func requireGraph(t *testing.T) *graph.Client {
	t.Helper()
	requireDB(t)
	graphOnce.Do(func() {
		client, err := startGraph(context.Background())
		if err != nil {
			graphSkip = fmt.Sprintf("graph database not available: %v", err)
			return
		}
		graphClient = client
	})
	if graphClient == nil {
		if os.Getenv("KS_RLS_REQUIRED") == "1" {
			t.Fatal(graphSkip)
		}
		t.Skip(graphSkip)
	}
	return graphClient
}

func startGraph(ctx context.Context) (*graph.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	container, err := postgres.Run(ctx,
		"apache/age:release_PG16_1.6.0",
		postgres.WithDatabase("knowledge_graph"),
		postgres.WithUsername("graph"),
		postgres.WithPassword("graph"),
		postgres.WithInitScripts("../../../graph-db/init.sql"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(90*time.Second),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("start container: %w", err)
	}
	// Removed by Ryuk when the test process exits, like the main database.
	url, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return nil, fmt.Errorf("connection string: %w", err)
	}
	return graph.Open(ctx, url)
}
