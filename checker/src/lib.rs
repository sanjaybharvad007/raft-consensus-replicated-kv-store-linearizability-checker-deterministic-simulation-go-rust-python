//! Is a history of concurrent operations linearizable?
//!
//! A history is linearizable if every operation can be given a single instant, somewhere between its
//! invocation and its return, such that executing the operations one at a time in the order of those
//! instants gives every client the result it actually saw.
//!
//! Operations on different keys do not affect each other, so each key is checked alone. For one key the
//! search is the Wing-Gong algorithm with Lowe's memoisation: repeatedly pick an operation that could be
//! next (one invoked before every unplaced completed operation returned), check its result against the
//! register, and continue; a (set of placed operations, register value) pair that has failed once is never
//! tried again.
//!
//! An operation that never returned may have happened or not. It may be placed at any point after its
//! invocation, or never.

use std::collections::{BTreeMap, HashMap, HashSet};

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Kind {
    Put,
    Get,
    Cas,
}

#[derive(Debug, Clone)]
pub struct Op {
    pub run: i64,
    pub id: i64,
    pub client: i64,
    pub kind: Kind,
    pub key: String,
    pub value: String,
    pub expect: String,
    pub invoke: i64,
    /// -1 if the client never learned the outcome.
    pub ret: i64,
    pub result: String,
}

fn field(s: &str) -> String {
    if s == "-" { String::new() } else { s.to_string() }
}

/// One line of the history format: run, id, client, op, key, value, expect, invoke, return, result, separated by tabs.
pub fn parse_line(line: &str) -> Result<Op, String> {
    let f: Vec<&str> = line.split('\t').collect();
    if f.len() != 10 {
        return Err(format!("expected 10 fields, found {}", f.len()));
    }
    let int = |s: &str, name: &str| s.parse::<i64>().map_err(|_| format!("{name} is not a number: {s:?}"));
    let kind = match f[3] {
        "put" => Kind::Put,
        "get" => Kind::Get,
        "cas" => Kind::Cas,
        other => return Err(format!("unknown operation {other:?}")),
    };
    let op = Op { run: int(f[0], "run")?, id: int(f[1], "id")?, client: int(f[2], "client")?, kind, key: f[4].to_string(), value: field(f[5]), expect: field(f[6]),
        invoke: int(f[7], "invoke")?, ret: int(f[8], "return")?, result: field(f[9]) };
    if op.ret >= 0 && op.ret <= op.invoke {
        return Err(format!("operation {} returns before it is invoked", op.id));
    }
    Ok(op)
}

pub fn parse(text: &str) -> Result<Vec<Op>, String> {
    text.lines().enumerate().filter(|(_, l)| !l.is_empty() && !l.starts_with('#')).map(|(i, l)| parse_line(l).map_err(|e| format!("line {}: {e}", i + 1))).collect()
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Verdict {
    Linearizable,
    /// Not linearizable: the key, and the completed operation that could not be placed on the longest attempt.
    Violation { key: String, stuck_op: i64, placed: usize, ops: usize },
    /// The search was stopped after this many states without an answer.
    Unknown { key: String, states: usize },
}

struct Search<'a> {
    ops: &'a [&'a Op],
    values: HashMap<&'a str, u32>,
    failed: HashSet<(Vec<u64>, u32)>,
    states: usize,
    limit: usize,
    best: usize,
    stuck: i64,
}

impl<'a> Search<'a> {
    fn value(&mut self, s: &'a str) -> u32 {
        let next = self.values.len() as u32;
        *self.values.entry(s).or_insert(next)
    }

    /// The register after `op`, or None if the result the client saw is impossible from `state`.
    fn step(&mut self, op: &'a Op, state: u32) -> Option<u32> {
        let done = op.ret >= 0;
        match op.kind {
            Kind::Put => Some(self.value(&op.value)),
            Kind::Get => (!done || self.value(&op.result) == state).then_some(state),
            Kind::Cas => {
                let matches = self.value(&op.expect) == state;
                if done && (op.result == "ok") != matches {
                    return None;
                }
                Some(if matches { self.value(&op.value) } else { state })
            }
        }
    }

    fn run(&mut self, placed: &mut Vec<u64>, count: usize, state: u32) -> Option<bool> {
        // The earliest return among completed operations not yet placed: nothing invoked after it can come first.
        let mut horizon = i64::MAX;
        let mut first_open = -1;
        for (i, op) in self.ops.iter().enumerate() {
            if op.ret >= 0 && placed[i / 64] >> (i % 64) & 1 == 0 && op.ret < horizon {
                horizon = op.ret;
                first_open = op.id;
            }
        }
        if horizon == i64::MAX {
            return Some(true); // every completed operation has its place
        }
        if count > self.best || self.stuck < 0 {
            self.best = count;
            self.stuck = first_open;
        }
        self.states += 1;
        if self.states > self.limit {
            return None;
        }
        for i in 0..self.ops.len() {
            let op = self.ops[i];
            if op.invoke >= horizon {
                break; // sorted by invocation
            }
            if placed[i / 64] >> (i % 64) & 1 == 1 {
                continue;
            }
            // A get that never returned changes nothing wherever it is placed; skip it.
            if op.ret < 0 && op.kind == Kind::Get {
                continue;
            }
            let Some(next) = self.step(op, state) else { continue };
            placed[i / 64] |= 1 << (i % 64);
            if !self.failed.contains(&(placed.clone(), next)) {
                match self.run(placed, count + 1, next) {
                    Some(false) => {
                        self.failed.insert((placed.clone(), next));
                    }
                    other => return other,
                }
            }
            placed[i / 64] &= !(1 << (i % 64));
        }
        Some(false)
    }
}

/// Check the operations of one key. `limit` bounds the number of search states.
pub fn check_key(key: &str, ops: &[&Op], limit: usize) -> Verdict {
    let mut sorted: Vec<&Op> = ops.to_vec();
    sorted.sort_by_key(|op| op.invoke);
    let mut search = Search { ops: &sorted, values: HashMap::new(), failed: HashSet::new(), states: 0, limit, best: 0, stuck: -1 };
    let empty = search.value(""); // a key that was never written reads as the empty string
    let mut placed = vec![0u64; sorted.len() / 64 + 1];
    match search.run(&mut placed, 0, empty) {
        Some(true) => Verdict::Linearizable,
        Some(false) => Verdict::Violation { key: key.to_string(), stuck_op: search.stuck, placed: search.best, ops: sorted.len() },
        None => Verdict::Unknown { key: key.to_string(), states: search.states },
    }
}

/// Check a whole history, key by key. The first key that fails decides.
pub fn check(ops: &[Op], limit: usize) -> Verdict {
    let mut by_key: BTreeMap<&str, Vec<&Op>> = BTreeMap::new();
    for op in ops {
        by_key.entry(&op.key).or_default().push(op);
    }
    let mut unknown = None;
    for (key, key_ops) in by_key {
        match check_key(key, &key_ops, limit) {
            Verdict::Linearizable => {}
            v @ Verdict::Violation { .. } => return v,
            v @ Verdict::Unknown { .. } => unknown = Some(v),
        }
    }
    unknown.unwrap_or(Verdict::Linearizable)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// op = (id, kind, value, expect, invoke, return, result); all on key "k".
    fn history(rows: &[(i64, &str, &str, &str, i64, i64, &str)]) -> Vec<Op> {
        rows.iter().map(|r| parse_line(&format!("1\t{}\t0\t{}\tk\t{}\t{}\t{}\t{}\t{}", r.0, r.1, r.2, r.3, r.4, r.5, r.6)).unwrap()).collect()
    }

    fn ok(rows: &[(i64, &str, &str, &str, i64, i64, &str)]) -> bool {
        check(&history(rows), 1_000_000) == Verdict::Linearizable
    }

    #[test]
    fn sequential_reads_see_the_last_write() {
        assert!(ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "get", "-", "-", 3, 4, "1"), (3, "put", "2", "-", 5, 6, "ok"), (4, "get", "-", "-", 7, 8, "2")]));
    }

    #[test]
    fn a_stale_read_after_a_completed_write_is_a_violation() {
        let h = [(1, "put", "1", "-", 1, 2, "ok"), (2, "put", "2", "-", 3, 4, "ok"), (3, "get", "-", "-", 5, 6, "1")];
        assert!(matches!(check(&history(&h), 1_000_000), Verdict::Violation { stuck_op: 3, placed: 2, ops: 3, .. }));
    }

    #[test]
    fn a_read_concurrent_with_a_write_may_see_either_value() {
        for seen in ["1", "2"] {
            assert!(ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "put", "2", "-", 3, 10, "ok"), (3, "get", "-", "-", 4, 5, seen)]));
        }
        assert!(!ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "put", "2", "-", 3, 10, "ok"), (3, "get", "-", "-", 4, 5, "3")]));
    }

    #[test]
    fn two_reads_cannot_see_a_write_come_and_go() {
        // The write is concurrent with both reads, but once one read has seen it, a later read must too.
        assert!(!ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "put", "2", "-", 3, 20, "ok"), (3, "get", "-", "-", 4, 5, "2"), (4, "get", "-", "-", 6, 7, "1")]));
        assert!(ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "put", "2", "-", 3, 20, "ok"), (3, "get", "-", "-", 4, 5, "1"), (4, "get", "-", "-", 6, 7, "2")]));
    }

    #[test]
    fn an_unwritten_key_reads_as_empty() {
        assert!(ok(&[(1, "get", "-", "-", 1, 2, "-")]));
        assert!(!ok(&[(1, "get", "-", "-", 1, 2, "1")]));
    }

    #[test]
    fn compare_and_set_results_must_match_the_register() {
        assert!(ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "cas", "2", "1", 3, 4, "ok"), (3, "get", "-", "-", 5, 6, "2")]));
        assert!(!ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "cas", "2", "1", 3, 4, "fail")]));
        assert!(!ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "cas", "2", "3", 3, 4, "ok")]));
        assert!(ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "cas", "2", "3", 3, 4, "fail"), (3, "get", "-", "-", 5, 6, "1")]));
    }

    #[test]
    fn two_concurrent_compare_and_sets_cannot_both_win() {
        let both = [(1, "put", "1", "-", 1, 2, "ok"), (2, "cas", "2", "1", 3, 10, "ok"), (3, "cas", "3", "1", 4, 9, "ok")];
        assert!(!ok(&both));
        let one = [(1, "put", "1", "-", 1, 2, "ok"), (2, "cas", "2", "1", 3, 10, "ok"), (3, "cas", "3", "1", 4, 9, "fail")];
        assert!(ok(&one));
    }

    #[test]
    fn an_operation_with_unknown_outcome_may_have_happened_or_not() {
        // The put of 2 never returned. A later read of 2 is explained by it having happened; a read of 1 by it not.
        for seen in ["1", "2"] {
            assert!(ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "put", "2", "-", 3, -1, "-"), (3, "get", "-", "-", 10, 11, seen)]));
        }
        // It can also take effect late: after a read that did not see it.
        assert!(ok(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "put", "2", "-", 3, -1, "-"), (3, "get", "-", "-", 10, 11, "1"), (4, "get", "-", "-", 12, 13, "2")]));
        // But it cannot take effect before it was invoked.
        assert!(!ok(&[(1, "put", "1", "-", 1, 2, "ok"), (3, "get", "-", "-", 3, 4, "2"), (2, "put", "2", "-", 5, -1, "-")]));
    }

    #[test]
    fn keys_are_independent_and_the_failing_key_is_named() {
        let mut ops = history(&[(1, "put", "1", "-", 1, 2, "ok"), (2, "get", "-", "-", 3, 4, "1")]);
        ops.push(parse_line("1\t3\t0\tput\tother\t5\t-\t5\t6\tok").unwrap());
        ops.push(parse_line("1\t4\t0\tget\tother\t-\t-\t7\t8\t6").unwrap());
        assert!(matches!(check(&ops, 1_000_000), Verdict::Violation { ref key, stuck_op: 4, .. } if key == "other"));
    }

    #[test]
    fn many_concurrent_writers_are_decided_by_memoisation() {
        // 14 overlapping puts and one read. Tried order by order that is 14! = 87 billion sequences; with
        // memoisation it is at most 2^14 sets of placed operations times 5 register values.
        let mut rows: Vec<String> = (0..14).map(|i| format!("1\t{}\t{}\tput\tk\t{}\t-\t{}\t{}\tok", i + 1, i, i % 5, i + 1, 1000 + i)).collect();
        rows.push("1\t99\t0\tget\tk\t-\t-\t2000\t2001\t7".into());
        let ops = parse(&rows.join("\n")).unwrap();
        assert!(matches!(check(&ops, 1_000_000), Verdict::Violation { stuck_op: 99, .. }));
        rows.pop();
        rows.push("1\t99\t0\tget\tk\t-\t-\t2000\t2001\t3".into());
        assert_eq!(check(&parse(&rows.join("\n")).unwrap(), 1_000_000), Verdict::Linearizable);
    }

    #[test]
    fn the_state_limit_gives_unknown_rather_than_a_wrong_answer() {
        let mut rows: Vec<String> = (0..40).map(|i| format!("1\t{}\t{}\tput\tk\t{}\t-\t{}\t{}\tok", i + 1, i, i, i + 1, 1000 + i)).collect();
        rows.push("1\t99\t0\tget\tk\t-\t-\t2000\t2001\tnever-written".into());
        assert!(matches!(check(&parse(&rows.join("\n")).unwrap(), 100), Verdict::Unknown { .. }));
    }

    #[test]
    fn malformed_lines_are_errors() {
        assert!(parse_line("1\t2\t3").is_err());
        assert!(parse_line("1\tx\t0\tput\tk\t1\t-\t1\t2\tok").is_err());
        assert!(parse_line("1\t1\t0\tdelete\tk\t1\t-\t1\t2\tok").is_err());
        assert!(parse_line("1\t1\t0\tput\tk\t1\t-\t5\t2\tok").is_err());
        assert!(parse("# comment\n\n1\t1\t0\tput\tk\t1\t-\t1\t2\tok\n").unwrap().len() == 1);
    }
}
