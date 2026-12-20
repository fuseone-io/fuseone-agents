-- NT-023: the Curator's panel counts the runs whose planning withheld a tool
-- nobody had classified. Those planned steps are rare and planned steps are
-- the bulk of the ledger, so the index holds exactly the steps it counts.
create index if not exists run_steps_awaiting_ruling_idx
    on run_steps (at desc)
    where kind = 'planned' and payload ? 'awaitingRuling';
