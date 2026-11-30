-- Run after a graph database was restored from a dump.
--
-- Apache AGE identifies a graph by the object id (oid) of its schema, stored in
-- ag_catalog.ag_graph.graphid and in every ag_catalog.ag_label.graph. A dump
-- carries the OLD numbers, but the restore creates the schema under a NEW oid, so
-- every cypher() query on the restored graph fails with "graph with oid … does not
-- exist". This points the catalog at the schema's real oid. Idempotent.
begin;
alter table ag_catalog.ag_label drop constraint if exists fk_graph_oid;
update ag_catalog.ag_graph g set graphid = n.oid
  from pg_namespace n where n.nspname = g.namespace::text and g.graphid <> n.oid;
update ag_catalog.ag_label l set graph = g.graphid
  from ag_catalog.ag_graph g where l.graph <> g.graphid;
alter table ag_catalog.ag_label add constraint fk_graph_oid
  foreign key (graph) references ag_catalog.ag_graph(graphid);
commit;
