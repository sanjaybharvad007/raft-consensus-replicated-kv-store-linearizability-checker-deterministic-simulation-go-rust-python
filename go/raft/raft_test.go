package raft

import (
	"testing"
)

// net is a perfect network for unit tests: every message is delivered, in order, until nothing is left.
type net struct{ nodes []*Node }

func cluster(n int, bug Bug) *net {
	peers := make([]int, n)
	for i := range peers {
		peers[i] = i
	}
	c := &net{}
	for i := 0; i < n; i++ {
		c.nodes = append(c.nodes, New(Config{ID: i, Peers: peers, ElectionTicks: 10, HeartbeatTicks: 2, Seed: int64(i + 1), Bug: bug}, Persistent{}))
	}
	return c
}

// settle delivers messages until the cluster is quiet. Messages to nodes in `down` are lost.
func (c *net) settle(down ...int) {
	dead := map[int]bool{}
	for _, d := range down {
		dead[d] = true
	}
	for moved := true; moved; {
		moved = false
		for _, n := range c.nodes {
			for _, m := range n.TakeMessages() {
				if !dead[m.To] && !dead[m.From] {
					c.nodes[m.To].Step(m)
					moved = true
				}
			}
		}
	}
}

func (c *net) ticks(k int, down ...int) {
	dead := map[int]bool{}
	for _, d := range down {
		dead[d] = true
	}
	for i := 0; i < k; i++ {
		for id, n := range c.nodes {
			if !dead[id] {
				n.Tick()
			}
		}
		c.settle(down...)
	}
}

func (c *net) leader(t *testing.T) *Node {
	t.Helper()
	var found *Node
	for _, n := range c.nodes {
		if n.Role() == Leader {
			if found != nil && found.Term() == n.Term() {
				t.Fatalf("two leaders in term %d", n.Term())
			}
			if found == nil || n.Term() > found.Term() {
				found = n
			}
		}
	}
	if found == nil {
		t.Fatal("no leader")
	}
	return found
}

func TestSingleNodeElectsItselfAndCommits(t *testing.T) {
	c := cluster(1, NoBug)
	c.ticks(25)
	n := c.leader(t)
	index, term, ok := n.Propose(Command{Op: "put", Key: "a", Value: "1", ID: 7})
	if !ok || index != 2 || term != n.Term() || n.Commit() != 2 {
		t.Fatalf("index %d term %d ok %v commit %d", index, term, ok, n.Commit())
	}
	applied := n.TakeApplied()
	if len(applied) != 2 || applied[0].Cmd.Op != "noop" || applied[1].Result != "ok" || applied[1].Cmd.ID != 7 {
		t.Fatalf("applied %+v", applied)
	}
}

func TestThreeNodesElectOneLeaderAndReplicate(t *testing.T) {
	c := cluster(3, NoBug)
	c.ticks(30)
	lead := c.leader(t)
	for i := 0; i < 5; i++ {
		if _, _, ok := lead.Propose(Command{Op: "put", Key: "k", Value: string(rune('a' + i)), ID: int64(i)}); !ok {
			t.Fatal("leader refused a proposal")
		}
	}
	c.ticks(5)
	for _, n := range c.nodes {
		if n.Commit() != 6 || n.LastIndex() != 6 || n.Leader() != lead.ID() {
			t.Fatalf("node %d: commit %d last %d leader %d", n.ID(), n.Commit(), n.LastIndex(), n.Leader())
		}
		applied := n.TakeApplied()
		if len(applied) != 6 || applied[5].Cmd.Value != "e" {
			t.Fatalf("node %d applied %d entries", n.ID(), len(applied))
		}
	}
	for _, n := range c.nodes {
		if n != lead {
			if _, _, ok := n.Propose(Command{Op: "get", Key: "k"}); ok {
				t.Fatal("a follower accepted a proposal")
			}
		}
	}
}

func TestMajorityIsEnoughAndMinorityIsNot(t *testing.T) {
	c := cluster(3, NoBug)
	c.ticks(30)
	lead := c.leader(t)
	others := []int{}
	for i := range c.nodes {
		if i != lead.ID() {
			others = append(others, i)
		}
	}
	before := lead.Commit()
	lead.Propose(Command{Op: "put", Key: "k", Value: "1"})
	c.settle(others[0]) // one follower down: two of three is a majority
	if lead.Commit() != before+1 {
		t.Fatal("an entry on two of three nodes should commit")
	}
	lead.Propose(Command{Op: "put", Key: "k", Value: "2"})
	c.settle(others...) // both followers down
	if lead.Commit() != before+1 {
		t.Fatal("an entry on one of three nodes must not commit")
	}
}

func TestVoteIsRefusedToAStaleLogAndGivenOncePerTerm(t *testing.T) {
	n := New(Config{ID: 0, Peers: []int{0, 1, 2}, ElectionTicks: 10, HeartbeatTicks: 2}, Persistent{Term: 3, VotedFor: -1, Log: []Entry{{}, {Term: 1}, {Term: 3}}})
	ask := func(from, term, lastIndex, lastTerm int) bool {
		n.Step(Message{Type: VoteRequest, From: from, To: 0, Term: term, LastIndex: lastIndex, LastTerm: lastTerm})
		out := n.TakeMessages()
		return out[len(out)-1].Granted
	}
	if ask(1, 4, 5, 2) {
		t.Fatal("voted for a candidate whose last term is older, although its log is longer")
	}
	if ask(1, 4, 1, 3) {
		t.Fatal("voted for a candidate with a shorter log of the same term")
	}
	if !ask(1, 4, 2, 3) {
		t.Fatal("refused a candidate whose log is exactly as good")
	}
	if ask(2, 4, 9, 9) {
		t.Fatal("voted twice in one term")
	}
	if !ask(1, 4, 2, 3) {
		t.Fatal("a repeated request from the same candidate should be granted again")
	}
	if p, changed := n.TakePersistent(); !changed || p.Term != 4 || p.VotedFor != 1 {
		t.Fatalf("the vote must be marked for persisting: %+v %v", p, changed)
	}
}

func TestFollowerRemovesConflictingEntriesAndKeepsMatchingOnes(t *testing.T) {
	n := New(Config{ID: 1, Peers: []int{0, 1, 2}, ElectionTicks: 10, HeartbeatTicks: 2}, Persistent{Term: 2, VotedFor: -1, Log: []Entry{{}, {Term: 1}, {Term: 2}, {Term: 2}}})
	n.Step(Message{Type: AppendRequest, From: 0, Term: 3, PrevIndex: 1, PrevTerm: 1, Entries: []Entry{{Term: 3, Cmd: Command{ID: 9}}}})
	if n.LastIndex() != 2 {
		t.Fatalf("log length %d: the conflicting entry and everything after it should be gone", n.LastIndex())
	}
	if e, _ := n.EntryAt(2); e.Term != 3 || e.Cmd.ID != 9 {
		t.Fatalf("entry %+v", e)
	}
	// An old, shorter request arriving late must not remove what a newer one added.
	n.Step(Message{Type: AppendRequest, From: 0, Term: 3, PrevIndex: 2, PrevTerm: 3, Entries: []Entry{{Term: 3}, {Term: 3}}})
	n.Step(Message{Type: AppendRequest, From: 0, Term: 3, PrevIndex: 2, PrevTerm: 3, Entries: []Entry{{Term: 3}}})
	if n.LastIndex() != 4 {
		t.Fatalf("log length %d: a delayed duplicate shortened the log", n.LastIndex())
	}
	// A request whose previous entry is missing is refused.
	n.TakeMessages()
	n.Step(Message{Type: AppendRequest, From: 0, Term: 3, PrevIndex: 9, PrevTerm: 3})
	if out := n.TakeMessages(); out[0].Success || out[0].Match != 4 {
		t.Fatalf("reply %+v", out[0])
	}
}

func TestFollowerCommitNeverPassesWhatTheRequestCoversOrGoesBack(t *testing.T) {
	n := New(Config{ID: 1, Peers: []int{0, 1, 2}, ElectionTicks: 10, HeartbeatTicks: 2}, Persistent{Term: 1, VotedFor: -1, Log: []Entry{{}, {Term: 1}, {Term: 1}, {Term: 1}}})
	n.Step(Message{Type: AppendRequest, From: 0, Term: 1, PrevIndex: 1, PrevTerm: 1, Commit: 3})
	if n.Commit() != 1 {
		t.Fatalf("commit %d: the request only vouches for index 1; later entries here may differ from the leader's", n.Commit())
	}
	n.Step(Message{Type: AppendRequest, From: 0, Term: 1, PrevIndex: 3, PrevTerm: 1, Commit: 3})
	n.Step(Message{Type: AppendRequest, From: 0, Term: 1, PrevIndex: 1, PrevTerm: 1, Commit: 1})
	if n.Commit() != 3 {
		t.Fatalf("commit %d: went backwards on a delayed request", n.Commit())
	}
}

func TestLeaderDoesNotCommitAnOldTermEntryByCounting(t *testing.T) {
	// Node 0 leads term 3 with an entry of term 2 at index 1 that is on a majority. Figure 8 of the Raft
	// paper: that entry is not safe until an entry of term 3 is on a majority too.
	log := []Entry{{}, {Term: 2, Cmd: Command{Op: "put", Key: "k", Value: "old"}}}
	n := New(Config{ID: 0, Peers: []int{0, 1, 2}, ElectionTicks: 10, HeartbeatTicks: 2}, Persistent{Term: 2, VotedFor: -1, Log: log})
	for n.Role() != Candidate {
		n.Tick()
	}
	n.Step(Message{Type: VoteReply, From: 1, Term: 3, Granted: true})
	if n.Role() != Leader || n.LastIndex() != 2 {
		t.Fatalf("role %v last %d", n.Role(), n.LastIndex())
	}
	n.Step(Message{Type: AppendReply, From: 1, Term: 3, Success: true, Match: 1})
	if n.Commit() != 0 {
		t.Fatal("committed an entry of an earlier term because a majority holds it")
	}
	n.Step(Message{Type: AppendReply, From: 1, Term: 3, Success: true, Match: 2})
	if n.Commit() != 2 {
		t.Fatal("once the leader's own entry is on a majority, everything before it is committed")
	}
	buggy := New(Config{ID: 0, Peers: []int{0, 1, 2}, ElectionTicks: 10, HeartbeatTicks: 2, Bug: CommitOldTerm}, Persistent{Term: 2, VotedFor: -1, Log: log})
	for buggy.Role() != Candidate {
		buggy.Tick()
	}
	buggy.Step(Message{Type: VoteReply, From: 1, Term: 3, Granted: true})
	buggy.Step(Message{Type: AppendReply, From: 1, Term: 3, Success: true, Match: 1})
	if buggy.Commit() != 1 {
		t.Fatal("the planted defect should commit it")
	}
}

func TestHigherTermDeposesALeader(t *testing.T) {
	c := cluster(3, NoBug)
	c.ticks(30)
	lead := c.leader(t)
	lead.Step(Message{Type: AppendReply, From: (lead.ID() + 1) % 3, Term: lead.Term() + 5})
	if lead.Role() != Follower || lead.Leader() != -1 {
		t.Fatalf("role %v leader %d", lead.Role(), lead.Leader())
	}
}

func TestRestartKeepsTermVoteAndLog(t *testing.T) {
	c := cluster(3, NoBug)
	c.ticks(30)
	lead := c.leader(t)
	lead.Propose(Command{Op: "put", Key: "k", Value: "1"})
	c.ticks(3)
	saved, _ := lead.TakePersistent()
	again := New(Config{ID: lead.ID(), Peers: []int{0, 1, 2}, ElectionTicks: 10, HeartbeatTicks: 2}, Crash(saved, NoBug))
	if again.Term() != lead.Term() || again.LastIndex() != lead.LastIndex() || again.Role() != Follower || again.Commit() != 0 {
		t.Fatalf("term %d last %d role %v commit %d", again.Term(), again.LastIndex(), again.Role(), again.Commit())
	}
	if Crash(saved, ForgetVote).VotedFor != -1 || len(Crash(saved, VolatileLog).Log) != 1 {
		t.Fatal("the crash defects should lose the vote and the log")
	}
}

func TestApply(t *testing.T) {
	kv := map[string]string{}
	steps := []struct {
		cmd  Command
		want string
	}{
		{Command{Op: "get", Key: "a"}, ""},
		{Command{Op: "cas", Key: "a", Expect: "1", Value: "2"}, "fail"},
		{Command{Op: "put", Key: "a", Value: "1"}, "ok"},
		{Command{Op: "cas", Key: "a", Expect: "1", Value: "2"}, "ok"},
		{Command{Op: "get", Key: "a"}, "2"},
		{Command{Op: "noop"}, ""},
	}
	for i, s := range steps {
		if got := Apply(kv, s.cmd); got != s.want {
			t.Fatalf("step %d: %q, want %q", i, got, s.want)
		}
	}
}
