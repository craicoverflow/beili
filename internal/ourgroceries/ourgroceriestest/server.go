// Package ourgroceriestest is a fake OurGroceries server for tests. It speaks
// the calls ourgroceries.Client makes and keeps a single list in memory.
//
// It must not import ourgroceries, so that package's own tests can use it.
package ourgroceriestest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
)

const (
	cookieName = "ourgroceries-auth"
	cookie     = "fake-session"
	teamID     = "fake-team"
)

// Item is one entry on the fake list, or one item of an insert request.
type Item struct {
	Value      string
	Note       string
	CrossedOff bool
	ListID     string // the list an insert named; not used by SetList
}

// Failure is a way for an insert or a read to fail.
type Failure int

const (
	OK             Failure = iota // succeed; useful between queued faults
	Unauthorized                  // 401
	Forbidden                     // 403
	SignInRedirect                // 302 to /sign-in
	ServerError                   // 500
	DropConnection                // close the connection without replying
	Hang                          // never reply, until the client gives up or Close
)

// Fault is one queued failure. Applied makes an insert add its items before
// failing; it is only honoured for ServerError, DropConnection and Hang.
type Fault struct {
	Kind    Failure
	Applied bool
}

// Server is a fake OurGroceries. It is safe for concurrent use.
type Server struct {
	URL string // base URL to give the client

	srv       *httptest.Server
	done      chan struct{}
	closeOnce sync.Once

	mu           sync.Mutex
	list         []Item
	inserts      [][]Item
	insertFaults []Fault
	readFaults   []Fault
	signIns      int
	reads        int
}

// New starts a fake server with an empty list. The caller must Close it.
func New() *Server {
	s := &Server{done: make(chan struct{})}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sign-in", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>sign in</html>"))
	})
	mux.HandleFunc("POST /sign-in", s.signIn)
	mux.HandleFunc("GET /your-lists/{$}", s.page)
	mux.HandleFunc("POST /your-lists/{$}", s.command)
	s.srv = httptest.NewServer(mux)
	s.URL = s.srv.URL
	return s
}

// Close releases any hanging requests and shuts the server down.
func (s *Server) Close() {
	s.closeOnce.Do(func() { close(s.done) })
	s.srv.Close()
}

// SetList replaces the list.
func (s *Server) SetList(items ...Item) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = slices.Clone(items)
}

// List returns a copy of the list.
func (s *Server) List() []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list)
}

// Inserts returns the items of every insert request received, including the
// ones that failed, in order. len(Inserts()) is the number of insert requests.
func (s *Server) Inserts() [][]Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([][]Item, len(s.inserts))
	for i, items := range s.inserts {
		out[i] = slices.Clone(items)
	}
	return out
}

// Reads returns the number of getList requests received.
func (s *Server) Reads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

// SignIns returns the number of sign-in requests received.
func (s *Server) SignIns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signIns
}

// FailInserts queues faults for the next insert requests, one each, replacing
// any still queued. Requests after the queue is used up succeed.
func (s *Server) FailInserts(faults ...Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.insertFaults = slices.Clone(faults)
}

// FailReads is FailInserts for getList requests.
func (s *Server) FailReads(faults ...Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readFaults = slices.Clone(faults)
}

func (s *Server) signIn(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.signIns++
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: cookie, Path: "/"})
}

func signedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && c.Value == cookie
}

func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if !signedIn(r) {
		http.Redirect(w, r, "/sign-in", http.StatusFound)
		return
	}
	_, _ = w.Write([]byte(`<html><script>var g_teamId = "` + teamID + `";</script></html>`))
}

type wireItem struct {
	Value        string `json:"value"`
	Note         string `json:"note,omitempty"`
	ListID       string `json:"listId,omitempty"`
	CrossedOffAt int64  `json:"crossedOffAt,omitempty"`
}

func (s *Server) command(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Command string     `json:"command"`
		TeamID  string     `json:"teamId"`
		Items   []wireItem `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if !signedIn(r) {
		http.Redirect(w, r, "/sign-in", http.StatusFound)
		return
	}
	if req.TeamID != teamID {
		http.Error(w, "bad team", http.StatusBadRequest)
		return
	}

	switch req.Command {
	case "insertItems":
		items := make([]Item, len(req.Items))
		for i, it := range req.Items {
			items[i] = Item{Value: it.Value, Note: it.Note, ListID: it.ListID}
		}
		s.mu.Lock()
		s.inserts = append(s.inserts, items)
		fault := next(&s.insertFaults)
		applies := fault.Kind == OK ||
			fault.Applied && (fault.Kind == ServerError || fault.Kind == DropConnection || fault.Kind == Hang)
		if applies {
			for _, it := range items {
				s.list = append(s.list, Item{Value: it.Value, Note: it.Note})
			}
		}
		s.mu.Unlock()
		if !s.fail(w, r, fault.Kind) {
			_, _ = w.Write([]byte(`{}`))
		}

	case "getList":
		s.mu.Lock()
		s.reads++
		fault := next(&s.readFaults)
		items := make([]wireItem, len(s.list))
		for i, it := range s.list {
			items[i] = wireItem{Value: it.Value, Note: it.Note}
			if it.CrossedOff {
				items[i].CrossedOffAt = 1_700_000_000_000
			}
		}
		s.mu.Unlock()
		if !s.fail(w, r, fault.Kind) {
			_ = json.NewEncoder(w).Encode(map[string]any{"list": map[string]any{"items": items}})
		}

	default:
		http.Error(w, "unknown command", http.StatusBadRequest)
	}
}

func next(queue *[]Fault) Fault {
	if len(*queue) == 0 {
		return Fault{}
	}
	f := (*queue)[0]
	*queue = (*queue)[1:]
	return f
}

// fail replies according to kind and reports whether it did.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, kind Failure) bool {
	switch kind {
	case OK:
		return false
	case Unauthorized:
		w.WriteHeader(http.StatusUnauthorized)
	case Forbidden:
		w.WriteHeader(http.StatusForbidden)
	case SignInRedirect:
		http.Redirect(w, r, "/sign-in", http.StatusFound)
	case ServerError:
		w.WriteHeader(http.StatusInternalServerError)
	case Hang:
		select {
		case <-s.done:
		case <-r.Context().Done():
		}
		panic(http.ErrAbortHandler)
	case DropConnection:
		panic(http.ErrAbortHandler)
	}
	return true
}
