package handlers

import (
	"bytes"
	"context"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/craicoverflow/beili/internal/config"
	"github.com/craicoverflow/beili/internal/ourgroceries"
	"github.com/craicoverflow/beili/internal/ourgroceries/ourgroceriestest"
	"github.com/craicoverflow/beili/internal/shopping"
)

type approveFixture struct {
	*proposalFixture
	fake *ourgroceriestest.Server
}

// newShoppingApproveFixture is newShoppingReviewFixture for tests that send.
// timeout bounds each OurGroceries request: only a test that hangs one should
// make it short.
func newShoppingApproveFixture(t *testing.T, timeout time.Duration, list bool) approveFixture {
	t.Helper()
	fake := ourgroceriestest.New()
	t.Cleanup(fake.Close)
	cfg := config.Config{
		BasePath:             "/base",
		ShoppingList:         list,
		OurGroceriesEmail:    reviewEmail,
		OurGroceriesPassword: reviewPassword,
		OurGroceriesListID:   "list-1",
	}
	og := ourgroceries.NewWithBaseURL(fake.URL, reviewEmail, reviewPassword, timeout)
	return approveFixture{newProposalFixtureWith(t, cfg, og), fake}
}

const (
	normalTimeout = 5 * time.Second
	hangTimeout   = 300 * time.Millisecond
)

var (
	sendsRe = regexp.MustCompile(`name="sends" value="([^"]*)"`)
	valueRe = regexp.MustCompile(`value="([^"]*)"`)
)

// formOf is what a browser would post from the page as it stands.
func formOf(t *testing.T, body string) url.Values {
	t.Helper()
	if !strings.Contains(body, "/shopping\"") {
		t.Fatalf("page has no form to send: %s", body)
	}
	form := url.Values{}
	if m := sendsRe.FindStringSubmatch(body); m != nil {
		form.Set("sends", m[1])
	}
	for _, tag := range tickBoxRe.FindAllString(body, -1) {
		if strings.Contains(tag, " checked") {
			form.Add("item", html.UnescapeString(valueRe.FindStringSubmatch(tag)[1]))
		}
	}
	return form
}

func (f approveFixture) post(ctx context.Context, id string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/proposals/"+id+"/shopping",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func (f approveFixture) approveShopping(id string, form url.Values) *httptest.ResponseRecorder {
	return f.post(context.Background(), id, form)
}

// sent is the values of each insert request.
func (f approveFixture) sent() [][]string {
	var out [][]string
	for _, insert := range f.fake.Inserts() {
		var values []string
		for _, item := range insert {
			values = append(values, item.Value)
		}
		out = append(out, values)
	}
	return out
}

func wantRedirect(t *testing.T, w *httptest.ResponseRecorder, to string) {
	t.Helper()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != to {
		t.Errorf("status %d, location %q; want 303 to %q: %s", w.Code, w.Header().Get("Location"), to, w.Body)
	}
}

func wantPage(t *testing.T, w *httptest.ResponseRecorder, wants ...string) string {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	body := w.Body.String()
	wantAll(t, body, wants...)
	for _, secret := range []string{reviewEmail, reviewPassword, "127.0.0.1", "insertItems", "status 500", "deadline"} {
		if strings.Contains(body, secret) {
			t.Errorf("page contains %q: %s", secret, body)
		}
	}
	return body
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestShoppingProposalApproveSendsOnlyTicked(t *testing.T) {
	f := newShoppingApproveFixture(t, normalTimeout, true)
	f.planned(t, "2026-03-02", "Curry", "5 onions", "2 cloves garlic", "10g garlic", "Salt", "200g rice", "Basil")
	f.fake.SetList(
		ourgroceriestest.Item{Value: "Onions (2)"},
		ourgroceriestest.Item{Value: "Garlic (2 cloves)"},
		ourgroceriestest.Item{Value: "Rice (500g)"},
	)
	p := f.proposeShopping(t, nil)
	form := formOf(t, f.open(t, p.ID))
	// Basil is unticked by hand; garlic, a "check" line, is ticked by hand.
	form["item"] = []string{"onion|3", "garlic|10g", "salt|"}

	w := f.approveShopping(p.ID, form)

	wantRedirect(t, w, "/base/shopping?view=list")
	if got, want := f.sent(), [][]string{{"Onions (3)", "Garlic (10g)", "Salt"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent %q, want %q", got, want)
	}
	for _, item := range f.fake.Inserts()[0] {
		if item.ListID != "list-1" {
			t.Errorf("item %q sent to list %q", item.Value, item.ListID)
		}
	}
	if n := f.pending(t); n != 0 {
		t.Errorf("pending = %d, want the proposal removed", n)
	}
}

func TestShoppingProposalApproveEverythingLeavesNothingToAdd(t *testing.T) {
	f := newShoppingApproveFixture(t, normalTimeout, false)
	f.planned(t, "2026-03-02", "Curry", "5 onions", "2 cloves garlic", "10g garlic", "Salt", "1½ tbsp olive oil", "400g can tomatoes")
	f.fake.SetList(ourgroceriestest.Item{Value: "Onions (2)"}, ourgroceriestest.Item{Value: "Garlic (2 cloves)"})
	p := f.proposeShopping(t, nil)
	body := f.open(t, p.ID)
	form := formOf(t, body)
	form["item"] = nil
	for value := range tickBoxes(body) {
		form.Add("item", value)
	}

	w := f.approveShopping(p.ID, form)

	wantRedirect(t, w, "/base/proposals")
	if n := len(f.fake.Inserts()); n != 1 {
		t.Fatalf("%d inserts, want 1", n)
	}
	var onList []ourgroceries.ListItem
	for _, item := range f.fake.List() {
		onList = append(onList, ourgroceries.ListItem{Value: item.Value, Note: item.Note})
	}
	list, err := shopping.ForRange(context.Background(), f.handler.planStore, f.meals,
		time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range shopping.Compare(list.Items, onList) {
		if c.Status == shopping.StatusAdd || c.Status == shopping.StatusTopUp {
			t.Errorf("%s is still %q after approving everything; list %v", c.Item.Name, c.Status, onList)
		}
	}
}

func TestShoppingProposalApproveNothingSent(t *testing.T) {
	fault := ourgroceriestest.Fault{Kind: ourgroceriestest.ServerError}
	tests := map[string]struct {
		// between changes things after the page was opened.
		between func(t *testing.T, f approveFixture)
		items   []string // replaces what the page had ticked
		want    []string
	}{
		"nothing ticked": {
			items: []string{},
			want:  []string{"at least one item", "discard", `value="onion|3"`},
		},
		"list amount changed": {
			between: func(_ *testing.T, f approveFixture) {
				f.fake.SetList(ourgroceriestest.Item{Value: "Onions (4)"})
			},
			want: []string{"have changed", `value="onion|1"`},
		},
		"plan changed": {
			between: func(t *testing.T, f approveFixture) {
				f.planned(t, "2026-03-03", "Soup", "2 onions")
			},
			want: []string{"have changed", `value="onion|5"`},
		},
		"now covered": {
			between: func(_ *testing.T, f approveFixture) {
				f.fake.SetList(ourgroceriestest.Item{Value: "Onions (9)"}, ourgroceriestest.Item{Value: "Salt"})
			},
			want: []string{"have changed", "nothing left to add"},
		},
		"no longer planned": {
			items: []string{"onion|3", "leek|1"},
			want:  []string{"have changed"},
		},
		"one of the amounts is wrong": {
			items: []string{"onion|3", "onion|9"},
			want:  []string{"have changed"},
		},
		"no separator": {
			items: []string{"onion"},
			want:  []string{"have changed"},
		},
		"list unreadable": {
			between: func(_ *testing.T, f approveFixture) { f.fake.FailReads(fault, fault) },
			want:    []string{"could not be read", "Try again"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newShoppingApproveFixture(t, normalTimeout, true)
			f.planned(t, "2026-03-02", "Curry", "5 onions", "Salt")
			f.fake.SetList(ourgroceriestest.Item{Value: "Onions (2)"})
			p := f.proposeShopping(t, nil)
			form := formOf(t, f.open(t, p.ID))
			if tt.items != nil {
				form["item"] = tt.items
			}
			if tt.between != nil {
				tt.between(t, f)
			}

			w := f.approveShopping(p.ID, form)

			wantPage(t, w, tt.want...)
			if n := len(f.fake.Inserts()); n != 0 {
				t.Errorf("%d inserts, want none", n)
			}
			if n := f.pending(t); n != 1 {
				t.Errorf("pending = %d, want the proposal kept", n)
			}
		})
	}
}

func TestShoppingProposalApproveNotConfigured(t *testing.T) {
	f := approveFixture{proposalFixture: newProposalFixture(t)}
	f.planned(t, "2026-03-02", "Curry", "5 onions")
	p := f.proposeShopping(t, nil)

	w := f.approveShopping(p.ID, url.Values{"sends": {"0"}, "item": {"onion|5"}})

	wantPage(t, w, "not set up")
	if n := f.pending(t); n != 1 {
		t.Errorf("pending = %d, want the proposal kept", n)
	}
}

func TestShoppingProposalApproveNoSuchProposal(t *testing.T) {
	f := newShoppingApproveFixture(t, normalTimeout, true)
	f.planned(t, "2026-03-02", "Curry", "5 onions")
	imp := f.addImport(t, "Soup", day(1))
	form := url.Values{"sends": {"0"}, "item": {"onion|5"}}

	wantRedirect(t, f.approveShopping("gone", form), "/base/proposals")
	if w := f.approveShopping(imp.ID, form); w.Code != http.StatusNotFound {
		t.Errorf("import proposal: status %d, want 404", w.Code)
	}
	unreadable := f.unreadableShopping(t, `{}`)
	wantPage(t, f.approveShopping(unreadable.ID, form), "Unreadable shopping list")

	if n := len(f.fake.Inserts()); n != 0 {
		t.Errorf("%d inserts, want none", n)
	}
	if n := f.pending(t); n != 2 {
		t.Errorf("pending = %d, want both kept", n)
	}
}

func TestShoppingProposalApproveOutcomes(t *testing.T) {
	type fault = ourgroceriestest.Fault
	onions := []ourgroceriestest.Item{{Value: "Onions (2)"}}
	tests := map[string]struct {
		fault   fault
		list    []ourgroceriestest.Item
		timeout time.Duration
		removed bool
	}{
		"timeout, items landed":      {fault{Kind: ourgroceriestest.Hang, Applied: true}, nil, hangTimeout, true},
		"timeout, nothing landed":    {fault{Kind: ourgroceriestest.Hang}, nil, hangTimeout, false},
		"server error, items landed": {fault{Kind: ourgroceriestest.ServerError, Applied: true}, nil, normalTimeout, true},
		"server error, not landed":   {fault{Kind: ourgroceriestest.ServerError}, nil, normalTimeout, false},
		"dropped, items landed":      {fault{Kind: ourgroceriestest.DropConnection, Applied: true}, nil, normalTimeout, true},
		"dropped, not landed":        {fault{Kind: ourgroceriestest.DropConnection}, nil, normalTimeout, false},
		"top up landed":              {fault{Kind: ourgroceriestest.ServerError, Applied: true}, onions, normalTimeout, true},
		// The list already has a line that reads the same as the one sent.
		"top up of the same, not landed": {fault{Kind: ourgroceriestest.ServerError}, onions, normalTimeout, false},
		"crossed off lines do not count": {
			fault{Kind: ourgroceriestest.ServerError},
			[]ourgroceriestest.Item{{Value: "Onions (9)", CrossedOff: true}, {Value: "Salt", CrossedOff: true}},
			normalTimeout, false,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			f := newShoppingApproveFixture(t, tt.timeout, true)
			f.planned(t, "2026-03-02", "Curry", "4 onions", "Salt")
			f.fake.SetList(tt.list...)
			p := f.proposeShopping(t, nil)
			form := formOf(t, f.open(t, p.ID))
			f.fake.FailInserts(tt.fault)

			w := f.approveShopping(p.ID, form)

			if n := len(f.fake.Inserts()); n != 1 {
				t.Errorf("%d inserts, want exactly 1", n)
			}
			if tt.removed {
				wantRedirect(t, w, "/base/shopping?view=list")
				if n := f.pending(t); n != 0 {
					t.Errorf("pending = %d, want the proposal removed", n)
				}
			} else {
				wantPage(t, w, "Could not confirm", "Onions (", "Salt", "Check OurGroceries before approving again")
				if n := f.pending(t); n != 1 {
					t.Errorf("pending = %d, want the proposal kept", n)
				}
			}
			if !strings.Contains(logs.String(), "level=ERROR") {
				t.Errorf("failed send not logged: %s", logs)
			}
			if strings.Contains(logs.String(), reviewPassword) {
				t.Errorf("password logged: %s", logs)
			}
		})
	}
}

// waitForInsert blocks until the fake has received an insert request.
func (f approveFixture) waitForInsert(t *testing.T) {
	t.Helper()
	for range 500 {
		if len(f.fake.Inserts()) > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("no insert arrived")
}

// Some of the items land: the page is the one for the list as read back.
func TestShoppingProposalApprovePartlyConfirmed(t *testing.T) {
	f := newShoppingApproveFixture(t, hangTimeout, true)
	f.planned(t, "2026-03-02", "Curry", "5 onions", "2 leeks")
	p := f.proposeShopping(t, nil)
	form := formOf(t, f.open(t, p.ID))
	f.fake.FailInserts(ourgroceriestest.Fault{Kind: ourgroceriestest.Hang})
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.waitForInsert(t)
		f.fake.SetList(ourgroceriestest.Item{Value: "Onions (5)"})
	}()

	w := f.approveShopping(p.ID, form)
	<-done

	body := wantPage(t, w, "Could not confirm that these were added: Leeks (2).", "Already on the list", `value="leek|2"`)
	if got := tickBoxes(body); len(got) != 1 {
		t.Errorf("tick boxes = %v, want only the leeks", got)
	}
	if n := f.pending(t); n != 1 {
		t.Errorf("pending = %d, want the proposal kept", n)
	}
}

func TestShoppingProposalApproveReadBackFails(t *testing.T) {
	f := newShoppingApproveFixture(t, normalTimeout, true)
	f.planned(t, "2026-03-02", "Curry", "5 onions")
	p := f.proposeShopping(t, nil)
	form := formOf(t, f.open(t, p.ID))
	fault := ourgroceriestest.Fault{Kind: ourgroceriestest.ServerError}
	// The read before sending succeeds. The read back and its retry do not.
	f.fake.FailReads(ourgroceriestest.Fault{}, fault, fault)

	w := f.approveShopping(p.ID, form)

	body := wantPage(t, w, "Could not confirm that these were added: Onions (5).", "could not be read",
		"Check OurGroceries before approving again")
	if len(tickBoxes(body)) != 0 {
		t.Errorf("offers to send without a list: %s", body)
	}
	if n := len(f.fake.Inserts()); n != 1 {
		t.Errorf("%d inserts, want 1", n)
	}
	if n := f.pending(t); n != 1 {
		t.Errorf("pending = %d, want the proposal kept", n)
	}
}

// A browser that goes away during the send does not stop the read-back or the
// removal.
func TestShoppingProposalApproveBrowserGone(t *testing.T) {
	f := newShoppingApproveFixture(t, hangTimeout, true)
	f.planned(t, "2026-03-02", "Curry", "5 onions")
	p := f.proposeShopping(t, nil)
	form := formOf(t, f.open(t, p.ID))
	f.fake.FailInserts(ourgroceriestest.Fault{Kind: ourgroceriestest.Hang, Applied: true})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		f.waitForInsert(t)
		cancel()
	}()

	f.post(ctx, p.ID, form)

	if ctx.Err() == nil {
		t.Fatal("the request was not cancelled")
	}
	if n := f.pending(t); n != 0 {
		t.Errorf("pending = %d, want the proposal removed", n)
	}
	if n := len(f.fake.Inserts()); n != 1 {
		t.Errorf("%d inserts, want 1", n)
	}
}

func TestShoppingProposalApproveConfirmation(t *testing.T) {
	list := func(values ...string) []ourgroceries.ListItem {
		var out []ourgroceries.ListItem
		for _, v := range values {
			out = append(out, ourgroceries.ListItem{Value: v})
		}
		return out
	}
	line := func(name string, amount ...shopping.Quantity) shopping.Compared {
		return shopping.Compared{Item: shopping.Item{Name: name}, ToAdd: amount}
	}
	garlic := line("Garlic", shopping.Quantity{Unit: "clove", Value: 2}, shopping.Quantity{Unit: "g", Value: 10})
	sent := []shopping.Compared{line("Onions", shopping.Quantity{Value: 3}), garlic, line("Salt")}
	before := list("Onions (2)", "Garlic (1 clove)", "Salt (fine)")

	tests := map[string]struct {
		after []ourgroceries.ListItem
		want  []string
	}{
		"all landed": {
			list("Onions (2)", "Garlic (1 clove)", "Salt (fine)", "Onions (3)", "Garlic (2 cloves + 10g)", "Salt"), nil,
		},
		"someone added more": {list("Onions (20)", "Garlic (9 cloves + 90g)", "Salt (fine)", "salt"), nil},
		"nothing landed":     {before, []string{"Onions", "Garlic", "Salt"}},
		"short by one":       {list("Onions (4)", "Garlic (3 cloves + 10g)", "Salt (fine)", "Salt"), []string{"Onions"}},
		"one unit missing":   {list("Onions (5)", "Garlic (3 cloves)", "Salt (fine)", "Salt"), []string{"Garlic"}},
		"old line gone":      {list("Onions (3)", "Garlic (2 cloves + 10g)", "Salt"), []string{"Onions", "Garlic", "Salt"}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, c := range unconfirmed(sent, before, tt.after) {
				got = append(got, c.Item.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("unconfirmed = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShoppingProposalApproveSimultaneous(t *testing.T) {
	tests := map[string]struct {
		fault   ourgroceriestest.Fault
		timeout time.Duration
		status  int // of both requests
		kept    bool
	}{
		"succeeds": {ourgroceriestest.Fault{}, normalTimeout, http.StatusSeeOther, false},
		"fails":    {ourgroceriestest.Fault{Kind: ourgroceriestest.ServerError}, normalTimeout, http.StatusOK, true},
		"times out": {
			ourgroceriestest.Fault{Kind: ourgroceriestest.Hang}, hangTimeout, http.StatusOK, true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newShoppingApproveFixture(t, tt.timeout, true)
			f.planned(t, "2026-03-02", "Curry", "5 onions")
			p := f.proposeShopping(t, nil)
			form := formOf(t, f.open(t, p.ID))
			f.fake.FailInserts(tt.fault)

			start := make(chan struct{})
			results := make(chan *httptest.ResponseRecorder, 2)
			for range 2 {
				go func() {
					<-start
					results <- f.approveShopping(p.ID, form)
				}()
			}
			close(start)
			for range 2 {
				if w := <-results; w.Code != tt.status {
					t.Errorf("status %d, want %d: %s", w.Code, tt.status, w.Body)
				}
			}

			if n := len(f.fake.Inserts()); n != 1 {
				t.Errorf("%d inserts, want exactly 1", n)
			}
			if kept := f.pending(t) == 1; kept != tt.kept {
				t.Errorf("proposal kept = %v, want %v", kept, tt.kept)
			}
		})
	}
}

// sendCount is the count a page's form would post.
func sendCount(t *testing.T, body string) string {
	t.Helper()
	m := sendsRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("page has no send count: %s", body)
	}
	return m[1]
}

const earlierSendNotice = "An earlier approval may already have added these items"

func TestShoppingProposalApproveOutOfDateForm(t *testing.T) {
	f := newShoppingApproveFixture(t, normalTimeout, true)
	f.planned(t, "2026-03-02", "Curry", "5 onions")
	p := f.proposeShopping(t, nil)
	old := formOf(t, f.open(t, p.ID))
	f.fake.FailInserts(ourgroceriestest.Fault{Kind: ourgroceriestest.ServerError})

	failed := wantPage(t, f.approveShopping(p.ID, old), "Could not confirm")
	if old.Get("sends") != "0" || sendCount(t, failed) != "1" {
		t.Errorf("send counts %q then %q, want 0 then 1", old.Get("sends"), sendCount(t, failed))
	}
	if got := sendCount(t, f.open(t, p.ID)); got != "1" {
		t.Errorf("reopened page has send count %q, want 1", got)
	}

	// The same items are still to be added, so only the count holds these back.
	for name, sends := range map[string][]string{
		"an old tab": {"0"}, "missing": nil, "not a number": {"one"}, "empty": {""}, "too new": {"2"},
	} {
		form := url.Values{"item": old["item"]}
		if sends != nil {
			form["sends"] = sends
		}
		body := wantPage(t, f.approveShopping(p.ID, form), earlierSendNotice, `value="onion|5"`)
		if got := sendCount(t, body); got != "1" {
			t.Errorf("%s: refused page has send count %q, want 1", name, got)
		}
		if n := len(f.fake.Inserts()); n != 1 {
			t.Fatalf("%s: %d inserts, want the first only", name, n)
		}
	}

	// The page shown after the failure can send.
	wantRedirect(t, f.approveShopping(p.ID, formOf(t, failed)), "/base/shopping?view=list")
	if n := len(f.fake.Inserts()); n != 2 {
		t.Errorf("%d inserts, want 2", n)
	}
	if n := len(f.handler.sends); n != 0 {
		t.Errorf("%d send counts kept after the proposal was removed", n)
	}
}

// The count lives in memory: a page from before a restart is refused once.
func TestShoppingProposalApproveAfterRestart(t *testing.T) {
	f := newShoppingApproveFixture(t, normalTimeout, true)
	f.planned(t, "2026-03-02", "Curry", "5 onions")
	p := f.proposeShopping(t, nil)
	form := formOf(t, f.open(t, p.ID))
	form.Set("sends", "1")

	body := wantPage(t, f.approveShopping(p.ID, form), earlierSendNotice)
	if n := len(f.fake.Inserts()); n != 0 {
		t.Fatalf("%d inserts, want none", n)
	}
	wantRedirect(t, f.approveShopping(p.ID, formOf(t, body)), "/base/shopping?view=list")
}

func TestShoppingProposalApproveDiscardForgetsCount(t *testing.T) {
	f := newShoppingApproveFixture(t, normalTimeout, true)
	f.planned(t, "2026-03-02", "Curry", "5 onions")
	p := f.proposeShopping(t, nil)
	f.fake.FailInserts(ourgroceriestest.Fault{Kind: ourgroceriestest.ServerError})
	f.approveShopping(p.ID, formOf(t, f.open(t, p.ID)))
	if len(f.handler.sends) != 1 {
		t.Fatalf("send counts = %v, want one", f.handler.sends)
	}

	wantRedirect(t, f.do(http.MethodPost, "/proposals/"+p.ID+"/discard", false), "/base/proposals")

	if len(f.handler.sends) != 0 {
		t.Errorf("send counts after discard = %v", f.handler.sends)
	}
}
