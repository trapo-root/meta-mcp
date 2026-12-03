package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/domain"
)

type HistoryResult struct {
	Records     []domain.Snapshot `json:"records"`
	NextAfterID int64             `json:"next_after_id,omitempty"`
	Note        string            `json:"note"`
}

func (s *Service) ReportingHistory(ctx context.Context, tenant string, q domain.HistoryQuery) (HistoryResult, error) {
	if s.reporting == nil {
		return HistoryResult{}, errors.New("reporting is unavailable")
	}
	if _, err := s.page(ctx, tenant, q.PageID); err != nil {
		return HistoryResult{}, err
	}
	start, err := parseDay(q.Since, "since")
	if err != nil {
		return HistoryResult{}, err
	}
	end, err := parseDay(q.Until, "until")
	if err != nil {
		return HistoryResult{}, err
	}
	if end.Before(start) || end.Sub(start) > 366*24*time.Hour || q.AfterID < 0 {
		return HistoryResult{}, errors.New("use an ordered date range of at most 366 days and a nonnegative cursor")
	}
	switch q.Kind {
	case "", "page_account", "ig_account", "ig_account_month", "page_post", "ig_media", "ig_followers", "ig_story":
	default:
		return HistoryResult{}, errors.New("unknown history kind")
	}
	limit := clampLimit(q.Limit, 100, 500)
	q.Limit = limit + 1
	records, err := s.reporting.ReadHistory(ctx, tenant, q)
	if err != nil {
		return HistoryResult{}, err
	}
	result := HistoryResult{Records: records, Note: "Report dates follow REPORTING_TIMEZONE. Missing records are not zero. Account intervals and API end_time boundaries are preserved. Post metrics are lifetime observations. Never sum daily unique reach or lifetime counters."}
	if len(records) > limit {
		result.Records = records[:limit]
		result.NextAfterID = records[limit-1].ID
	}
	return result, nil
}

type ReportingStatusResult struct {
	Enabled               bool                      `json:"enabled"`
	Timezone              string                    `json:"timezone"`
	ContentDays           int                       `json:"content_days"`
	ContentLimit          int                       `json:"content_limit_per_platform"`
	Jobs                  []domain.CollectionStatus `json:"jobs"`
	SystemConnection      bool                      `json:"system_connection"`
	BusinessOwned         bool                      `json:"business_owned"`
	SystemTokenValid      *bool                     `json:"system_token_valid,omitempty"`
	SystemTokenExpiresAt  string                    `json:"system_token_expires_at,omitempty"`
	SystemTokenCheckError bool                      `json:"system_token_check_error,omitempty"`
}

func (s *Service) ReportingStatus(ctx context.Context, tenant, page string) (*ReportingStatusResult, error) {
	if s.reporting == nil {
		return nil, errors.New("reporting is unavailable")
	}
	connection, err := s.page(ctx, tenant, page)
	if err != nil {
		return nil, err
	}
	jobs, err := s.reporting.CollectionStatuses(ctx, tenant, page)
	if err != nil {
		return nil, err
	}
	result := &ReportingStatusResult{
		Enabled: s.reportingEnabled, Timezone: s.reportingOptions.Location.String(),
		ContentDays: s.reportingOptions.ContentDays, ContentLimit: s.reportingOptions.ContentLimit, Jobs: jobs,
		SystemConnection: connection.SystemConnection,
		BusinessOwned:    strings.HasPrefix(connection.TenantID, "business:"),
	}
	if connection.SystemConnection {
		status, err := s.graph.DebugToken(ctx, connection.PageToken)
		if err != nil {
			result.SystemTokenCheckError = true
		} else {
			result.SystemTokenValid = &status.Valid
			if !status.ExpiresAt.IsZero() {
				result.SystemTokenExpiresAt = status.ExpiresAt.Format(time.RFC3339)
			}
		}
	}
	return result, nil
}

func (s *Service) IGAccountProfile(ctx context.Context, tenant, pageID string) (domain.IGProfile, error) {
	page, err := s.igPage(ctx, tenant, pageID)
	if err != nil {
		return domain.IGProfile{}, err
	}
	graph, ok := s.graph.(domain.ReportingGraph)
	if !ok {
		return domain.IGProfile{}, errors.New("profile API is unavailable")
	}
	return graph.IGProfile(ctx, page.PageToken, page.IGUserID)
}
