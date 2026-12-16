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

-- Rulings overtaken by a new definition, so people are told once per change.
--
-- A projection: the catalogue and the rulings decide what is refused, and
-- this only remembers what has been said about it. An announced row stays, so
-- a server answering from two versions in turn is not a message a minute.
create table if not exists tool_ruling_lapses (
    tool text not null,
    ruled_digest text not null,
    offered_digest text not null,

    server text not null,
    company_id text not null,
    area_id text not null,
    detected_at timestamptz not null default now(),

    announced_at timestamptz,
    lease_owner text not null default '',
    lease_until timestamptz,

    primary key (tool, ruled_digest, offered_digest)
);

create index if not exists tool_ruling_lapses_pending_idx
    on tool_ruling_lapses (server, tool)
    where announced_at is null;
