-- fuseone:no-transaction
--
-- Indexes the count of unsettled Gravitee attempts an instance made from some
-- areas (NT-020, the attempt fence, release 3). Removing an area from an
-- instance, or moving it, counts them while holding the instance's row, so a
-- scan of every attempt would hold that row for as long as the table is long:
-- settled and manual attempts accumulate.
--
-- Built concurrently, outside a transaction (the marker on the first line):
-- the previous release keeps creating attempts while this runs. Partial,
-- because only unsettled Gravitee attempts are ever counted.

create index concurrently if not exists governed_external_attempts_unsettled_instance_idx
    on governed_external_attempts (instance_name, company_id, area_id)
    where not settled and attempt_kind = 'gravitee.accept_subscription';
