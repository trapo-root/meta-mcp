package httpserver

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/adapters/crypto"
	"github.com/edouard-claude/meta-mcp/internal/adapters/sqlite"
	"github.com/edouard-claude/meta-mcp/internal/domain"
)

func TestStoryWebhookVerifiesSignaturesAndDeduplicatesFinalMetrics(t *testing.T) {
	cipher, err := crypto.New(bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.New(t.Context(), filepath.Join(t.TempDir(), "webhook.db"), cipher)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC().Truncate(time.Second)
	for _, id := range []string{"a", "b"} {
		if err := store.UpsertTenant(t.Context(), &domain.Tenant{ID: id, MetaUserID: id, UserToken: "token", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := store.ReplacePages(t.Context(), id, []domain.Page{{PageID: "page-" + id, IGUserID: "ig-" + id, PageToken: "token"}}); err != nil {
			t.Fatal(err)
		}
	}
	published := now.Add(-25 * time.Hour)
	if err := store.SaveSnapshot(t.Context(), domain.Snapshot{
		TenantID: "a", PageID: "page-a", ObjectID: "123456", Kind: "ig_story",
		ReportDate: published.Format("2006-01-02"), PeriodStart: published.Format(time.RFC3339),
		PeriodEnd: published.Add(24 * time.Hour).Format(time.RFC3339), CapturedAt: published.Add(time.Hour),
		Source: "poll", Status: "partial", Payload: json.RawMessage(`{"insights":[]}`),
	}); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"object": "instagram", "entry": []any{map[string]any{
		"id": "ig-a", "time": now.Unix(), "changes": []any{map[string]any{"field": "story_insights",
			"value": map[string]any{"media_id": 123456, "reach": 42, "replies": -1}}},
	}}})
	secret := "app-secret"
	handler := StoryWebhook(store, secret, strings.Repeat("v", 32), time.UTC)
	send := func(valid bool) int {
		req := httptest.NewRequest(http.MethodPost, "/meta/story-insights", bytes.NewReader(body))
		if valid {
			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(body)
			req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := send(false); code != http.StatusForbidden {
		t.Fatal("unsigned webhook accepted", code)
	}
	for i := 0; i < 2; i++ {
		if code := send(true); code != http.StatusOK {
			t.Fatal("valid webhook failed", code)
		}
	}
	q := domain.HistoryQuery{PageID: "page-a", Kind: "ig_story", Since: published.Format("2006-01-02"), Until: now.Format("2006-01-02"), Limit: 10}
	rows, err := store.ReadHistory(t.Context(), "a", q)
	if err != nil || len(rows) != 2 {
		t.Fatal("webhook duplicate was not deduplicated", len(rows), err)
	}
	q.LatestStory = true
	rows, err = store.ReadHistory(t.Context(), "a", q)
	if err != nil || len(rows) != 1 || rows[0].Source != "webhook" || !bytes.Contains(rows[0].Payload, []byte("-1")) {
		t.Fatal("final metrics or suppression value lost", rows, err)
	}
	q.PageID = "page-b"
	other, err := store.ReadHistory(t.Context(), "b", q)
	if err != nil || len(other) != 0 {
		t.Fatal("Story crossed tenant boundary", err)
	}
	verify := httptest.NewRecorder()
	handler.ServeHTTP(verify, httptest.NewRequest(http.MethodGet, "/meta/story-insights?hub.mode=subscribe&hub.verify_token="+strings.Repeat("v", 32)+"&hub.challenge=123", nil))
	if verify.Code != http.StatusOK || verify.Body.String() != "123" {
		t.Fatal("subscription verification failed")
	}
}
