package sqlite

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/domain"
)

func reportingFixture(t *testing.T) *Store {
	t.Helper()
	s := newTestStore(t)
	for _, tenant := range []string{"a", "b"} {
		seedTenant(t, s, tenant, "meta-"+tenant, "personal-"+tenant)
		if err := s.ReplacePages(t.Context(), tenant, []domain.Page{{PageID: "shared-page", Name: "Page", PageToken: "page-" + tenant}}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func sampleSnapshot() domain.Snapshot {
	return domain.Snapshot{TenantID: "a", PageID: "shared-page", ObjectID: "post", Kind: "page_post",
		ReportDate: "2026-12-01", PeriodStart: "2026-11-30T16:00:00Z", PeriodEnd: "2026-12-01T16:00:00Z",
		CapturedAt: time.Unix(1000, 0), Source: "poll", Status: "complete",
		Payload: json.RawMessage(`{"insights":[{"metric":"views","values":[{"value":42}]}]}`)}
}

func TestHistoryIsolationRetriesAndFailurePreservation(t *testing.T) {
	s := reportingFixture(t)
	record := sampleSnapshot()
	if err := s.SaveSnapshot(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	// Same slot retries must not duplicate a successful observation or erase
	// it when a subsequent HTTP attempt fails.
	record.CapturedAt = record.CapturedAt.Add(time.Hour)
	record.Status = "partial"
	record.Payload = json.RawMessage(`{"error":"collection failed"}`)
	if err := s.SaveSnapshot(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	q := domain.HistoryQuery{PageID: "shared-page", Since: "2026-12-01", Until: "2026-12-01", Limit: 10}
	rows, err := s.ReadHistory(t.Context(), "a", q)
	if err != nil || len(rows) != 1 || rows[0].Status != "complete" || !bytes.Contains(rows[0].Payload, []byte("42")) {
		t.Fatalf("successful snapshot lost: %+v, %v", rows, err)
	}
	other, err := s.ReadHistory(t.Context(), "b", q)
	if err != nil || len(other) != 0 {
		t.Fatalf("cross-tenant history: %+v %v", other, err)
	}
	// Revoking Page access hides retained history. Reauthorizing can recover it.
	if err := s.ReplacePages(t.Context(), "a", nil); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ReadHistory(t.Context(), "a", q)
	if err != nil || len(rows) != 0 {
		t.Fatal("history readable without current Page access", err)
	}
}

func TestBusinessBindingSurvivesPersonalSyncAndIsEncrypted(t *testing.T) {
	s := reportingFixture(t)
	const token = "business-page-token"
	if err := s.SaveSnapshot(t.Context(), sampleSnapshot()); err != nil {
		t.Fatal(err)
	}
	if err := s.BindBusinessPage(t.Context(), "a", "trapo", "TRAPO", domain.Page{PageID: "shared-page", Name: "Page", PageToken: token}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplacePages(t.Context(), "a", nil); err != nil {
		t.Fatal(err)
	}
	page, err := s.PageByID(t.Context(), "a", "shared-page")
	if err != nil || page.PageToken != token || !page.SystemConnection {
		t.Fatal("binding lost", page, err)
	}
	other, err := s.PageByID(t.Context(), "b", "shared-page")
	if err != nil || other.PageToken == token || other.SystemConnection {
		t.Fatal("binding crossed tenant", err)
	}
	var encrypted []byte
	if err := s.db.QueryRow("SELECT token_enc FROM system_page_tokens WHERE tenant_id='business:trapo'").Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encrypted, []byte(token)) {
		t.Fatal("business token stored in plaintext")
	}
	if err := s.SaveSnapshot(t.Context(), sampleSnapshot()); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTenant(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"system_page_tokens", "reporting_snapshots"} {
		var count int
		if err := s.db.QueryRow("SELECT count(*) FROM " + table + " WHERE tenant_id='a'").Scan(&count); err != nil || count != 0 {
			t.Fatal("tenant deletion left reporting data", table, err)
		}
	}
	q := domain.HistoryQuery{PageID: "shared-page", Since: "2026-12-01", Until: "2026-12-01", Limit: 10}
	rows, err := s.ReadHistory(t.Context(), "business:trapo", q)
	if err != nil || len(rows) != 1 {
		t.Fatal("company history lost after deleting employee", err)
	}
	unauthorized, err := s.ReadHistory(t.Context(), "b", q)
	if err != nil || len(unauthorized) != 0 {
		t.Fatal("company history available without an explicit grant", err)
	}
	if err := s.BindBusinessPage(t.Context(), "b", "trapo", "TRAPO", domain.Page{PageID: "shared-page", Name: "Page", PageToken: token}); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ReadHistory(t.Context(), "b", q)
	if err != nil || len(rows) != 1 {
		t.Fatal("explicit business membership cannot read company history", err)
	}
	pages, err := s.ReportingPages(t.Context())
	if err != nil || len(pages) != 1 || pages[0].TenantID != "business:trapo" {
		t.Fatal("collector duplicated a company Page per member", err)
	}
	due, err := s.TenantsDueForTokenRefresh(t.Context(), time.Now().AddDate(1, 0, 0), time.Now().AddDate(1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	for _, tenant := range due {
		if tenant.ID == "business:trapo" {
			t.Fatal("business principal sent through personal token renewal")
		}
	}
}

func TestReportingLeasesAndPagination(t *testing.T) {
	s := reportingFixture(t)
	now := time.Now().Truncate(time.Second)
	claimed, err := s.ClaimCollection(t.Context(), "a", "shared-page", "stories", now)
	if err != nil || !claimed {
		t.Fatal("initial claim failed", err)
	}
	claimed, err = s.ClaimCollection(t.Context(), "a", "shared-page", "stories", now.Add(time.Minute))
	if err != nil || claimed {
		t.Fatal("concurrent claim allowed", err)
	}
	if err := s.FinishCollection(t.Context(), "a", "shared-page", "stories", now, now.Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	claimed, err = s.ClaimCollection(t.Context(), "a", "shared-page", "stories", now.Add(2*time.Hour))
	if err != nil || !claimed {
		t.Fatal("next scheduled claim failed", err)
	}
	for _, id := range []string{"one", "two"} {
		r := sampleSnapshot()
		r.ObjectID = id
		if err := s.SaveSnapshot(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	q := domain.HistoryQuery{PageID: "shared-page", Since: "2026-12-01", Until: "2026-12-01", Limit: 1}
	first, err := s.ReadHistory(t.Context(), "a", q)
	if err != nil || len(first) != 1 {
		t.Fatal(err)
	}
	q.AfterID = first[0].ID
	second, err := s.ReadHistory(t.Context(), "a", q)
	if err != nil || len(second) != 1 || first[0].ObjectID == second[0].ObjectID {
		t.Fatal("invalid cursor pagination", err)
	}
}
