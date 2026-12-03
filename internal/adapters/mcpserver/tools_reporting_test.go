package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/domain"
)

func TestReadOnlyTransportExposesHistoryAndRejectsOtherTenants(t *testing.T) {
	h := newServerHarness(t, true)
	session := h.connect(t, "token-a")
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
		if strings.Contains(tool.Name, "publish") || strings.Contains(tool.Name, "moderate") || strings.Contains(tool.Name, "delete") || strings.Contains(tool.Name, "reply") || strings.Contains(tool.Name, "cancel") {
			t.Fatal("write tool exposed in read-only mode", tool.Name)
		}
	}
	for _, name := range []string{"reporting_history", "ig_story_history", "reporting_status", "ig_account_profile"} {
		if !names[name] {
			t.Fatal("reporting tool missing", name)
		}
	}
	if err := h.store.SaveSnapshot(t.Context(), domain.Snapshot{
		TenantID: "tenant-a", PageID: "page-a", ObjectID: "post-a", Kind: "page_post",
		ReportDate: "2026-12-01", PeriodStart: "2026-12-01T00:00:00Z", PeriodEnd: "2026-12-02T00:00:00Z",
		CapturedAt: time.Now(), Source: "poll", Status: "complete", Payload: json.RawMessage(`{"insights":[]}`),
	}); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"page_id": "page-a", "since": "2026-12-01", "until": "2026-12-01"}
	payload, failed := call(t, session, "reporting_history", args)
	if failed || !strings.Contains(string(payload), "post-a") {
		t.Fatal("history unreadable", string(payload))
	}
	_, failed = call(t, h.connect(t, "token-b"), "reporting_history", args)
	if !failed {
		t.Fatal("cross-tenant history was readable")
	}
	args["until"] = "2025-01-01"
	_, failed = call(t, session, "reporting_history", args)
	if !failed {
		t.Fatal("reversed date range accepted")
	}
}
