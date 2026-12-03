package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/adapters/crypto"
	"github.com/edouard-claude/meta-mcp/internal/adapters/meta"
	"github.com/edouard-claude/meta-mcp/internal/adapters/sqlite"
	"github.com/edouard-claude/meta-mcp/internal/domain"
)

func TestSystemBindingValidatesTokenAndAssetsBeforeReplacingCredentials(t *testing.T) {
	cipher, err := crypto.New(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.New(t.Context(), filepath.Join(t.TempDir(), "system.db"), cipher)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	if err := store.UpsertTenant(t.Context(), &domain.Tenant{ID: "tenant", MetaUserID: "person", UserToken: "personal", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplacePages(t.Context(), "tenant", []domain.Page{{PageID: "page", IGUserID: "ig", PageToken: "old-page"}}); err != nil {
		t.Fatal(err)
	}
	tokenType := "USER"
	appID := "app"
	igID := "ig"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch strings.TrimPrefix(req.URL.Path, "/v26.0/") {
		case "debug_token":
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"is_valid": true, "type": tokenType, "app_id": appID}})
		case "page":
			json.NewEncoder(w).Encode(map[string]any{"id": "page", "name": "Page", "access_token": "business-page", "instagram_business_account": map[string]any{"id": igID}})
		case "business":
			w.Write([]byte(`{"id":"business","name":"TRAPO"}`))
		case "page/insights":
			w.Write([]byte(`{"data":[{"name":"page_media_view","period":"day","values":[{"value":1}]}]}`))
		case "ig":
			w.Write([]byte(`{"id":"ig","followers_count":100}`))
		case "ig/insights":
			w.Write([]byte(`{"data":[{"name":"reach","period":"day","total_value":{"value":1}}]}`))
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	graph := meta.NewClient(meta.Options{AppID: "app", AppSecret: "secret", Version: "v26.0", GraphBase: server.URL})
	t.Setenv("BIND_SYSTEM_PAGE", "true")
	t.Setenv("SYSTEM_TENANT_ID", "tenant")
	t.Setenv("SYSTEM_BUSINESS_ID", "business")
	t.Setenv("SYSTEM_PAGE_ID", "page")
	t.Setenv("SYSTEM_USER_ACCESS_TOKEN", "system-token")
	t.Setenv("META_APP_ID", "app")
	if err := bindSystemPage(t.Context(), store, graph); err == nil {
		t.Fatal("personal token accepted as system token")
	}
	tokenType = "SYSTEM_USER"
	appID = "other-app"
	if err := bindSystemPage(t.Context(), store, graph); err == nil {
		t.Fatal("other app's token accepted")
	}
	appID = "app"
	igID = "other-ig"
	if err := bindSystemPage(t.Context(), store, graph); err == nil {
		t.Fatal("different Instagram asset accepted")
	}
	page, err := store.PageByID(t.Context(), "tenant", "page")
	if err != nil || page.PageToken != "old-page" {
		t.Fatal("failed binding changed credentials", err)
	}
	igID = "ig"
	if err := bindSystemPage(t.Context(), store, graph); err != nil {
		t.Fatal(err)
	}
	page, err = store.PageByID(t.Context(), "tenant", "page")
	if err != nil || page.PageToken != "business-page" || !page.SystemConnection {
		t.Fatal("valid binding failed", err)
	}
}
