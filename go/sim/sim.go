// Package sim runs a whole Raft cluster, its network, its clients and its failures in one thread, driven by
// one seeded random number generator. A run is a pure function of its options: the same seed gives the
// same messages lost, the same nodes crashed at the same tick, and the same history, every time.
package sim

import (
	"fmt"
	"math/rand"
	"strconv"

	"raftkv/raft"
)

type Options struct {
	Seed           int64
	Nodes          int
	Clients        int
	Keys           int
	Ticks          int
	MaxOps         int // stop issuing operations after this many; 0 = no limit
	Bug            raft.Bug
	ElectionTicks  int
	HeartbeatTicks int
	MaxDelay       int // a message arrives 1..MaxDelay ticks after it is sent
	DropPercent    int
	DupPercent     int
	CrashEvery     int // on average one crash per this many ticks; 0 = never
	CrashFor       int // ticks a crashed node stays down
	PartitionEvery int // on average one partition per this many ticks; 0 = never
	PartitionFor   int
	OpTimeout      int // ticks a client waits before giving up on an answer
	Values         int // clients write values 1..Values
}

// Defaults are a small cluster under every kind of fault at once.
func Defaults() Options {
	return Options{Nodes: 3, Clients: 4, Keys: 2, Ticks: 3000, MaxOps: 60, ElectionTicks: 20, HeartbeatTicks: 4, MaxDelay: 6,
		DropPercent: 5, DupPercent: 3, CrashEvery: 400, CrashFor: 120, PartitionEvery: 500, PartitionFor: 150, OpTimeout: 150, Values: 3}
}

// Op is one client operation in the history. Invoke and Return are positions on one global clock; Return
// is -1 if the client never learned the outcome, in which case the operation may or may not have happened.
type Op struct {
	Run    int64  `json:"run"`
	ID     int64  `json:"id"`
	Client int    `json:"client"`
	Op     string `json:"op"`
	Key    string `json:"key"`
	Value  string `json:"value"`
	Expect string `json:"expect"`
	Invoke int64  `json:"invoke"`
	Return int64  `json:"return"`
	Result string `json:"result"`
}

// TSV is the operation as one line of the history format the checker reads:
// run, id, client, op, key, value, expect, invoke, return, result. An empty field is written as "-".
func (o Op) TSV() string {
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	return fmt.Sprintf("%d\t%d\t%d\t%s\t%s\t%s\t%s\t%d\t%d\t%s\n", o.Run, o.ID, o.Client, o.Op, o.Key, dash(o.Value), dash(o.Expect), o.Invoke, o.Return, dash(o.Result))
}

type Stats struct {
	Run             int64  `json:"run"`
	Bug             string `json:"bug"`
	Ticks           int    `json:"ticks"`
	Elections       int    `json:"elections"` // times a node became leader
	MaxTerm         int    `json:"max_term"`
	Crashes         int    `json:"crashes"`
	Partitions      int    `json:"partitions"`
	MessagesSent    int    `json:"messages_sent"`
	MessagesDropped int    `json:"messages_dropped"`
	OpsCompleted    int    `json:"ops_completed"`
	OpsUnknown      int    `json:"ops_unknown"`
	OpsRejected     int    `json:"ops_rejected"` // sent to a node that was not the leader
	LeaderlessTicks int    `json:"leaderless_ticks"`
	Committed       int    `json:"committed"`
	Invariant       string `json:"invariant"` // the first internal invariant broken, or empty
	InvariantTick   int    `json:"invariant_tick"`
}

type item struct {
	msg     *raft.Message
	request *request
	reply   *reply
}

type request struct {
	client, node int
	cmd          raft.Command
}

type reply struct {
	client int
	opID   int64
	result string
	leader int // for "notleader"
	reject bool
}

type waiting struct {
	term, client int
	opID         int64
}

type client struct {
	target  int
	current int // index into history of the operation in flight, or -1
	sentAt  int
}

type cluster struct {
	o        Options
	rng      *rand.Rand
	nodes    []*raft.Node // nil while crashed
	stable   []raft.Persistent
	restart  []int // tick at which a crashed node comes back
	wait     []map[int]waiting
	wasLead  []bool
	queue    map[int][]item
	group    []int // partition group of each node; all equal when the network is whole
	healAt   int
	clients  []client
	history  []Op
	clock    int64
	nextID   int64
	tick     int
	stats    Stats
	leaderOf map[int]int      // term -> the node that led it
	applied  map[int][2]int64 // index -> (term, command id) first applied there
}

// Run executes one simulation.
func Run(o Options) ([]Op, Stats) {
	c := &cluster{o: o, rng: rand.New(rand.NewSource(o.Seed)), queue: map[int][]item{}, leaderOf: map[int]int{}, applied: map[int][2]int64{},
		stats: Stats{Run: o.Seed, Bug: string(o.Bug), Ticks: o.Ticks}}
	peers := make([]int, o.Nodes)
	for i := range peers {
		peers[i] = i
	}
	c.nodes, c.stable = make([]*raft.Node, o.Nodes), make([]raft.Persistent, o.Nodes)
	c.restart, c.wait, c.wasLead, c.group = make([]int, o.Nodes), make([]map[int]waiting, o.Nodes), make([]bool, o.Nodes), make([]int, o.Nodes)
	for i := 0; i < o.Nodes; i++ {
		c.nodes[i] = raft.New(c.config(i), raft.Persistent{})
		c.wait[i] = map[int]waiting{}
	}
	c.clients = make([]client, o.Clients)
	for i := range c.clients {
		c.clients[i] = client{target: c.rng.Intn(o.Nodes), current: -1}
	}
	for c.tick = 1; c.tick <= o.Ticks; c.tick++ {
		c.chaos()
		c.deliver()
		for _, n := range c.nodes {
			if n != nil {
				n.Tick()
			}
		}
		c.collect()
		c.runClients()
	}
	for i := range c.history {
		if c.history[i].Return < 0 {
			c.stats.OpsUnknown++
		} else {
			c.stats.OpsCompleted++
		}
	}
	return c.history, c.stats
}

func (c *cluster) config(id int) raft.Config {
	peers := make([]int, c.o.Nodes)
	for i := range peers {
		peers[i] = i
	}
	return raft.Config{ID: id, Peers: peers, ElectionTicks: c.o.ElectionTicks, HeartbeatTicks: c.o.HeartbeatTicks, Seed: c.rng.Int63(), Bug: c.o.Bug}
}

func (c *cluster) violate(format string, args ...any) {
	if c.stats.Invariant == "" {
		c.stats.Invariant, c.stats.InvariantTick = fmt.Sprintf(format, args...), c.tick
	}
}

func (c *cluster) chaos() {
	for id, n := range c.nodes {
		if n == nil && c.tick >= c.restart[id] {
			c.nodes[id] = raft.New(c.config(id), c.stable[id])
		}
	}
	if c.o.CrashEvery > 0 && c.rng.Intn(c.o.CrashEvery) == 0 {
		id := c.rng.Intn(c.o.Nodes)
		if c.nodes[id] != nil {
			c.nodes[id], c.wasLead[id] = nil, false
			c.stable[id] = raft.Crash(c.stable[id], c.o.Bug)
			c.restart[id] = c.tick + 1 + c.rng.Intn(2*c.o.CrashFor)
			c.wait[id] = map[int]waiting{}
			c.stats.Crashes++
		}
	}
	if c.healAt > 0 && c.tick >= c.healAt {
		c.healAt = 0
		for i := range c.group {
			c.group[i] = 0
		}
	}
	if c.o.PartitionEvery > 0 && c.healAt == 0 && c.rng.Intn(c.o.PartitionEvery) == 0 {
		for i := range c.group {
			c.group[i] = c.rng.Intn(2)
		}
		c.healAt = c.tick + 1 + c.rng.Intn(2*c.o.PartitionFor)
		c.stats.Partitions++
	}
}

// post puts something on the wire: it may be lost, and it may arrive twice.
func (c *cluster) post(it item) {
	c.stats.MessagesSent++
	if c.rng.Intn(100) < c.o.DropPercent {
		c.stats.MessagesDropped++
		return
	}
	copies := 1
	if it.msg != nil && c.rng.Intn(100) < c.o.DupPercent {
		copies = 2
	}
	for i := 0; i < copies; i++ {
		at := c.tick + 1 + c.rng.Intn(c.o.MaxDelay)
		c.queue[at] = append(c.queue[at], it)
	}
}

func (c *cluster) deliver() {
	items := c.queue[c.tick]
	delete(c.queue, c.tick)
	for _, it := range items {
		switch {
		case it.msg != nil:
			m := *it.msg
			if n := c.nodes[m.To]; n != nil && c.group[m.From] == c.group[m.To] {
				n.Step(m)
			}
		case it.request != nil:
			c.onRequest(*it.request)
		case it.reply != nil:
			c.onReply(*it.reply)
		}
	}
}

func (c *cluster) onRequest(r request) {
	n := c.nodes[r.node]
	if n == nil {
		return // no answer: the client will time out
	}
	if r.cmd.Op == "get" {
		if value, ok := n.ReadLocal(r.cmd.Key); ok { // only with the LocalRead defect
			c.post(item{reply: &reply{client: r.client, opID: r.cmd.ID, result: value}})
			return
		}
	}
	index, term, ok := n.Propose(r.cmd)
	if !ok {
		c.post(item{reply: &reply{client: r.client, opID: r.cmd.ID, reject: true, leader: n.Leader()}})
		return
	}
	c.wait[r.node][index] = waiting{term: term, client: r.client, opID: r.cmd.ID}
}

// collect persists what each node changed, then sends its messages, then answers the clients whose
// commands were applied. The order matters: persist before send.
func (c *cluster) collect() {
	leaderAlive := false
	for id, n := range c.nodes {
		if n == nil {
			continue
		}
		if p, changed := n.TakePersistent(); changed {
			c.stable[id] = raft.Persistent{Term: p.Term, VotedFor: p.VotedFor, Log: append([]raft.Entry(nil), p.Log...)}
		}
		for _, m := range n.TakeMessages() {
			m := m
			c.post(item{msg: &m})
		}
		for _, a := range n.TakeApplied() {
			first, seen := c.applied[a.Index]
			if !seen {
				c.applied[a.Index] = [2]int64{int64(a.Term), a.Cmd.ID}
				c.stats.Committed++
			} else if first != [2]int64{int64(a.Term), a.Cmd.ID} {
				c.violate("state machine safety: node %d applied a different entry at index %d", id, a.Index)
			}
			if w, ok := c.wait[id][a.Index]; ok {
				delete(c.wait[id], a.Index)
				if w.term == a.Term { // otherwise the proposal was overwritten; the client will time out
					c.post(item{reply: &reply{client: w.client, opID: w.opID, result: a.Result}})
				}
			}
		}
		lead := n.Role() == raft.Leader
		if lead {
			leaderAlive = true
			if other, ok := c.leaderOf[n.Term()]; ok && other != id {
				c.violate("election safety: nodes %d and %d both led term %d", other, id, n.Term())
			}
			c.leaderOf[n.Term()] = id
			if !c.wasLead[id] {
				c.stats.Elections++
			}
		}
		c.wasLead[id] = lead
		c.stats.MaxTerm = max(c.stats.MaxTerm, n.Term())
	}
	if !leaderAlive {
		c.stats.LeaderlessTicks++
	}
}

func (c *cluster) onReply(r reply) {
	cl := &c.clients[r.client]
	if cl.current < 0 || c.history[cl.current].ID != r.opID {
		return // an answer to an operation the client has already given up on
	}
	if r.reject {
		// The node did not take the command: the operation certainly did not happen, so it leaves the history.
		c.history = append(c.history[:cl.current], c.history[cl.current+1:]...)
		for i := range c.clients {
			if c.clients[i].current > cl.current {
				c.clients[i].current--
			}
		}
		c.stats.OpsRejected++
		cl.target = r.leader
		if cl.target < 0 {
			cl.target = c.rng.Intn(c.o.Nodes)
		}
	} else {
		c.clock++
		c.history[cl.current].Return, c.history[cl.current].Result = c.clock, r.result
	}
	cl.current = -1
}

func (c *cluster) runClients() {
	for id := range c.clients {
		cl := &c.clients[id]
		if cl.current >= 0 {
			if c.tick-cl.sentAt > c.o.OpTimeout { // outcome unknown; try another node next time
				cl.current, cl.target = -1, c.rng.Intn(c.o.Nodes)
			}
			continue
		}
		if (c.o.MaxOps > 0 && int(c.nextID) >= c.o.MaxOps) || c.rng.Intn(4) != 0 {
			continue
		}
		c.nextID++
		c.clock++
		cmd := raft.Command{ID: c.nextID, Key: "k" + strconv.Itoa(c.rng.Intn(c.o.Keys))}
		switch c.rng.Intn(3) {
		case 0:
			cmd.Op, cmd.Value = "put", strconv.Itoa(1+c.rng.Intn(c.o.Values))
		case 1:
			cmd.Op = "get"
		default:
			cmd.Op, cmd.Expect, cmd.Value = "cas", strconv.Itoa(1+c.rng.Intn(c.o.Values)), strconv.Itoa(1+c.rng.Intn(c.o.Values))
		}
		c.history = append(c.history, Op{Run: c.o.Seed, ID: cmd.ID, Client: id, Op: cmd.Op, Key: cmd.Key, Value: cmd.Value, Expect: cmd.Expect, Invoke: c.clock, Return: -1})
		cl.current, cl.sentAt = len(c.history)-1, c.tick
		c.post(item{request: &request{client: id, node: cl.target, cmd: cmd}})
	}
}
