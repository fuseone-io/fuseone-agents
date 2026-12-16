-- What a ruling judged, kept so a person can see what changed.
--
-- A ruling names the definition it was about by digest. The catalogue keeps
-- only the definition on offer now, so once a server replaced one, nobody
-- could say whether a comma moved or the tool grew a `force` argument.
--
-- Addressed by content: the digest names these exact bytes, so a row is
-- written once and never updated. Text and not jsonb for the schema, because
-- jsonb refuses an escaped NUL that a server may legally send, and because it
-- is shown as it was offered.
create table if not exists tool_definitions (
    digest text primary key,
    tool text not null,
    description text not null,
    input_schema text not null,
    first_seen_at timestamptz not null default now()
);

-- Which conversation has been told that a server changed a classified tool.
--
-- One row per conversation and change, because that is what is delivered once:
-- one conversation refusing a message must not repeat it in the others. What
-- is refused is decided by the catalogue and the rulings; this is only who has
-- heard. A row stays after the change is reviewed, so a server answering from
-- two versions in turn is not a message a minute.
create table if not exists tool_change_notices (
    channel text not null,
    conversation text not null,
    tool text not null,
    ruled_digest text not null,
    offered_digest text not null,

    -- Until not_before, a worker is sending it or a failed send is waiting.
    owner text not null,
    not_before timestamptz not null,
    sent_at timestamptz,

    primary key (channel, conversation, tool, ruled_digest, offered_digest)
);
