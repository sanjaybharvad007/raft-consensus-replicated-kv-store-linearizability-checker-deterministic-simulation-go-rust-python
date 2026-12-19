"""How long should the election timeout be?

Simulated, with messages taking 1 to 6 ticks and nodes crashing now and then. A short timeout notices a
dead leader quickly and also mistakes a slow message for a dead leader. 1,000 runs per setting.
"""
import common
from pycheck import analysis

SETTINGS = [3, 6, 10, 20, 40, 80, 160]


def main():
    con = analysis.connect()
    for election in SETTINGS:
        analysis.campaign(con, f"{election:04d}", "1:1000", check=False, election=election, heartbeat=max(1, election // 5), drop=2, dup=0,
                          partition_every=0, crash_every=600, crash_for=100, ops=100000, ticks=4000)
    rows = analysis.run(con, "availability")
    out = []
    for election, r in zip(SETTINGS, rows):
        out.append({"election_ticks": election, "heartbeat_ticks": max(1, election // 5), **{k: v for k, v in r.items() if k != "campaign"}})
        print(out[-1], flush=True)
    common.save("election", {"max_message_delay_ticks": 6, "settings": out})


if __name__ == "__main__":
    main()
