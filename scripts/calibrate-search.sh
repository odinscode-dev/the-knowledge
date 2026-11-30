#!/usr/bin/env bash
# calibrate-search.sh — measures where a query's embedding actually lands
# against the CURRENT corpus's own chunk embeddings: minimum/median distance
# and what share of all chunks fall under a few candidate distance
# thresholds. This replaces doing the same analysis by hand (curl the
# embedding service, paste the vector into psql, ad hoc) with a rerunnable
# command — the point being that a distance threshold meaningful for one
# corpus size/shape can become meaningless as the corpus grows, so
# "calibrated once, trusted forever" is exactly the mistake that led here.
# (backend/internal/search/search.go no longer uses a distance cutoff to
# exclude search results — this script is for judging shadowVectorMaxDistance,
# the one remaining threshold, used only by the security shadow query).
#
# Usage: ./scripts/calibrate-search.sh "query one" ["query two" ...]
# Pass a handful of queries that represent what you want to sanity-check:
# a real, relevant term from your own corpus; something loosely related;
# and outright gibberish. Compare their min/median distance and how many
# chunks fall under each threshold — a gibberish query landing as close as a
# relevant one means the corpus is dense enough that shadowVectorMaxDistance
# needs to come down (see search.go's doc comment on that constant).
#
# Run from the deployment directory (docker compose must resolve the running
# stack: db + embeddings services) — same "check pwd" rule as any other
# docker compose operation on this project (see CLAUDE.md's Docker-Compose-
# Gefahr section: this project's dev checkout and its deployed copy share a
# compose project name).
set -euo pipefail
cd "$(dirname "$0")/.."

if [ "$#" -eq 0 ]; then
  echo "usage: $0 \"query one\" [\"query two\" ...]" >&2
  echo "example: $0 \"a real, relevant term from your corpus\" \"complete gibberish qzxvpl\"" >&2
  exit 1
fi

echo "corpus size (embedded chunks):"
docker compose exec -T db psql -U postgres -d postgres -tA -c \
  "select count(*) from public.document_chunks where embedding is not null;"
echo

for query in "$@"; do
  echo "=== \"$query\" ==="

  # The embeddings service has no port published to the host — db is on the
  # same compose network and happens to have curl, so it doubles as the
  # relay rather than spinning up a throwaway container for one HTTP call.
  vector_json=$(docker compose exec -T db curl -s -X POST http://embeddings/embed \
    -H "Content-Type: application/json" \
    -d "$(python3 -c 'import json, sys; print(json.dumps({"inputs": [sys.argv[1]]}))' "$query")")

  literal=$(python3 -c '
import json, sys
vec = json.loads(sys.argv[1])[0]
print("[" + ",".join(str(x) for x in vec) + "]")
' "$vector_json")

  docker compose exec -T db psql -U postgres -d postgres -v ON_ERROR_STOP=1 -c "
    with d as (
      select c.embedding <=> '$literal'::vector as dist
      from public.document_chunks c
      where c.embedding is not null
    )
    select
      min(dist) as min_dist,
      percentile_cont(0.5) within group (order by dist) as median_dist,
      count(*) filter (where dist <= 0.4) as under_0_40,
      count(*) filter (where dist <= 0.5) as under_0_50,
      count(*) filter (where dist <= 0.6) as under_0_60,
      count(*) filter (where dist <= 0.7) as under_0_70,
      count(*) as total
    from d;
  "
  echo
done
