-- Which definition of each tool every running worker was given.
--
-- A tool server may answer from two versions at once, so two workers that
-- connect seconds apart hold different definitions of one tool. The catalogue
-- has one row per tool and the last worker to publish wins it, which hid the
-- other version: ruling on the one shown left the other worker refusing.
--
-- One row per worker, renewed while it runs and ignored once it expires.
-- offers maps a tool to the digest of its definition.
create table if not exists tool_offers (
    holder text primary key,
    offers jsonb not null,
    expires_at timestamptz not null
);

-- What each ruling in force had already judged, taken from the trail, so a
-- server going back to a version somebody approved is not reviewed again.
--
-- Only approvals that decided exactly what the ruling decides, recorded after
-- the last act on the tool that decided anything else, a withdrawal included.
-- A tool ruled on at two levels is left out: the trail does not say at which
-- level an approval was recorded.
with ruled as (
    select name, (value - 'reason' - 'digest' - 'also_judged') as decision, value->>'digest' as digest
    from settings s
    where kind = 'tool_classification' and enabled and coalesce(value->>'digest', '') <> ''
      and not exists (
          select 1 from settings o
          where o.kind = s.kind and o.name = s.name
            and (o.scope_kind, o.company_id, o.area_id) <> (s.scope_kind, s.company_id, s.area_id))
), since as (
    select r.name, coalesce(max(e.event_id) filter (
        where e.action <> 'tool.classified'
           or (e.detail - 'reason' - 'digest' - 'also_judged') <> r.decision), 0) as event_id
    from ruled r join admin_events e on e.target = r.name
    group by r.name
), judged as (
    select r.name, e.detail->>'digest' as digest, max(e.event_id) as at
    from ruled r
    join since on since.name = r.name
    join admin_events e on e.target = r.name and e.event_id > since.event_id
    where coalesce(e.detail->>'digest', '') <> '' and e.detail->>'digest' <> r.digest
    group by 1, 2
), newest as (
    select name, digest, at, row_number() over (partition by name order by at desc) as n from judged
)
update settings s
set value = s.value || jsonb_build_object('also_judged', k.digests)
from (select name, jsonb_agg(digest order by at desc) as digests from newest where n <= 50 group by name) k
where s.kind = 'tool_classification' and s.name = k.name and not s.value ? 'also_judged';
