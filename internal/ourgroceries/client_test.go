package ourgroceries

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/craicoverflow/beili/internal/ourgroceries/ourgroceriestest"
)

// newTestClient points a Client at a test server instead of the live API.
func newTestClient(baseURL string) *Client {
	c := New("user@example.com", "secret")
	c.baseURL = baseURL
	return c
}

func TestAddItems(t *testing.T) {
	var signInHits, listHits int
	var gotCommand string
	var gotItems []map[string]any
	var gotTeamID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/sign-in":
			signInHits++
			http.SetCookie(w, &http.Cookie{Name: "ourgroceries-auth", Value: "session-xyz"})
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/your-lists/" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`<html><script>var g_teamId = "team-42";</script></html>`))
		case r.URL.Path == "/your-lists/" && r.Method == http.MethodPost:
			listHits++
			body, _ := io.ReadAll(r.Body)
			var payload struct {
				Command string           `json:"command"`
				TeamID  string           `json:"teamId"`
				Items   []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Errorf("bad json payload: %v", err)
			}
			gotCommand = payload.Command
			gotTeamID = payload.TeamID
			gotItems = payload.Items
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	err := c.AddItems(context.Background(), "list-1", []Item{
		{Value: "Mushrooms", Note: "625g"},
		{Value: "", Note: "skip me"}, // empty value should be dropped
		{Value: "Salt"},              // no note
	})
	if err != nil {
		t.Fatalf("AddItems: %v", err)
	}

	if signInHits != 1 {
		t.Errorf("sign-in hits = %d, want 1", signInHits)
	}
	if listHits != 1 {
		t.Errorf("insertItems posts = %d, want 1", listHits)
	}
	if gotCommand != "insertItems" {
		t.Errorf("command = %q, want insertItems", gotCommand)
	}
	if gotTeamID != "team-42" {
		t.Errorf("teamId = %q, want team-42", gotTeamID)
	}
	if len(gotItems) != 2 {
		t.Fatalf("items len = %d, want 2 (empty value dropped)", len(gotItems))
	}
	if gotItems[0]["value"] != "Mushrooms" || gotItems[0]["note"] != "625g" || gotItems[0]["listId"] != "list-1" {
		t.Errorf("item[0] = %+v, want value=Mushrooms note=625g listId=list-1", gotItems[0])
	}
	if gotItems[1]["value"] != "Salt" {
		t.Errorf("item[1] value = %v, want Salt", gotItems[1]["value"])
	}
	if _, hasNote := gotItems[1]["note"]; hasNote {
		t.Errorf("item[1] should have no note, got %+v", gotItems[1])
	}
}

func TestAddItemsEmptyBatchIsNoop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("no request expected for empty batch, got %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	if err := c.AddItems(context.Background(), "list-1", []Item{{Value: "  "}}); err != nil {
		t.Fatalf("AddItems empty batch: %v", err)
	}
}

func TestGetList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/sign-in":
			http.SetCookie(w, &http.Cookie{Name: "ourgroceries-auth", Value: "session-xyz"})
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/your-lists/" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`var g_teamId = "team-42";`))
		case r.URL.Path == "/your-lists/" && r.Method == http.MethodPost:
			var payload struct {
				Command string `json:"command"`
				ListID  string `json:"listId"`
			}
			body, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Errorf("unmarshal payload: %v", err)
			}
			if payload.Command != "getList" || payload.ListID != "list-1" {
				t.Errorf("unexpected payload: command=%q listId=%q", payload.Command, payload.ListID)
			}
			_, _ = w.Write([]byte(`{"list":{"items":[
				{"value":"Mushrooms","note":"625g"},
				{"value":"Milk","note":"2l","crossedOff":true}
			]}}`))
		}
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	items, err := c.GetList(context.Background(), "list-1")
	if err != nil {
		t.Fatalf("GetList: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items len = %d, want 2", len(items))
	}
	if items[0] != (ListItem{Value: "Mushrooms", Note: "625g", CrossedOff: false}) {
		t.Errorf("item[0] = %+v", items[0])
	}
	if items[1] != (ListItem{Value: "Milk", Note: "2l", CrossedOff: true}) {
		t.Errorf("item[1] = %+v", items[1])
	}
}

func TestAddItemsReauthOnFailure(t *testing.T) {
	var signInHits, postAttempts int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/sign-in":
			signInHits++
			http.SetCookie(w, &http.Cookie{Name: "ourgroceries-auth", Value: "session-xyz"})
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/your-lists/" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`var g_teamId = "team-42";`))
		case r.URL.Path == "/your-lists/" && r.Method == http.MethodPost:
			postAttempts++
			if postAttempts == 1 {
				w.WriteHeader(http.StatusUnauthorized) // simulate expired session
				return
			}
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	if err := c.AddItems(context.Background(), "list-1", []Item{{Value: "Eggs"}}); err != nil {
		t.Fatalf("AddItems with reauth: %v", err)
	}
	if signInHits != 2 {
		t.Errorf("sign-in hits = %d, want 2 (initial + reauth)", signInHits)
	}
	if postAttempts != 2 {
		t.Errorf("post attempts = %d, want 2 (fail + retry)", postAttempts)
	}
}

// newFakeClient returns a fake server and a client pointed at it, with a short
// timeout so hanging requests fail quickly.
func newFakeClient(t *testing.T) (*ourgroceriestest.Server, *Client) {
	t.Helper()
	fake := ourgroceriestest.New()
	t.Cleanup(fake.Close)
	return fake, NewWithBaseURL(fake.URL, "user@example.com", "secret", 250*time.Millisecond)
}

func TestNewTimesOutAfter15Seconds(t *testing.T) {
	if got := New("user@example.com", "secret").http.Timeout; got != 15*time.Second {
		t.Errorf("timeout = %v, want 15s", got)
	}
}

func TestRequestsTimeOut(t *testing.T) {
	fake, c := newFakeClient(t)
	hang := ourgroceriestest.Fault{Kind: ourgroceriestest.Hang}
	fake.FailInserts(hang, hang)

	// The context is a backstop so that a missing timeout fails, not hangs.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.AddItems(ctx, "list-1", []Item{{Value: "Eggs"}}); err == nil {
		t.Fatal("AddItems: want an error from a server that never answers")
	}
	if ctx.Err() != nil {
		t.Fatal("AddItems returned only when the context expired")
	}
}

var eggs = []Item{{Value: "Eggs"}}

func TestAddItemsRetryNeverRepeatsAnAddThatMightHaveWorked(t *testing.T) {
	kinds := map[string]ourgroceriestest.Failure{
		"500":                ourgroceriestest.ServerError,
		"dropped connection": ourgroceriestest.DropConnection,
		"timeout":            ourgroceriestest.Hang,
	}
	for name, kind := range kinds {
		for _, applied := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s applied=%v", name, applied), func(t *testing.T) {
				fake, c := newFakeClient(t)
				ctx := context.Background()
				// Sign in first, so the failure is on a reused connection.
				if err := c.AddItems(ctx, "list-1", []Item{{Value: "Milk"}}); err != nil {
					t.Fatalf("first AddItems: %v", err)
				}
				fake.FailInserts(ourgroceriestest.Fault{Kind: kind, Applied: applied})

				if err := c.AddItems(ctx, "list-1", eggs); err == nil {
					t.Fatal("AddItems: want an error")
				}
				if got := len(fake.Inserts()) - 1; got != 1 {
					t.Errorf("inserts for the failed add = %d, want 1", got)
				}
				if err := c.AddItems(ctx, "list-1", eggs); err != nil {
					t.Fatalf("next AddItems: %v", err)
				}
				if got := fake.SignIns(); got != 2 {
					t.Errorf("sign-ins = %d, want 2 (the next call signs in again)", got)
				}
			})
		}
	}
}

var noSessionFaults = map[string]ourgroceriestest.Failure{
	"401":                 ourgroceriestest.Unauthorized,
	"403":                 ourgroceriestest.Forbidden,
	"redirect to sign-in": ourgroceriestest.SignInRedirect,
}

func TestAddItemsRetryOnceWithoutASession(t *testing.T) {
	for name, kind := range noSessionFaults {
		t.Run(name, func(t *testing.T) {
			fake, c := newFakeClient(t)
			fake.FailInserts(ourgroceriestest.Fault{Kind: kind})

			if err := c.AddItems(context.Background(), "list-1", eggs); err != nil {
				t.Fatalf("AddItems: %v", err)
			}
			if got := len(fake.Inserts()); got != 2 {
				t.Errorf("inserts = %d, want 2", got)
			}
			if got := fake.SignIns(); got != 2 {
				t.Errorf("sign-ins = %d, want 2", got)
			}
			if got := len(fake.List()); got != 1 {
				t.Errorf("list has %d items, want 1", got)
			}
		})
	}
}

func TestAddItemsRetryGivesUpAfterTheSecondRefusal(t *testing.T) {
	for name, kind := range noSessionFaults {
		t.Run(name, func(t *testing.T) {
			fake, c := newFakeClient(t)
			fault := ourgroceriestest.Fault{Kind: kind}
			fake.FailInserts(fault, fault)
			ctx := context.Background()

			if err := c.AddItems(ctx, "list-1", eggs); err == nil {
				t.Fatal("AddItems: want an error")
			}
			if got := len(fake.Inserts()); got != 2 {
				t.Errorf("inserts = %d, want 2", got)
			}
			if err := c.AddItems(ctx, "list-1", eggs); err != nil {
				t.Fatalf("next AddItems: %v", err)
			}
			if got := fake.SignIns(); got != 3 {
				t.Errorf("sign-ins = %d, want 3 (the next call signs in again)", got)
			}
		})
	}
}

// Failures the fake cannot produce: some other redirect, and a reply cut short.
func TestAddItemsRetryNotOnOtherBadReplies(t *testing.T) {
	replies := map[string]http.HandlerFunc{
		"redirect elsewhere": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		},
		"unreadable body": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{`))
		},
	}
	for name, reply := range replies {
		t.Run(name, func(t *testing.T) {
			var inserts, elsewhere atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/your-lists/" && r.Method == http.MethodPost:
					inserts.Add(1)
					reply(w, r)
				case r.URL.Path == "/elsewhere":
					elsewhere.Add(1)
				case r.URL.Path == "/your-lists/":
					_, _ = w.Write([]byte(`var g_teamId = "team-42";`))
				}
			}))
			defer srv.Close()

			c := newTestClient(srv.URL)
			if err := c.AddItems(context.Background(), "list-1", eggs); err == nil {
				t.Fatal("AddItems: want an error")
			}
			if got := inserts.Load(); got != 1 {
				t.Errorf("inserts = %d, want 1", got)
			}
			if got := elsewhere.Load(); got != 0 {
				t.Errorf("redirect was followed %d times", got)
			}
		})
	}
}

func TestGetListRecoversFromSignInRedirect(t *testing.T) {
	fake, c := newFakeClient(t)
	fake.SetList(ourgroceriestest.Item{Value: "Milk", Note: "2l", CrossedOff: true})
	fake.FailReads(ourgroceriestest.Fault{Kind: ourgroceriestest.SignInRedirect})

	items, err := c.GetList(context.Background(), "list-1")
	if err != nil {
		t.Fatalf("GetList: %v", err)
	}
	if want := []ListItem{{Value: "Milk", Note: "2l", CrossedOff: true}}; !slices.Equal(items, want) {
		t.Errorf("items = %+v, want %+v", items, want)
	}
	if fake.Reads() != 2 || fake.SignIns() != 2 {
		t.Errorf("reads = %d, sign-ins = %d, want 2 and 2", fake.Reads(), fake.SignIns())
	}
}

func TestGetListRecoversOnTheNextCallAfterTwoFailures(t *testing.T) {
	fake, c := newFakeClient(t)
	fault := ourgroceriestest.Fault{Kind: ourgroceriestest.ServerError}
	fake.FailReads(fault, fault)
	ctx := context.Background()

	if _, err := c.GetList(ctx, "list-1"); err == nil {
		t.Fatal("GetList: want an error")
	}
	if got := fake.Reads(); got != 2 {
		t.Errorf("reads = %d, want 2", got)
	}
	if _, err := c.GetList(ctx, "list-1"); err != nil {
		t.Fatalf("next GetList: %v", err)
	}
	if got := fake.SignIns(); got != 3 {
		t.Errorf("sign-ins = %d, want 3", got)
	}
}

// rawListClient returns a client whose getList is answered with reply.
func rawListClient(t *testing.T, reply string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/your-lists/" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(reply))
		case r.URL.Path == "/your-lists/":
			_, _ = w.Write([]byte(`var g_teamId = "team-42";`))
		}
	}))
	t.Cleanup(srv.Close)
	return newTestClient(srv.URL)
}

func TestGetListRejectsAReplyWithoutAList(t *testing.T) {
	for _, reply := range []string{`{}`, `{"list":null}`, `null`, `{"error":"nope"}`} {
		if items, err := rawListClient(t, reply).GetList(context.Background(), "list-1"); err == nil {
			t.Errorf("reply %s: items = %+v, want an error", reply, items)
		}
	}
}

func TestGetListReadsBothCrossedOffForms(t *testing.T) {
	cases := map[string]bool{
		`{}`:                               false,
		`{"crossedOff":true}`:              true,
		`{"crossedOff":false}`:             false,
		`{"crossedOffAt":1700000000000}`:   true,
		`{"crossedOffAt":"1700000000000"}`: true,
		`{"crossedOffAt":0}`:               false,
		`{"crossedOffAt":"0"}`:             false,
		`{"crossedOffAt":null}`:            false,
		`{"crossedOffAt":false}`:           false,
		`{"crossedOffAt":""}`:              false,
	}
	for item, want := range cases {
		items, err := rawListClient(t, `{"list":{"items":[`+item+`]}}`).GetList(context.Background(), "list-1")
		if err != nil {
			t.Errorf("item %s: %v", item, err)
			continue
		}
		if len(items) != 1 || items[0].CrossedOff != want {
			t.Errorf("item %s: got %+v, want CrossedOff=%v", item, items, want)
		}
	}
}
