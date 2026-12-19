// Package raft is the Raft consensus algorithm as a deterministic state machine.
//
// A Node does nothing by itself: the caller feeds it ticks, messages and proposals, and collects the
// messages it wants sent. There are no goroutines, no clocks and no I/O in this package, so the same code
// runs under the simulator (millions of ticks per second, any fault at any moment, every run repeatable
// from a seed) and inside the real server.
package raft

import "math/rand"

type Role int

const (
	Follower Role = iota
	Candidate
	Leader
)

func (r Role) String() string { return [...]string{"follower", "candidate", "leader"}[r] }

// Command is one operation on the key-value store.
type Command struct {
	Op     string `json:"op"` // put, get, cas
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Expect string `json:"expect,omitempty"` // cas: the value the key must hold
	ID     int64  `json:"id"`               // chosen by the client; identifies the operation in the history
}

type Entry struct {
	Term int     `json:"term"`
	Cmd  Command `json:"cmd"`
}

type MsgType int

const (
	VoteRequest MsgType = iota
	VoteReply
	AppendRequest
	AppendReply
)

// Message is everything nodes say to each other.
type Message struct {
	Type      MsgType `json:"type"`
	From      int     `json:"from"`
	To        int     `json:"to"`
	Term      int     `json:"term"`
	LastIndex int     `json:"last_index,omitempty"` // VoteRequest: the candidate's last entry
	LastTerm  int     `json:"last_term,omitempty"`
	Granted   bool    `json:"granted,omitempty"`    // VoteReply
	PrevIndex int     `json:"prev_index,omitempty"` // AppendRequest: the entry before the new ones
	PrevTerm  int     `json:"prev_term,omitempty"`
	Entries   []Entry `json:"entries,omitempty"`
	Commit    int     `json:"commit,omitempty"`
	Success   bool    `json:"success,omitempty"` // AppendReply
	Match     int     `json:"match,omitempty"`   // AppendReply: how far the follower's log now agrees
}

// Persistent is the state that must survive a crash. Everything else is rebuilt.
type Persistent struct {
	Term     int     `json:"term"`
	VotedFor int     `json:"voted_for"` // -1: nobody in this term
	Log      []Entry `json:"log"`       // Log[0] is a placeholder so that indexes start at 1
}

// Applied is a committed command and what it returned.
type Applied struct {
	Index  int
	Term   int
	Cmd    Command
	Result string
}

// Bug names a deliberate defect. The empty string is the correct algorithm. The defects exist so that the
// test machinery can be shown to catch them; see docs/bugs.md.
type Bug string

const (
	NoBug          Bug = ""
	VoteAnyLog     Bug = "vote-any-log"     // grant a vote without checking the candidate's log is up to date
	DoubleVote     Bug = "double-vote"      // grant a vote although already voted for someone else this term
	ForgetVote     Bug = "forget-vote"      // the vote is not persisted
	VolatileLog    Bug = "volatile-log"     // the log is not persisted
	CommitOldTerm  Bug = "commit-old-term"  // commit an entry of an earlier term by counting replicas
	NoTruncate     Bug = "no-truncate"      // keep conflicting entries instead of removing them
	StaleAppend    Bug = "stale-append"     // accept entries from a leader of an older term
	LocalRead      Bug = "local-read"       // answer reads from the leader's state without going through the log
	CommitNoQuorum Bug = "commit-no-quorum" // count a minority as a majority
)

var AllBugs = []Bug{VoteAnyLog, DoubleVote, ForgetVote, VolatileLog, CommitOldTerm, NoTruncate, StaleAppend, LocalRead, CommitNoQuorum}

type Config struct {
	ID              int
	Peers           []int // every node, this one included
	ElectionTicks   int   // a follower waits between this and twice this many ticks before standing
	HeartbeatTicks  int
	Seed            int64
	Bug             Bug
	MaxBatchEntries int // most entries in one AppendRequest; 0 = 64
}

type Node struct {
	cfg  Config
	rng  *rand.Rand
	role Role
	p    Persistent
	// volatile
	commit, applied int
	leader          int // who this node believes leads; -1 unknown
	elapsed         int
	timeout         int
	votes           map[int]bool
	next, match     map[int]int
	kv              map[string]string
	out             []Message
	done            []Applied
	dirty           bool // persistent state changed since TakePersistent
}

// New starts a node from the given persistent state (the zero value for a fresh node).
func New(cfg Config, saved Persistent) *Node {
	if cfg.MaxBatchEntries == 0 {
		cfg.MaxBatchEntries = 64
	}
	n := &Node{cfg: cfg, rng: rand.New(rand.NewSource(cfg.Seed)), p: saved, leader: -1, kv: map[string]string{}}
	if len(n.p.Log) == 0 {
		n.p = Persistent{VotedFor: -1, Log: []Entry{{}}}
	}
	n.resetTimeout()
	return n
}

func (n *Node) ID() int        { return n.cfg.ID }
func (n *Node) Role() Role     { return n.role }
func (n *Node) Term() int      { return n.p.Term }
func (n *Node) Leader() int    { return n.leader }
func (n *Node) Commit() int    { return n.commit }
func (n *Node) LastIndex() int { return len(n.p.Log) - 1 }

// EntryAt returns the entry at an index, for tests and invariant checks.
func (n *Node) EntryAt(i int) (Entry, bool) {
	if i < 1 || i > n.LastIndex() {
		return Entry{}, false
	}
	return n.p.Log[i], true
}

func (n *Node) lastTerm() int { return n.p.Log[n.LastIndex()].Term }

func (n *Node) quorum() int {
	if n.cfg.Bug == CommitNoQuorum {
		return len(n.cfg.Peers) / 2 // one too few
	}
	return len(n.cfg.Peers)/2 + 1
}

func (n *Node) resetTimeout() {
	n.elapsed = 0
	n.timeout = n.cfg.ElectionTicks + n.rng.Intn(n.cfg.ElectionTicks+1)
}

func (n *Node) send(m Message) {
	m.From, m.Term = n.cfg.ID, n.p.Term
	n.out = append(n.out, m)
}

// TakeMessages returns the messages to send and forgets them. If TakePersistent reports a change, the
// caller must store it durably before sending: a vote or an acknowledgement that is sent and then
// forgotten in a crash is how two leaders get elected or a committed entry disappears.
func (n *Node) TakeMessages() []Message {
	out := n.out
	n.out = nil
	return out
}

// TakePersistent returns the persistent state and whether it changed since the last call.
func (n *Node) TakePersistent() (Persistent, bool) {
	changed := n.dirty
	n.dirty = false
	return n.p, changed
}

// TakeApplied returns the commands applied since the last call, in log order.
func (n *Node) TakeApplied() []Applied {
	out := n.done
	n.done = nil
	return out
}

func (n *Node) becomeFollower(term int) {
	if term > n.p.Term {
		n.p.Term, n.p.VotedFor, n.dirty = term, -1, true
		n.leader = -1
	}
	n.role = Follower
}

// Tick advances the node's clock by one step.
func (n *Node) Tick() {
	n.elapsed++
	if n.role == Leader {
		if n.elapsed >= n.cfg.HeartbeatTicks {
			n.elapsed = 0
			n.broadcastAppend()
		}
		return
	}
	if n.elapsed >= n.timeout {
		n.startElection()
	}
}

func (n *Node) startElection() {
	n.role, n.leader = Candidate, -1
	n.p.Term++
	n.p.VotedFor, n.dirty = n.cfg.ID, true
	n.votes = map[int]bool{n.cfg.ID: true}
	n.resetTimeout()
	if len(n.votes) >= n.quorum() { // a cluster of one
		n.becomeLeader()
		return
	}
	for _, peer := range n.cfg.Peers {
		if peer != n.cfg.ID {
			n.send(Message{Type: VoteRequest, To: peer, LastIndex: n.LastIndex(), LastTerm: n.lastTerm()})
		}
	}
}

func (n *Node) becomeLeader() {
	n.role, n.leader, n.elapsed = Leader, n.cfg.ID, 0
	n.next, n.match = map[int]int{}, map[int]int{}
	for _, peer := range n.cfg.Peers {
		n.next[peer], n.match[peer] = n.LastIndex()+1, 0
	}
	n.match[n.cfg.ID] = n.LastIndex()
	// An entry of the new term. Until it commits, the leader cannot know which earlier entries are committed.
	n.p.Log = append(n.p.Log, Entry{Term: n.p.Term, Cmd: Command{Op: "noop"}})
	n.match[n.cfg.ID], n.dirty = n.LastIndex(), true
	n.broadcastAppend()
	n.advanceCommit()
}

func (n *Node) broadcastAppend() {
	for _, peer := range n.cfg.Peers {
		if peer != n.cfg.ID {
			n.sendAppend(peer)
		}
	}
}

func (n *Node) sendAppend(peer int) {
	prev := n.next[peer] - 1
	end := min(n.LastIndex(), prev+n.cfg.MaxBatchEntries)
	entries := append([]Entry(nil), n.p.Log[prev+1:end+1]...)
	n.send(Message{Type: AppendRequest, To: peer, PrevIndex: prev, PrevTerm: n.p.Log[prev].Term, Entries: entries, Commit: n.commit})
}

// Propose asks the leader to append a command. It returns the index the command will have if it commits,
// and the term, or ok=false if this node is not the leader. A proposal can still fail to commit: the
// caller must wait for an Applied with this index and this term.
func (n *Node) Propose(cmd Command) (index, term int, ok bool) {
	if n.role != Leader {
		return 0, 0, false
	}
	n.p.Log = append(n.p.Log, Entry{Term: n.p.Term, Cmd: cmd})
	n.match[n.cfg.ID], n.dirty = n.LastIndex(), true
	n.broadcastAppend()
	n.advanceCommit()
	return n.LastIndex(), n.p.Term, true
}

// ReadLocal is the defect LocalRead: the value in this node's state, with no check that it still leads.
func (n *Node) ReadLocal(key string) (string, bool) {
	if n.cfg.Bug != LocalRead || n.role != Leader {
		return "", false
	}
	return n.kv[key], true
}

// Step handles one message from another node.
func (n *Node) Step(m Message) {
	if m.Term > n.p.Term {
		n.becomeFollower(m.Term)
	}
	switch m.Type {
	case VoteRequest:
		n.onVoteRequest(m)
	case VoteReply:
		n.onVoteReply(m)
	case AppendRequest:
		n.onAppendRequest(m)
	case AppendReply:
		n.onAppendReply(m)
	}
}

func (n *Node) onVoteRequest(m Message) {
	upToDate := m.LastTerm > n.lastTerm() || (m.LastTerm == n.lastTerm() && m.LastIndex >= n.LastIndex())
	free := n.p.VotedFor == -1 || n.p.VotedFor == m.From
	grant := m.Term == n.p.Term && (free || n.cfg.Bug == DoubleVote) && (upToDate || n.cfg.Bug == VoteAnyLog)
	if grant {
		n.p.VotedFor, n.dirty = m.From, true
		n.resetTimeout()
	}
	n.send(Message{Type: VoteReply, To: m.From, Granted: grant})
}

func (n *Node) onVoteReply(m Message) {
	if n.role != Candidate || m.Term != n.p.Term || !m.Granted {
		return
	}
	n.votes[m.From] = true
	if len(n.votes) >= n.quorum() {
		n.becomeLeader()
	}
}

func (n *Node) onAppendRequest(m Message) {
	if m.Term < n.p.Term && n.cfg.Bug != StaleAppend {
		n.send(Message{Type: AppendReply, To: m.From, Success: false})
		return
	}
	n.role, n.leader = Follower, m.From
	n.resetTimeout()
	if m.PrevIndex > n.LastIndex() || n.p.Log[m.PrevIndex].Term != m.PrevTerm {
		n.send(Message{Type: AppendReply, To: m.From, Success: false, Match: min(m.PrevIndex-1, n.LastIndex())})
		return
	}
	for i, e := range m.Entries {
		index := m.PrevIndex + 1 + i
		if index <= n.LastIndex() {
			if n.p.Log[index].Term == e.Term {
				continue // already have it: a duplicate or reordered request must not shorten the log
			}
			if n.cfg.Bug == NoTruncate {
				continue
			}
			n.p.Log = n.p.Log[:index]
		}
		n.p.Log = append(n.p.Log, e)
		n.dirty = true
	}
	last := m.PrevIndex + len(m.Entries)
	if c := min(m.Commit, last); c > n.commit { // only as far as this request vouches for, and never backwards
		n.commit = c
		n.apply()
	}
	n.send(Message{Type: AppendReply, To: m.From, Success: true, Match: last})
}

func (n *Node) onAppendReply(m Message) {
	if n.role != Leader || m.Term != n.p.Term {
		return
	}
	if !m.Success {
		n.next[m.From] = max(1, min(n.next[m.From]-1, m.Match+1))
		n.sendAppend(m.From)
		return
	}
	if m.Match > n.match[m.From] {
		n.match[m.From] = m.Match
	}
	n.next[m.From] = max(n.next[m.From], m.Match+1)
	n.advanceCommit()
	if n.next[m.From] <= n.LastIndex() {
		n.sendAppend(m.From)
	}
}

func (n *Node) advanceCommit() {
	for index := n.LastIndex(); index > n.commit; index-- {
		// Only an entry of the current term may be committed by counting. An older entry on a majority can
		// still be overwritten; it becomes committed when a current-term entry after it does.
		if n.p.Log[index].Term != n.p.Term && n.cfg.Bug != CommitOldTerm {
			break
		}
		count := 0
		for _, peer := range n.cfg.Peers {
			if n.match[peer] >= index {
				count++
			}
		}
		if count >= n.quorum() {
			n.commit = index
			n.apply()
			return
		}
	}
}

func (n *Node) apply() {
	for n.applied < n.commit && n.applied < n.LastIndex() {
		n.applied++
		e := n.p.Log[n.applied]
		n.done = append(n.done, Applied{Index: n.applied, Term: e.Term, Cmd: e.Cmd, Result: Apply(n.kv, e.Cmd)})
	}
}

// Apply runs a command against a store and returns its result. The absent key reads as the empty string.
func Apply(kv map[string]string, cmd Command) string {
	switch cmd.Op {
	case "put":
		kv[cmd.Key] = cmd.Value
		return "ok"
	case "get":
		return kv[cmd.Key]
	case "cas":
		if kv[cmd.Key] != cmd.Expect {
			return "fail"
		}
		kv[cmd.Key] = cmd.Value
		return "ok"
	}
	return ""
}

// Crash returns what a node keeps across a crash under the configured defect: the truth, or less.
func Crash(p Persistent, bug Bug) Persistent {
	out := Persistent{Term: p.Term, VotedFor: p.VotedFor, Log: append([]Entry(nil), p.Log...)}
	switch bug {
	case ForgetVote:
		out.VotedFor = -1
	case VolatileLog:
		out.Log = []Entry{{}}
	}
	return out
}
