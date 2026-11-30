-- 0036_document_approval_guard.sql — the approval columns are admin/supervisor
-- business, enforced by the database.
--
-- Until now only the Go handlers kept a creator from approving their own
-- document: the documents_update policy lets the creator write every column, so
-- a client talking to the REST endpoint of the database could have set
-- approved_at itself. This trigger closes that for every signed-in caller
-- (current_user = authenticated); the app's own privileged connection and
-- service_role are not the concern here.
--
--   * A new document may start approved only when the switch is off or the
--     caller is admin/supervisor (who choose, see ingest.decideApproval).
--   * approved_at / approved_by_name change only through admin/supervisor
--     (approve). A creator's ordinary edit does not touch them.
--   * A rejection (rejected_* set) is admin/supervisor only. CLEARING it is the
--     creator's revision (ingest.updateChunks) and stays open to whoever may
--     write the document.

begin;

create or replace function knowledge.documents_guard_approval() returns trigger
  language plpgsql set search_path = '' as $$
begin
  if current_user <> 'authenticated' or knowledge.can_see_all() then
    return new;
  end if;

  if tg_op = 'INSERT' then
    if new.approved_at is not null and knowledge.approval_required() then
      raise exception 'only an admin or supervisor may create an approved document while approval is required'
        using errcode = '42501';
    end if;
    if new.rejected_at is not null then
      raise exception 'only an admin or supervisor may reject a document' using errcode = '42501';
    end if;
  else
    if new.approved_at is distinct from old.approved_at
       or new.approved_by_name is distinct from old.approved_by_name then
      raise exception 'only an admin or supervisor may change the approval of a document'
        using errcode = '42501';
    end if;
    if new.rejected_at is not null
       and (new.rejected_at is distinct from old.rejected_at
            or new.rejected_reason is distinct from old.rejected_reason
            or new.rejected_by_name is distinct from old.rejected_by_name) then
      raise exception 'only an admin or supervisor may reject a document' using errcode = '42501';
    end if;
  end if;
  return new;
end;
$$;

create trigger documents_guard_approval
  before insert or update on public.documents
  for each row execute function knowledge.documents_guard_approval();

commit;
