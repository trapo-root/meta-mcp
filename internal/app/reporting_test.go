package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/adapters/crypto"
	"github.com/edouard-claude/meta-mcp/internal/adapters/sqlite"
	"github.com/edouard-claude/meta-mcp/internal/domain"
)

type reportingGraphStub struct {
	domain.ReportingGraph
	accountCalls int
}

func supportedMetrics(metrics []string) domain.InsightSet {
	set := domain.InsightSet{Insights: []domain.Insight{}}
	for _, metric := range metrics {
		set.Insights = append(set.Insights, domain.Insight{Metric: metric, Period: "day",
			Values: []domain.InsightValue{{Value: json.RawMessage("7")}}})
	}
	return set
}

func (g *reportingGraphStub) ReportingAccountInsights(_ context.Context, _, _ string, _ bool, metrics []string, _, _ time.Time) (domain.InsightSet, error) {
	g.accountCalls++
	return supportedMetrics(metrics), nil
}
func (g *reportingGraphStub) ReportingPagePosts(context.Context, string, string, time.Time, int) ([]domain.Post, bool, error) {
	return []domain.Post{{PostID: "page_post", CreatedTime: time.Now().Format(time.RFC3339)}}, false, nil
}
func (g *reportingGraphStub) ReportingIGMedia(context.Context, string, string, time.Time, int) ([]domain.Media, bool, error) {
	return []domain.Media{{MediaID: "ig_media", Timestamp: time.Now().Format(time.RFC3339)}}, false, nil
}
func (g *reportingGraphStub) PostInsights(_ context.Context, _, _ string, metrics []string) (domain.InsightSet, error) {
	return supportedMetrics(metrics), nil
}
func (g *reportingGraphStub) IGMediaInsights(_ context.Context, _, _ string, metrics []string) (domain.InsightSet, error) {
	return supportedMetrics(metrics), nil
}
func (g *reportingGraphStub) IGProfile(context.Context, string, string) (domain.IGProfile, error) {
	count := int64(123)
	return domain.IGProfile{ID: "ig", FollowersCount: &count}, nil
}
func (g *reportingGraphStub) IGStories(context.Context, string, string) ([]domain.Media, error) {
	return []domain.Media{{MediaID: "123456", Timestamp: time.Now().Add(-2 * time.Hour).Format("2006-01-02T15:04:05-0700")}}, nil
}

func TestCollectorPersistsHistoryAndResumesWithoutDuplicating(t *testing.T) {
	cipher, err := crypto.New(bytes.Repeat([]byte{4}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.New(t.Context(), filepath.Join(t.TempDir(), "history.db"), cipher)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	for _, id := range []string{"a", "b"} {
		if err := store.UpsertTenant(t.Context(), &domain.Tenant{ID: id, MetaUserID: id, UserToken: "token", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := store.ReplacePages(t.Context(), id, []domain.Page{{PageID: "page", IGUserID: "ig", PageToken: "page-token"}}); err != nil {
			t.Fatal(err)
		}
	}
	graph := &reportingGraphStub{}
	opts := ReportingOptions{Location: time.UTC, BackfillDays: 3, ContentDays: 90, ContentLimit: 500}
	reporter := NewReporter(store, graph, slog.New(slog.DiscardHandler), opts)
	if err := reporter.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	calls := graph.accountCalls
	if err := reporter.collect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if graph.accountCalls != calls {
		t.Fatal("completed jobs were fetched again before their deadline")
	}
	svc := NewService(store, graph, newFakeClock(), "https://example.com", nil)
	svc.ConfigureReporting(store, true, true, opts)
	q := domain.HistoryQuery{PageID: "page", Since: now.AddDate(0, -2, 0).Format(dayLayout), Until: now.Format(dayLayout), Limit: 500}
	history, err := svc.ReportingHistory(t.Context(), "a", q)
	if err != nil || len(history.Records) == 0 {
		t.Fatal("no stored reporting history", err)
	}
	kinds := map[string]bool{}
	for _, row := range history.Records {
		if row.TenantID != "a" {
			t.Fatal("cross-tenant result")
		}
		kinds[row.Kind] = true
	}
	for _, kind := range []string{"ig_account", "page_account", "ig_account_month", "ig_followers", "page_post", "ig_media"} {
		if !kinds[kind] {
			t.Fatal("missing captured kind", kind)
		}
	}
	page, err := store.PageByID(t.Context(), "a", "page")
	if err != nil {
		t.Fatal(err)
	}
	if err := reporter.stories(t.Context(), *page); err != nil {
		t.Fatal(err)
	}
	q.Kind, q.LatestStory = "ig_story", true
	stories, err := svc.ReportingHistory(t.Context(), "a", q)
	if err != nil || len(stories.Records) != 1 {
		t.Fatal("Story not archived", err)
	}
	if _, err := svc.ReportingHistory(t.Context(), "unknown", q); !errors.Is(err, domain.ErrUnknownPage) {
		t.Fatal("unowned history accessible", err)
	}
	// A failed older date must be revisited after leaving the 3-day refresh window.
	started := now.Add(-48 * time.Hour)
	date := now.AddDate(0, 0, -10).Format(dayLayout)
	if _, err := store.ClaimCollection(t.Context(), "a", "page", "accounts:"+date, started); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishCollection(t.Context(), "a", "page", "accounts:"+date, started, now.Add(-time.Hour), false); err != nil {
		t.Fatal(err)
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	days, err := reporter.accountDays(t.Context(), *page, today)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, day := range days {
		if day == 10 {
			found = true
		}
	}
	if !found {
		t.Fatal("failed date was abandoned outside rolling window")
	}
}
