package domain

import (
	"context"
	"encoding/json"
	"time"
)

// Snapshot contains observations, never credentials. PeriodEnd is exclusive.
// Lifetime content metrics are observations at CapturedAt, not daily increments.
type Snapshot struct {
	ID          int64           `json:"id"`
	TenantID    string          `json:"-"`
	PageID      string          `json:"page_id"`
	ObjectID    string          `json:"object_id"`
	Kind        string          `json:"kind"`
	ReportDate  string          `json:"report_date"`
	PeriodStart string          `json:"period_start"`
	PeriodEnd   string          `json:"period_end"`
	CapturedAt  time.Time       `json:"captured_at"`
	Slot        int64           `json:"-"`
	Source      string          `json:"source"`
	Status      string          `json:"status"`
	Payload     json.RawMessage `json:"payload"`
}

type HistoryQuery struct {
	PageID, Kind, ObjectID, Since, Until string
	AfterID                              int64
	Limit                                int
	LatestStory                          bool
}

type CollectionStatus struct {
	PageID      string    `json:"page_id"`
	Job         string    `json:"job"`
	LastAttempt time.Time `json:"last_attempt"`
	LastSuccess time.Time `json:"last_success,omitzero"`
	NextAttempt time.Time `json:"next_attempt"`
	Status      string    `json:"status"`
}

// ReportingStore is separate from TenantStore so existing integrations keep
// their interface. Every read remains scoped to the authenticated tenant.
type ReportingStore interface {
	ReportingPages(context.Context) ([]Page, error)
	SaveSnapshot(context.Context, Snapshot) error
	ReadHistory(context.Context, string, HistoryQuery) ([]Snapshot, error)
	CollectionStatuses(context.Context, string, string) ([]CollectionStatus, error)
	ClaimCollection(context.Context, string, string, string, time.Time) (bool, error)
	FinishCollection(context.Context, string, string, string, time.Time, time.Time, bool) error
	KnownStories(context.Context, string) ([]Snapshot, error)
}

type IGProfile struct {
	ID             string `json:"id"`
	Username       string `json:"username"`
	FollowersCount *int64 `json:"followers_count"`
}

// ReportingGraph adds the API operations needed by the background collector.
type ReportingGraph interface {
	GraphClient
	IGProfile(context.Context, string, string) (IGProfile, error)
	ReportingPagePosts(context.Context, string, string, time.Time, int) ([]Post, bool, error)
	ReportingIGMedia(context.Context, string, string, time.Time, int) ([]Media, bool, error)
	ReportingAccountInsights(context.Context, string, string, bool, []string, time.Time, time.Time) (InsightSet, error)
	SystemPage(context.Context, string, string) (Page, error)
}
