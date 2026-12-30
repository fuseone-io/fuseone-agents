set transaction isolation level read committed;

-- NT-026: an ask ends opened or refused, never both.
--
-- Both outcomes of an idempotency key write one row here, keyed by the key, so exactly one
-- lands at any isolation: a second insert waits for the first and then fails or skips.
-- Opening writes `opened`, from the trigger that already claims the key in run_openings
-- (0126), whichever binary inserted the opening. Refusing an ask writes `closed`, in the
-- transaction that settles it. An opening under a closed key fails on this table's primary
-- key, whose name does not carry "idem_key", so no binary mistakes it for the idempotency
-- conflict it answers with a run.
--
-- The migrator runs a file in one transaction, so the first statement above sets it to read
-- committed: at repeatable read both backfill passes would read one snapshot, and an opening
-- an older binary committed between them would be missed by both.
--
-- Keys, outcomes and times only. A key is what run_openings already holds for it.
create table idem_outcomes (
    idem_key text not null,
    outcome  text not null check (outcome in ('opened', 'closed')),
    at       timestamptz not null default now(),
    constraint idem_outcomes_pkey primary key (idem_key)
);

-- A closed key stays closed and an opened one stays the run's.
create function idem_outcomes_written_once() returns trigger
language plpgsql as $$
begin
    raise exception 'idem_outcomes is written once: % rejected for %', tg_op, old.idem_key;
end;
$$;

create trigger idem_outcomes_no_update
    before update on idem_outcomes
    for each row execute function idem_outcomes_written_once();

create trigger idem_outcomes_no_delete
    before delete on idem_outcomes
    for each row execute function idem_outcomes_written_once();

-- First pass: every key an opening already claimed, without holding up openings.
insert into idem_outcomes (idem_key, outcome)
select idem_key, 'opened' from run_openings
on conflict (idem_key) do nothing;

create or replace function claim_run_opening() returns trigger
language plpgsql as $$
begin
    insert into run_openings (idem_key, run_id) values (new.idem_key, new.run_id);
    insert into idem_outcomes (idem_key, outcome) values (new.idem_key, 'opened');
    return new;
end;
$$;

-- Replacing the function is not visible to other sessions until this commits, so an
-- opening that ran after the second pass read and before the commit would claim its key
-- under the old function and no outcome. Holding openings off from here to the commit
-- closes that window: what committed before the lock, the second pass reads; what comes
-- after it runs under the new function.
lock table run_steps in share row exclusive mode;

-- Second pass: openings that committed after the first.
insert into idem_outcomes (idem_key, outcome)
select idem_key, 'opened' from run_openings
on conflict (idem_key) do nothing;
