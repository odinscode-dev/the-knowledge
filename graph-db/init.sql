-- Apache AGE setup for the GraphRAG graph store (internal/graph). Runs once,
-- only against a freshly initialized data directory (docker-compose.yml
-- mounts this into /docker-entrypoint-initdb.d/) — never re-applied on a
-- container restart, so it is not a migration and stays this simple.
CREATE EXTENSION IF NOT EXISTS age;
LOAD 'age';
SET search_path = ag_catalog, "$user", public;

SELECT create_graph('knowledge');
