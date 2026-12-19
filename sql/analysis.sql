-- Reports over simulation campaigns. Each query is named; pycheck.analysis runs them by name.

-- name: detection
-- For each campaign: how many runs each of the two detectors flagged.
--   invariant: the simulator saw two leaders in a term, or two nodes apply different entries at an index
--   checker:   the history the clients saw is not linearizable
SELECT r.campaign, any_value(r.bug) AS bug, count(*) AS runs,
       count(*) FILTER (WHERE r.invariant <> '')                             AS by_invariant,
       count(*) FILTER (WHERE v.verdict = 'violation')                       AS by_checker,
       count(*) FILTER (WHERE r.invariant <> '' OR v.verdict = 'violation')  AS by_either,
       count(*) FILTER (WHERE r.invariant = '' AND v.verdict = 'violation')  AS only_checker,
       count(*) FILTER (WHERE r.invariant <> '' AND v.verdict <> 'violation') AS only_invariant,
       count(*) FILTER (WHERE v.verdict = 'unknown')                         AS undecided,
       min(r.run) FILTER (WHERE r.invariant <> '' OR v.verdict = 'violation') AS first_seed_caught
FROM runs r JOIN verdicts v ON v.run = r.run AND v.campaign = r.campaign
GROUP BY r.campaign
ORDER BY r.campaign;

-- name: invariants_broken
SELECT campaign, regexp_extract(invariant, '^[a-z ]+') AS invariant, count(*) AS runs
FROM runs WHERE invariant <> ''
GROUP BY ALL ORDER BY campaign, runs DESC;

-- name: availability
-- What the cluster's clients experienced, per campaign.
SELECT campaign, count(*) AS runs,
       round(100.0 * sum(leaderless_ticks) / sum(ticks), 2)                              AS leaderless_percent,
       round(avg(elections), 2)                                                           AS elections_per_run,
       round(avg(max_term), 2)                                                            AS terms_per_run,
       round(avg(ops_completed), 2)                                                       AS ops_completed_per_run,
       round(100.0 * sum(ops_unknown) / nullif(sum(ops_completed + ops_unknown), 0), 2)   AS unknown_percent,
       round(100.0 * sum(messages_dropped) / sum(messages_sent), 2)                       AS messages_lost_percent
FROM runs
GROUP BY campaign
ORDER BY campaign;
