-- A binding made inside one conversation: the account speaks for its person there and
-- nowhere else on the connection.
--
-- Its own kind, so a binary that does not know it reads nothing from it: an older replica,
-- or a rollback, refuses the person in that conversation rather than reading the row as a
-- binding for every conversation.
--
-- Two rules hold for every writer, this binary, an older one, or plain SQL, and under any
-- isolation level. Under REPEATABLE READ a writer reads the snapshot its first statement
-- took, and that statement is the lock it waited on, so a check the application reads
-- after its lock can be older than the writer it waited for. A key and a foreign key are
-- judged against what is committed, and are what these rules stand on:
--
--   one account is one person on a connection: linked on the connection, or linked in any
--   number of its conversations to the same person, never both and never two people;
--
--   a binding in a conversation has its conversation, and goes when the conversation goes.

-- The tables below are filled from what is stored, then kept by triggers. A writer of the
-- previous binary that commits between the two would change settings with nothing
-- recording it, so the fill waits for every writer of settings, and the lock is held until
-- the triggers are in place. The lock is what makes the fill read after them: LOCK takes
-- no snapshot, so whatever the isolation the first snapshot is taken once it is granted.
-- READ COMMITTED is asked for as well, so each statement reads what committed before it
-- whatever the database's default; that is a second belt, not the one the test can see.
set transaction isolation level read committed;
lock table settings in share row exclusive mode;

-- The key is the conversation's own key, then a slash, then the account. An account never
-- holds a slash, so the last one ends the conversation's half.
create or replace function conversation_identity_conversation(key text) returns text
language sql immutable as $$
    select case when position('/' in key) = 0 then key
                else left(key, length(key) - position('/' in reverse(key))) end
$$;

-- The account a binding of either kind holds, named as the connection's binding names it:
-- connection, slash, account. A conversation's key starts with the connection's length in
-- bytes of UTF-8, as Go counts it, so the name is cut from the bytes: counted in
-- characters, a name with an accent would be cut short and the account held under a name
-- no binding on the connection has.
create or replace function channel_binding_account(kind text, key text) returns text
language sql immutable as $$
    select case when kind = 'channel_identity' then key
                else convert_from(substring(convert_to(key, 'UTF8')
                                            from length(split_part(key, ':', 1)) + 2
                                            for split_part(key, ':', 1)::int), 'UTF8')
                     || '/' || substr(key, length(key) - position('/' in reverse(key)) + 2) end
$$;

-- Who each bound account speaks for, and by how many bindings. One row per account is the
-- rule: the primary key is what makes two writers that each found it free collide.
create table if not exists channel_account_holders (
    account       text primary key,
    principal     text not null,
    on_connection boolean not null,
    bindings      integer not null check (bindings > 0)
);

insert into channel_account_holders (account, principal, on_connection, bindings)
select name, coalesce(value->>'principal', ''), true, 1
from settings
where kind = 'channel_identity' and scope_kind = 'installation' and company_id = '' and area_id = ''
on conflict (account) do nothing;

-- A conversation by the key its bindings name, so that a binding can reference it.
create table if not exists channel_conversation_names (name text primary key);

insert into channel_conversation_names (name)
select name from settings where kind = 'channel_conversation'
on conflict (name) do nothing;

create table if not exists channel_conversation_binding_names (
    name         text primary key,
    conversation text not null references channel_conversation_names (name) on delete cascade
);

create or replace function channel_account_claim(acct text, who text, everywhere boolean) returns void
language plpgsql as $$
begin
    insert into channel_account_holders as h (account, principal, on_connection, bindings)
    values (acct, who, everywhere, 1)
    on conflict (account) do update set bindings = h.bindings + 1
        where h.principal = excluded.principal and not h.on_connection and not excluded.on_connection;
    if not found then
        raise exception 'the account % already speaks for somebody on this connection', acct
            using errcode = '23505', constraint = 'channel_account_one_person';
    end if;
end;
$$;

create or replace function channel_account_release(acct text) returns void
language plpgsql as $$
begin
    delete from channel_account_holders where account = acct and bindings = 1;
    if not found then
        update channel_account_holders set bindings = bindings - 1 where account = acct;
    end if;
end;
$$;

-- Every binding where PrincipalFor reads one, the installation's own position, holds its
-- account; a row anywhere else grants nobody and holds nothing. One in a conversation also
-- names its conversation. A rewrite of the same row releases and claims again, so a
-- binding can be given to another person when it is the account's only one.
create or replace function settings_binding_holds_its_account() returns trigger
language plpgsql as $$
begin
    if tg_op <> 'INSERT' and old.scope_kind = 'installation' and old.company_id = '' and old.area_id = ''
       and old.kind in ('channel_identity', 'channel_conversation_identity') then
        perform channel_account_release(channel_binding_account(old.kind, old.name));
        if old.kind = 'channel_conversation_identity'
           and (tg_op = 'DELETE' or new.kind <> old.kind or new.name <> old.name) then
            delete from channel_conversation_binding_names where name = old.name;
        end if;
    end if;
    if tg_op <> 'DELETE' and new.scope_kind = 'installation' and new.company_id = '' and new.area_id = ''
       and new.kind in ('channel_identity', 'channel_conversation_identity') then
        perform channel_account_claim(channel_binding_account(new.kind, new.name),
            coalesce(new.value->>'principal', ''), new.kind = 'channel_identity');
        if new.kind = 'channel_conversation_identity' then
            insert into channel_conversation_binding_names (name, conversation)
            values (new.name, conversation_identity_conversation(new.name))
            on conflict (name) do nothing;
        end if;
    end if;
    return null;
end;
$$;

create or replace function settings_conversation_names_follow() returns trigger
language plpgsql as $$
begin
    if tg_op <> 'INSERT' and old.kind = 'channel_conversation'
       and (tg_op = 'DELETE' or new.kind <> old.kind or new.name <> old.name) then
        delete from channel_conversation_names where name = old.name;
    end if;
    if tg_op <> 'DELETE' and new.kind = 'channel_conversation' then
        insert into channel_conversation_names (name) values (new.name) on conflict (name) do nothing;
    end if;
    return null;
end;
$$;

-- A conversation gone takes its bindings, whichever binary removed it: the same id
-- configured again must not find people bound by somebody who meant the old one. This
-- binary withdraws them itself first, recording who; what reaches here came from a writer
-- that did not, and goes on the trail with nobody named.
create or replace function channel_conversation_binding_gone() returns trigger
language plpgsql as $$
begin
    with gone as (
        delete from settings b
        where b.scope_kind = 'installation' and b.kind = 'channel_conversation_identity'
          and b.name = old.name
        returning b.name, b.value
    )
    insert into admin_events (principal_id, action, target, detail)
    select '', 'channel.identity.unbound', gone.name,
           jsonb_build_object('reason', 'conversation removed', 'principal', gone.value->>'principal')
    from gone;
    return null;
end;
$$;

-- What the row triggers keep, a truncate of settings empties too.
create or replace function settings_truncated_takes_holders() returns trigger
language plpgsql as $$
begin
    truncate channel_account_holders, channel_conversation_binding_names, channel_conversation_names;
    return null;
end;
$$;

drop trigger if exists settings_binding_claims on settings;
create trigger settings_binding_claims after insert on settings
    for each row when (new.kind in ('channel_identity', 'channel_conversation_identity'))
    execute function settings_binding_holds_its_account();
drop trigger if exists settings_binding_reclaims on settings;
create trigger settings_binding_reclaims after update on settings
    for each row when (old.kind in ('channel_identity', 'channel_conversation_identity')
                    or new.kind in ('channel_identity', 'channel_conversation_identity'))
    execute function settings_binding_holds_its_account();
drop trigger if exists settings_binding_releases on settings;
create trigger settings_binding_releases after delete on settings
    for each row when (old.kind in ('channel_identity', 'channel_conversation_identity'))
    execute function settings_binding_holds_its_account();

drop trigger if exists settings_conversation_named on settings;
create trigger settings_conversation_named after insert on settings
    for each row when (new.kind = 'channel_conversation')
    execute function settings_conversation_names_follow();
drop trigger if exists settings_conversation_renamed on settings;
create trigger settings_conversation_renamed after update on settings
    for each row when (old.kind = 'channel_conversation' or new.kind = 'channel_conversation')
    execute function settings_conversation_names_follow();
drop trigger if exists settings_conversation_unnamed on settings;
create trigger settings_conversation_unnamed after delete on settings
    for each row when (old.kind = 'channel_conversation')
    execute function settings_conversation_names_follow();

drop trigger if exists channel_conversation_binding_gone on channel_conversation_binding_names;
create trigger channel_conversation_binding_gone after delete on channel_conversation_binding_names
    for each row execute function channel_conversation_binding_gone();

drop trigger if exists settings_truncated_takes_holders on settings;
create trigger settings_truncated_takes_holders after truncate on settings
    for each statement execute function settings_truncated_takes_holders();
