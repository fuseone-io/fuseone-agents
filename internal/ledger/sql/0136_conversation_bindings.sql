-- A binding made inside one conversation: the account speaks for its person there and
-- nowhere else on the connection.
--
-- Its own kind, so a binary that does not know it reads nothing from it: an older replica,
-- or a rollback, refuses the person in that conversation rather than reading the row as a
-- binding for every conversation.
--
-- The key is the conversation's own key, then a slash, then the account. An account never
-- holds a slash, so the last one ends the conversation's half.
create or replace function conversation_identity_conversation(key text) returns text
language sql immutable as $$
    select case when position('/' in key) = 0 then key
                else left(key, length(key) - position('/' in reverse(key))) end
$$;

-- A binding always has its conversation, enforced where every writer has to pass. The row
-- is shared, so a removal of the conversation waits for the binding and then takes it.
create or replace function settings_conversation_binding_needs_conversation() returns trigger
language plpgsql as $$
begin
    perform 1 from settings c
    where c.kind = 'channel_conversation' and c.name = conversation_identity_conversation(new.name)
    for share;
    if not found then
        raise exception 'no conversation for the binding %', new.name using errcode = '23503';
    end if;
    return new;
end;
$$;

-- Removing a conversation takes its bindings, whichever binary removes it: the same id
-- configured again later must not find people bound by somebody who meant the old one.
-- Each one goes on the trail with who it spoke for.
create or replace function settings_conversation_takes_its_bindings() returns trigger
language plpgsql as $$
begin
    with gone as (
        delete from settings b
        where b.kind = 'channel_conversation_identity'
          and conversation_identity_conversation(b.name) = old.name
        returning b.name, b.value
    )
    insert into admin_events (principal_id, action, target, detail)
    select '', 'channel.identity.unbound', gone.name,
           jsonb_build_object('reason', 'conversation removed', 'principal', gone.value->>'principal')
    from gone;
    return old;
end;
$$;

drop trigger if exists settings_conversation_binding_needs_conversation on settings;
create trigger settings_conversation_binding_needs_conversation
    before insert or update on settings
    for each row when (new.kind = 'channel_conversation_identity')
    execute function settings_conversation_binding_needs_conversation();

drop trigger if exists settings_conversation_takes_its_bindings on settings;
create trigger settings_conversation_takes_its_bindings
    after delete on settings
    for each row when (old.kind = 'channel_conversation')
    execute function settings_conversation_takes_its_bindings();
