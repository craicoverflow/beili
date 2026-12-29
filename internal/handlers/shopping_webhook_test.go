package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/craicoverflow/beili/internal/config"
)

func TestAddToShoppingListWritesShoppingFormat(t *testing.T) {
	var got webhookPayload
	webhook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode payload: %v", err)
		}
	}))
	defer webhook.Close()

	h := NewShoppingWebhookHandler(config.Config{ShoppingWebhookURL: webhook.URL}, nil, nil)
	form := url.Values{"ingredient": {"0|1 tbsp olive oil", "1|2 x 400 g can tomatoes", "Salt, to taste"}}
	req := httptest.NewRequest(http.MethodPost, "/meals/1/add-to-shopping", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.HandleAddToShoppingList(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %q", rec.Code, rec.Body)
	}
	want := []string{"Olive oil (15ml)", "Tomatoes (2 x 400g can)", "Salt"}
	if !reflect.DeepEqual(got.Items, want) {
		t.Errorf("items = %q, want %q", got.Items, want)
	}
}
