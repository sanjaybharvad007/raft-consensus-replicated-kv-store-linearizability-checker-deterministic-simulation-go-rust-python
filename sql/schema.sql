-- One row per simulated run, as written by `raftsim -stats`.
CREATE TABLE runs (
    run BIGINT, bug VARCHAR, ticks INTEGER, elections INTEGER, max_term INTEGER, crashes INTEGER, partitions INTEGER,
    messages_sent BIGINT, messages_dropped BIGINT, ops_completed INTEGER, ops_unknown INTEGER, ops_rejected INTEGER,
    leaderless_ticks INTEGER, committed INTEGER,
    invariant VARCHAR,          -- first internal invariant broken ('' if none)
    invariant_tick INTEGER,
    campaign VARCHAR            -- label given when loading: which experiment the run belongs to
);

-- One row per run, as printed by `lincheck`.
CREATE TABLE verdicts (run BIGINT, verdict VARCHAR, ops INTEGER, key VARCHAR, stuck_op VARCHAR, campaign VARCHAR);
