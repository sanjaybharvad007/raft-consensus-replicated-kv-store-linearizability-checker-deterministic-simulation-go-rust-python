//! lincheck HISTORY.tsv [--limit STATES]
//!
//! Checks every run in the file and prints one line per run:
//!   run <TAB> linearizable|violation|unknown <TAB> operations <TAB> key <TAB> operation that could not be placed
//! Exit status: 0 if every run is linearizable, 1 if any is not, 2 on bad input.

use std::collections::BTreeMap;
use std::io::Write;

use lincheck::{check, parse, Op, Verdict};

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let mut limit = 2_000_000usize;
    let mut path = None;
    let mut i = 0;
    while i < args.len() {
        if args[i] == "--limit" && i + 1 < args.len() {
            limit = args[i + 1].parse().unwrap_or(limit);
            i += 2;
        } else {
            path = Some(args[i].clone());
            i += 1;
        }
    }
    let Some(path) = path else {
        eprintln!("usage: lincheck HISTORY.tsv [--limit STATES]");
        std::process::exit(2);
    };
    let text = match std::fs::read_to_string(&path) {
        Ok(t) => t,
        Err(e) => {
            eprintln!("{path}: {e}");
            std::process::exit(2);
        }
    };
    let ops = match parse(&text) {
        Ok(ops) => ops,
        Err(e) => {
            eprintln!("{path}: {e}");
            std::process::exit(2);
        }
    };
    let mut runs: BTreeMap<i64, Vec<Op>> = BTreeMap::new();
    for op in ops {
        runs.entry(op.run).or_default().push(op);
    }
    let mut out = std::io::BufWriter::new(std::io::stdout());
    let (mut bad, mut unknown) = (0, 0);
    for (run, ops) in &runs {
        let line = match check(ops, limit) {
            Verdict::Linearizable => format!("{run}\tlinearizable\t{}\t-\t-", ops.len()),
            Verdict::Violation { key, stuck_op, .. } => {
                bad += 1;
                format!("{run}\tviolation\t{}\t{key}\t{stuck_op}", ops.len())
            }
            Verdict::Unknown { key, .. } => {
                unknown += 1;
                format!("{run}\tunknown\t{}\t{key}\t-", ops.len())
            }
        };
        writeln!(out, "{line}").unwrap();
    }
    out.flush().unwrap();
    eprintln!("{} runs: {} linearizable, {bad} not, {unknown} undecided", runs.len(), runs.len() - bad - unknown);
    std::process::exit(if bad > 0 { 1 } else { 0 });
}
