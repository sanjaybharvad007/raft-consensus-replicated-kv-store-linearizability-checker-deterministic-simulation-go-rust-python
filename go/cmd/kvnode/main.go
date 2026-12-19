// kvnode is one member of a real cluster: the raft package, driven by a timer, HTTP and a file.
//
//	kvnode -id 0 -peers 0=127.0.0.1:7000,1=127.0.0.1:7001,2=127.0.0.1:7002 -data /tmp/n0
//
//	POST /kv      {"op":"put","key":"a","value":"1","id":17}   200 {"result":"ok"}
//	                                                           409 {"leader":2}   not the leader; try that node
//	                                                           504                outcome unknown
//	POST /raft    a message from another node
//	GET  /status  role, term, leader, commit
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"raftkv/raft"
)

type proposal struct {
	cmd   raft.Command
	reply chan response
}

type response struct {
	status int
	result string
	leader int
}

type waiter struct {
	term  int
	reply chan response
	since time.Time
}

type server struct {
	node      *raft.Node
	peers     map[int]string
	dataFile  string
	fsync     bool
	messages  chan raft.Message
	proposals chan proposal
	status    chan chan map[string]any
	waiting   map[int]waiter
	client    *http.Client
	bug       raft.Bug
}

// persist writes the state to a new file and renames it over the old one, so a crash leaves either the
// old state or the new one and never half of each.
func (s *server) persist(p raft.Persistent) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp := s.dataFile + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if s.fsync {
		if err := f.Sync(); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, s.dataFile)
}

func load(path string) raft.Persistent {
	var p raft.Persistent
	data, err := os.ReadFile(path)
	if err != nil {
		return raft.Persistent{} // a new node
	}
	if err := json.Unmarshal(data, &p); err != nil {
		log.Fatalf("%s is damaged: %v", path, err)
	}
	return p
}

// flush does, after every event, what the simulator does after every tick: persist, then send, then answer.
func (s *server) flush() {
	if p, changed := s.node.TakePersistent(); changed {
		if err := s.persist(p); err != nil {
			log.Fatalf("cannot persist: %v", err) // continuing would break the promises already made
		}
	}
	for _, m := range s.node.TakeMessages() {
		go s.send(m)
	}
	for _, a := range s.node.TakeApplied() {
		if w, ok := s.waiting[a.Index]; ok {
			delete(s.waiting, a.Index)
			if w.term == a.Term {
				w.reply <- response{status: http.StatusOK, result: a.Result}
			} else {
				w.reply <- response{status: http.StatusGatewayTimeout} // overwritten by another leader's entry
			}
		}
	}
}

func (s *server) send(m raft.Message) {
	body, _ := json.Marshal(m)
	resp, err := s.client.Post("http://"+s.peers[m.To]+"/raft", "application/json", bytes.NewReader(body))
	if err == nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

func (s *server) loop(tick time.Duration, opTimeout time.Duration) {
	ticker := time.NewTicker(tick)
	for {
		select {
		case <-ticker.C:
			s.node.Tick()
			for index, w := range s.waiting {
				if time.Since(w.since) > opTimeout {
					delete(s.waiting, index)
					w.reply <- response{status: http.StatusGatewayTimeout}
				}
			}
		case m := <-s.messages:
			s.node.Step(m)
		case p := <-s.proposals:
			if p.cmd.Op == "get" {
				if value, ok := s.node.ReadLocal(p.cmd.Key); ok { // only with the local-read defect
					p.reply <- response{status: http.StatusOK, result: value}
					break
				}
			}
			index, term, ok := s.node.Propose(p.cmd)
			if !ok {
				p.reply <- response{status: http.StatusConflict, leader: s.node.Leader()}
				break
			}
			s.waiting[index] = waiter{term: term, reply: p.reply, since: time.Now()}
		case ch := <-s.status:
			ch <- map[string]any{"id": s.node.ID(), "role": s.node.Role().String(), "term": s.node.Term(), "leader": s.node.Leader(), "commit": s.node.Commit(), "last_index": s.node.LastIndex()}
		}
		s.flush()
	}
}

func main() {
	id := flag.Int("id", 0, "this node's id")
	peerList := flag.String("peers", "", "id=host:port for every node, comma-separated")
	data := flag.String("data", "", "directory for this node's persistent state")
	tickMS := flag.Int("tick-ms", 10, "length of a tick")
	election := flag.Int("election", 15, "election timeout in ticks (a node waits between this and twice this)")
	heartbeat := flag.Int("heartbeat", 3, "heartbeat interval in ticks")
	fsync := flag.Bool("fsync", true, "fsync the state file before acknowledging")
	bug := flag.String("bug", "", "planted defect, for the experiments")
	flag.Parse()

	peers, ids := map[int]string{}, []int{}
	for _, item := range strings.Split(*peerList, ",") {
		k, addr, ok := strings.Cut(item, "=")
		n, err := strconv.Atoi(k)
		if !ok || err != nil {
			log.Fatalf("bad -peers entry %q", item)
		}
		peers[n] = addr
		ids = append(ids, n)
	}
	if _, ok := peers[*id]; !ok || *data == "" {
		log.Fatal("usage: kvnode -id N -peers 0=host:port,1=host:port,... -data DIR")
	}
	if err := os.MkdirAll(*data, 0o755); err != nil {
		log.Fatal(err)
	}
	file := filepath.Join(*data, "raft-state.json")
	saved := raft.Crash(load(file), raft.Bug(*bug))
	s := &server{
		node:  raft.New(raft.Config{ID: *id, Peers: ids, ElectionTicks: *election, HeartbeatTicks: *heartbeat, Seed: time.Now().UnixNano(), Bug: raft.Bug(*bug)}, saved),
		peers: peers, dataFile: file, fsync: *fsync, bug: raft.Bug(*bug),
		messages: make(chan raft.Message, 1024), proposals: make(chan proposal), status: make(chan chan map[string]any),
		waiting: map[int]waiter{}, client: &http.Client{Timeout: 500 * time.Millisecond},
	}
	go s.loop(time.Duration(*tickMS)*time.Millisecond, 3*time.Second)

	mux := http.NewServeMux()
	mux.HandleFunc("/raft", func(w http.ResponseWriter, r *http.Request) {
		var m raft.Message
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case s.messages <- m:
		default: // overloaded: drop it; Raft tolerates lost messages
		}
	})
	mux.HandleFunc("/kv", func(w http.ResponseWriter, r *http.Request) {
		var cmd raft.Command
		if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil || (cmd.Op != "put" && cmd.Op != "get" && cmd.Op != "cas") || cmd.Key == "" {
			http.Error(w, `{"error":"need op (put, get or cas) and key"}`, http.StatusBadRequest)
			return
		}
		reply := make(chan response, 1)
		s.proposals <- proposal{cmd: cmd, reply: reply}
		resp := <-reply
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.status)
		switch resp.status {
		case http.StatusOK:
			json.NewEncoder(w).Encode(map[string]string{"result": resp.result})
		case http.StatusConflict:
			json.NewEncoder(w).Encode(map[string]int{"leader": resp.leader})
		default:
			fmt.Fprintln(w, `{"error":"outcome unknown"}`)
		}
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		ch := make(chan map[string]any, 1)
		s.status <- ch
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(<-ch)
	})
	log.Fatal(http.ListenAndServe(peers[*id], mux))
}
