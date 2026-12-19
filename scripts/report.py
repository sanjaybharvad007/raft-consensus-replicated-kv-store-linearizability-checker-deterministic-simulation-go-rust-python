"""Draw the figures in results/figures from the JSON files the experiments wrote."""
import json
import pathlib

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt

ROOT = pathlib.Path(__file__).resolve().parents[1]
RES, FIG = ROOT / "results", ROOT / "results" / "figures"
BLUE, ORANGE = "#257de0", "#f47230"
INK, MUTED, GRID = "#191919", "#666666", "#e6e6e6"

plt.rcParams.update({"font.size": 10, "axes.edgecolor": GRID, "axes.labelcolor": MUTED, "xtick.color": MUTED, "ytick.color": MUTED,
                     "axes.spines.top": False, "axes.spines.right": False, "axes.grid": True, "grid.color": GRID, "axes.axisbelow": True,
                     "axes.titlesize": 11, "axes.titleweight": "bold", "axes.titlecolor": INK, "axes.titlelocation": "left", "legend.frameon": False})


def load(name):
    return json.loads((RES / f"{name}.json").read_text())


def save(fig, name):
    FIG.mkdir(parents=True, exist_ok=True)
    fig.savefig(FIG / name, dpi=150, bbox_inches="tight", facecolor="white")
    plt.close(fig)
    print(f"wrote results/figures/{name}")


def detection():
    d = load("detection")
    bugs = sorted(d["bugs"], key=lambda b: -b["by_either"])
    names = [b["bug"] for b in bugs]
    fig, ax = plt.subplots(figsize=(8.2, 4.2))
    y = range(len(names))
    for offset, key, colour, label in ((-0.19, "by_invariant", BLUE, "internal invariants (the simulator looks inside the nodes)"),
                                       (0.19, "by_checker", ORANGE, "linearizability checker (only what clients saw)")):
        values = [100 * b[key] / b["runs"] for b in bugs]
        ax.barh([i + offset for i in y], values, height=0.34, color=colour, label=label)
        for i, (v, b) in enumerate(zip(values, bugs)):
            ax.text(v + 1, i + offset, f"{b[key]:,}", va="center", fontsize=8.5, color=INK)
    ax.set_yticks(list(y), names)
    ax.invert_yaxis()
    ax.set_xlim(0, 100)
    ax.set_xlabel(f"runs in which the defect was caught (%), of {d['main_runs']:,} runs; the number is the count")
    ax.set_title("Nine planted defects, two detectors")
    ax.grid(axis="y", visible=False)
    ax.legend(loc="lower right", fontsize=8.5)
    save(fig, "detection.png")


def election():
    rows = load("election")["settings"]
    x = [r["election_ticks"] for r in rows]
    fig, axes = plt.subplots(1, 2, figsize=(10, 3.4))
    for ax, key, title, colour in ((axes[0], "leaderless_percent", "Time without a leader (%)", BLUE), (axes[1], "terms_per_run", "Terms used per run (each is an election attempt)", ORANGE)):
        ax.plot(x, [r[key] for r in rows], color=colour, lw=2, marker="o", ms=6)
        for r in rows:
            ax.annotate(f"{r[key]:.1f}" if r[key] < 100 else f"{r[key]:.0f}", (r["election_ticks"], r[key]), textcoords="offset points", xytext=(0, 8), ha="center", fontsize=8.5, color=INK)
        ax.set_xscale("log", base=2)
        ax.set_xticks(x, [str(v) for v in x])
        ax.set_yscale("log")
        ax.set_xlabel("election timeout (ticks); messages take 1 to 6 ticks")
        ax.set_title(title)
    axes[0].set_ylim(1.5, 80)
    axes[1].set_ylim(2, 1000)
    for ax, ticks in ((axes[0], [2, 5, 10, 20, 40]), (axes[1], [3, 10, 30, 100, 300])):
        ax.set_yticks(ticks, [str(t) for t in ticks])
        ax.minorticks_off()
    save(fig, "election_timeout.png")


if __name__ == "__main__":
    detection()
    election()
