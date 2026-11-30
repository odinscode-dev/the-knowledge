package rlstest

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/odinscode-dev/the-knowledge/internal/search"
)

// once the read policy is cheap the planner uses the HNSW index, which
// hands back at most ef_search (40) candidates BEFORE the visibility filter.
// A caller who may see a third of the corpus then gets about a third of those
// 40, however many visible chunks are nearer than the rest. Iterative scan
// (search.ApplyVectorScanSettings) keeps scanning until the LIMIT is met. This
// test pins that behaviour: with the setting the restricted caller gets the
// whole pool, without it far less, so it fails if the setting is ever dropped
// or the image ships a pgvector that lacks it.
func TestVectorScan_RestrictedCallerGetsFullPool(t *testing.T) {
	requireDB(t)

	author := newUser(t, "user2")
	restricted := newUser(t, "user2")
	admin := newUser(t, "admin")
	group := newGroup(t, "recall")
	addMember(t, restricted, group)
	open := newDepartment(t, "recall-open", "approved", "")
	attachGroup(t, open, group)
	closedA := newDepartment(t, "recall-closed-a", "approved", "")
	closedB := newDepartment(t, "recall-closed-b", "approved", "")

	// 300 one-chunk documents, a third in each department; every embedding is
	// the same point plus noise, so all of them are "near" and the nearest 50
	// are spread over all three departments.
	depts := []string{open, closedA, closedB}
	for i := 0; i < 300; i++ {
		id := newDocument(t, "recall", author, true, depts[i%3])
		if _, err := adminDB.Pool().Exec(ctx(),
			`insert into public.document_chunks (document_id, chunk_index, content, embedding)
			 select $1::uuid, 0, 'c', (select array_agg((0.5 + random() * 0.1)::float4) from generate_series(1, 1024))::vector`,
			id); err != nil {
			t.Fatalf("seed chunk: %v", err)
		}
	}

	// The vector arm of hybridSQL, without its other filters.
	const arm = `select c.id from public.document_chunks c
		where c.embedding is not null
		order by c.embedding <=> (select array_agg((0.5 + random() * 0.1)::float4) from generate_series(1, 1024))::vector
		limit 50`

	count := func(userID string, iterative bool) int {
		t.Helper()
		n := 0
		err := testDB.WithUser(ctx(), claims(userID), func(tx pgx.Tx) error {
			// 300 rows: without this the planner prefers a sequential scan, which
			// is exact, and the test would prove nothing about the index.
			if _, err := tx.Exec(ctx(), `set local enable_seqscan = off`); err != nil {
				return err
			}
			if iterative {
				if err := search.ApplyVectorScanSettings(ctx(), tx); err != nil {
					return err
				}
			}
			rows, err := tx.Query(ctx(), arm)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				n++
			}
			return rows.Err()
		})
		if err != nil {
			t.Fatalf("vector arm: %v", err)
		}
		return n
	}

	for name, uid := range map[string]string{"restricted user": restricted, "admin": admin} {
		if got := count(uid, true); got != 50 {
			t.Errorf("%s with iterative scan: %d chunks, want the full pool of 50", name, got)
		}
	}
	// The control: without the setting the index stops at ef_search (40) before
	// the filter, so the restricted caller ends up with a fraction of the pool.
	if got := count(restricted, false); got >= 50 {
		t.Errorf("restricted user without iterative scan: %d chunks, want fewer than 50 (the control no longer shows the problem)", got)
	} else {
		t.Logf("control: restricted user without iterative scan gets %d of 50", got)
	}
}
