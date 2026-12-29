// Package ourgroceries is a minimal client for the (unofficial) OurGroceries
// web API. It exists so Béilí can push shopping items straight into a shared
// OurGroceries list, replacing the older Home Assistant shopping-list webhook
// hop. Items are pushed as "Name (amount)" values; the optional per-item note
// field is supported but currently unused by the push path.
package ourgroceries

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	defaultBaseURL = "https://www.ourgroceries.com"
	defaultTimeout = 15 * time.Second
)

// teamIDRe extracts the team id embedded in the your-lists page HTML, e.g.
// `g_teamId = "abc123";`.
var teamIDRe = regexp.MustCompile(`g_teamId = "(.*?)";`)

// errNoSession means OurGroceries clearly refused a command for lack of a
// session, so the command did nothing.
var errNoSession = errors.New("not signed in")

// Item is a single shopping-list entry. Note carries metadata (quantity, form)
// that the downstream Tesco basket builder uses to match a product.
type Item struct {
	Value string // item name, e.g. "Mushrooms"
	Note  string // metadata, e.g. "625g"
}

// Client talks to the OurGroceries web API. It is safe for concurrent use.
type Client struct {
	baseURL  string
	email    string
	password string
	http     *http.Client

	mu     sync.Mutex
	teamID string
	authed bool
}

// New returns a Client authenticating with the given OurGroceries credentials.
// Login is lazy — it happens on the first command.
func New(email, password string) *Client {
	return NewWithBaseURL(defaultBaseURL, email, password, defaultTimeout)
}

// NewWithBaseURL is New against another server, with timeout bounding each HTTP
// request. It exists so tests can reach a fake server.
func NewWithBaseURL(baseURL, email, password string, timeout time.Duration) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{
		baseURL:  baseURL,
		email:    email,
		password: password,
		http:     &http.Client{Jar: jar, Timeout: timeout, CheckRedirect: checkRedirect},
	}
}

// checkRedirect hands a redirected command back to do, because following it to
// the sign-in page would turn a refused command into a 200. Sign-in and the
// your-lists page follow redirects as usual.
func checkRedirect(_ *http.Request, via []*http.Request) error {
	if via[0].Method == http.MethodPost && via[0].URL.Path == "/your-lists/" {
		return http.ErrUseLastResponse
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

// AddItems adds items to the given list in a single insertItems command. Items
// with an empty Value are skipped; an empty resulting batch is a no-op.
//
// The add is sent a second time only if the first was refused for lack of a
// session. After any other failure it might have worked, so it is not repeated.
func (c *Client) AddItems(ctx context.Context, listID string, items []Item) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	payloadItems := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.Value) == "" {
			continue
		}
		entry := map[string]any{
			"value":  it.Value,
			"listId": listID,
		}
		if it.Note != "" {
			entry["note"] = it.Note
		}
		payloadItems = append(payloadItems, entry)
	}
	if len(payloadItems) == 0 {
		return nil
	}

	send := func() error {
		_, err := c.do(ctx, map[string]any{
			"command": "insertItems",
			"items":   payloadItems,
		})
		return err
	}

	if err := c.ensureAuth(ctx); err != nil {
		return err
	}
	err := send()
	if errors.Is(err, errNoSession) {
		c.authed = false
		if err = c.ensureAuth(ctx); err == nil {
			err = send()
		}
	}
	if err != nil {
		c.authed = false // sign in afresh next time
	}
	return err
}

// ListItem is a single entry read back from a list. CrossedOff reflects whether
// it has been checked off (defaults to false when absent from the response).
type ListItem struct {
	Value      string
	Note       string
	CrossedOff bool
}

// GetList fetches the current items in a list. Like AddItems, it re-authenticates
// once and retries, after any error: reading again does no harm.
func (c *Client) GetList(ctx context.Context, listID string) ([]ListItem, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.ensureAuth(ctx); err != nil {
		return nil, err
	}
	items, err := c.getList(ctx, listID)
	if err != nil {
		c.authed = false
		if reauthErr := c.ensureAuth(ctx); reauthErr != nil {
			return nil, err
		}
		items, err = c.getList(ctx, listID)
		if err != nil {
			c.authed = false // sign in afresh next time
		}
		return items, err
	}
	return items, nil
}

func (c *Client) getList(ctx context.Context, listID string) ([]ListItem, error) {
	body, err := c.do(ctx, map[string]any{
		"command": "getList",
		"listId":  listID,
	})
	if err != nil {
		return nil, err
	}

	var resp struct {
		List *struct {
			Items []struct {
				Value      string `json:"value"`
				Note       string `json:"note"`
				CrossedOff bool   `json:"crossedOff"`
				// Other clients report this is what the real list sends.
				CrossedOffAt any `json:"crossedOffAt"`
			} `json:"items"`
		} `json:"list"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("ourgroceries getList: decode response: %w", err)
	}

	// Without this an odd reply would read as an empty list, and everything on
	// it would be added again.
	if resp.List == nil {
		return nil, errors.New("ourgroceries getList: reply has no list")
	}

	items := make([]ListItem, 0, len(resp.List.Items))
	for _, it := range resp.List.Items {
		items = append(items, ListItem{Value: it.Value, Note: it.Note, CrossedOff: it.CrossedOff || isSet(it.CrossedOffAt)})
	}
	return items, nil
}

// isSet reports whether a decoded JSON value is present and not zero, null,
// false or empty.
func isSet(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != "" && v != "0"
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

func (c *Client) ensureAuth(ctx context.Context) error {
	if c.authed {
		return nil
	}
	return c.login(ctx)
}

// login authenticates, capturing the session cookie (via the cookie jar) and
// the team id (scraped from the your-lists page).
func (c *Client) login(ctx context.Context) error {
	form := url.Values{
		"emailAddress": {c.email},
		"password":     {c.password},
		"action":       {"sign-in"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/sign-in", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("ourgroceries sign-in: %w", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ourgroceries sign-in: status %d", resp.StatusCode)
	}

	teamID, err := c.fetchTeamID(ctx)
	if err != nil {
		return err
	}
	c.teamID = teamID
	c.authed = true
	return nil
}

func (c *Client) fetchTeamID(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/your-lists/", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("ourgroceries your-lists: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	m := teamIDRe.FindSubmatch(body)
	if m == nil {
		return "", fmt.Errorf("ourgroceries: team id not found in your-lists page (login likely failed)")
	}
	return string(m[1]), nil
}

// do sends a JSON command to the your-lists endpoint, merging in the team id,
// and returns the raw response body.
func (c *Client) do(ctx context.Context, payload map[string]any) ([]byte, error) {
	payload["teamId"] = c.teamID
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/your-lists/", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if noSession(resp) {
		return nil, fmt.Errorf("ourgroceries command %v: status %d: %w", payload["command"], resp.StatusCode, errNoSession)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("ourgroceries command %v: status %d", payload["command"], resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// noSession reports whether resp refuses a command for lack of a session.
func noSession(resp *http.Response) bool {
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return true
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		to, err := resp.Location()
		return err == nil && strings.TrimSuffix(to.Path, "/") == "/sign-in"
	}
	return false
}
