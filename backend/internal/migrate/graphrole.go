package migrate

import (
	"context"
	"crypto/rand"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// GraphRole is the login the running server uses for the graph database (the
// separate Apache AGE instance). Unlike the graph instance's bootstrap user — a
// superuser there, as in every postgres image — it can do nothing but run
// cypher() on the knowledge graph: no COPY ... PROGRAM, no file access, no new
// roles or extensions.
const GraphRole = "ks_graph"

// graphRoleSQL is idempotent. It is run by the owner of the graph database, on
// every start of the migrate step, for fresh and existing instances alike.
//
// What the role needs, found by trying it against a real AGE instance:
//   - USAGE on ag_catalog and SELECT/EXECUTE/sequences there, to resolve cypher()
//     and read the catalog;
//   - the graph's own schema (knowledge) and its tables: AGE creates a table per
//     label inside it when a new vertex or edge label first appears, so the role
//     owns the schema and its tables and may use its sequences;
//   - a search_path with ag_catalog, since it cannot run `LOAD 'age'` (the
//     library is preloaded by the server instead, see docker-compose.yml).
const graphRoleSQL = `
do $$ begin
  if not exists (select 1 from pg_roles where rolname = 'ks_graph') then
    create role ks_graph login nosuperuser nocreatedb nocreaterole noinherit;
  end if;
end $$;

grant usage on schema ag_catalog to ks_graph;
grant select on all tables in schema ag_catalog to ks_graph;
grant execute on all functions in schema ag_catalog to ks_graph;
grant usage, select, update on all sequences in schema ag_catalog to ks_graph;

do $$
declare r record;
begin
  if exists (select 1 from pg_namespace where nspname = 'knowledge') then
    alter schema knowledge owner to ks_graph;
    for r in select c.relname from pg_class c join pg_namespace n on n.oid = c.relnamespace
             where n.nspname = 'knowledge' and c.relkind = 'r' loop
      execute format('alter table knowledge.%I owner to ks_graph', r.relname);
    end loop;
    grant all on all sequences in schema knowledge to ks_graph;
  end if;
end $$;

alter role ks_graph set search_path = ag_catalog, "$user", public;
`

// SetupGraphRole creates the graph login if it is missing, gives it exactly the
// rights above and sets its password (as a SCRAM-SHA-256 verifier, never as plain
// text in a statement). pool is connected as the graph database's owner.
func SetupGraphRole(ctx context.Context, pool *pgxpool.Pool, password string) error {
	if err := validateRolePassword("KS_GRAPH_APP_PASSWORD", password); err != nil {
		return err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("graph database: %w", err)
	}
	defer conn.Release()
	// Simple protocol: the script holds several statements.
	if err := conn.Conn().PgConn().Exec(ctx, graphRoleSQL).Close(); err != nil {
		return fmt.Errorf("set up the %s role: %w", GraphRole, err)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("salt: %w", err)
	}
	verifier, err := scramVerifier(password, salt, scramIterations)
	if err != nil {
		return err
	}
	if _, err := conn.Exec(ctx, "alter role "+GraphRole+" password '"+verifier+"'"); err != nil {
		return fmt.Errorf("set the password of %s: %w", GraphRole, err)
	}
	return nil
}
