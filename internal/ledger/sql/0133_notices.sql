-- Agent notices waiting to be posted, and what became of them (NT-022).
--
-- One row per accepted $fuseone.notify call, keyed by the run and the call's
-- idempotency key, so a repeated call finds its row and queues nothing. The
-- words are not here: text_ref and text_digest point at the run's content,
-- and this table, its logs and its metrics hold no text a model wrote.
--
-- Not in the ledger, for the reason channel_deliveries is not: whether Slack
-- took a message is a fact about a network, not about the agent's conduct.
-- The ledger already records the call and its result.
create table if not exists notices (
    run_id        text        not null,
    call_key      text        not null,
    company_id    text        not null,
    area_id       text        not null,
    agent_id      text        not null,
    -- The binding sealed when the run started. Delivery goes here, never to
    -- whatever room the name means by then.
    room_name     text        not null,
    channel       text        not null,
    conversation  text        not null,
    text_ref      text        not null,
    text_digest   text        not null,
    queued_at     timestamptz not null,
    -- The people the words call that the room allowed when the call was
    -- accepted: Slack user and group IDs, never text. A send calls only those
    -- the room still allows by then.
    mentions      text[]      not null default '{}',
    -- A sweep's hold on the row. A sweep that dies releases it when it ends.
    claimed_until timestamptz,
    failures      integer     not null default 0,
    last_seen     timestamptz,
    last_code     text        not null default '',
    posted_at     timestamptz,
    ref           text        not null default '',
    stopped_at    timestamptz,
    stopped_code  text        not null default '',

    primary key (run_id, call_key)
);

-- The sweep's question: what is still owed, oldest first.
create index if not exists notices_owed_idx
    on notices (queued_at)
    where posted_at is null and stopped_at is null;

-- The quotas, spent in the transaction that inserts the row. Counted here
-- rather than by counting notices so that two calls racing for the last place
-- wait on one row instead of each counting the other out.
create table if not exists notice_run_quota (
    run_id text    primary key,
    used   integer not null
);

create table if not exists notice_room_quota (
    channel      text    not null,
    conversation text    not null,
    day          date    not null,
    used         integer not null,

    primary key (channel, conversation, day)
);
