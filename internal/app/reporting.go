package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/domain"
)

type ReportingOptions struct {
	Location     *time.Location
	BackfillDays int
	ContentDays  int
	ContentLimit int
}

// Reporter runs independently of MCP requests. SQLite leases make restarts and
// concurrent processes safe. Each job is bounded to 30 minutes by its caller.
type Reporter struct {
	store  domain.ReportingStore
	graph  domain.ReportingGraph
	logger *slog.Logger
	opts   ReportingOptions
}

func NewReporter(store domain.ReportingStore, graph domain.ReportingGraph, logger *slog.Logger, opts ReportingOptions) *Reporter {
	return &Reporter{store: store, graph: graph, logger: logger, opts: opts}
}

func (r *Reporter) Run(ctx context.Context) {
	storiesDone := make(chan struct{})
	go func() {
		defer close(storiesDone)
		r.storyLoop(ctx)
	}()
	defer func() { <-storiesDone }()
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		if err := r.collect(ctx); err != nil && ctx.Err() == nil {
			r.logger.Error("reporting sweep failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Story capture has its own loop so a long backfill cannot delay it.
func (r *Reporter) storyLoop(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for {
		pages, err := r.store.ReportingPages(ctx)
		if err == nil {
			for _, page := range pages {
				if ctx.Err() != nil {
					return
				}
				if page.HasInstagram() {
					r.job(ctx, page, "stories", time.Now().Add(time.Hour), func(jobCtx context.Context) error {
						return r.stories(jobCtx, page)
					})
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Reporter) collect(ctx context.Context) error {
	pages, err := r.store.ReportingPages(ctx)
	if err != nil {
		return err
	}
	for _, page := range pages {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now := time.Now().In(r.opts.Location)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, r.opts.Location)
		nextDay := today.AddDate(0, 0, 1).Add(3 * time.Hour)
		days, err := r.accountDays(ctx, page, today)
		if err != nil {
			return err
		}
		for _, day := range days {
			start := today.AddDate(0, 0, -day)
			end := start.AddDate(0, 0, 1)
			next := nextDay
			if day > 3 {
				next = now.AddDate(1, 0, 0)
			}
			r.job(ctx, page, "accounts:"+start.Format(dayLayout), next, func(jobCtx context.Context) error {
				return r.accounts(jobCtx, page, start, end, "day")
			})
		}
		if page.HasInstagram() {
			r.job(ctx, page, "followers", nextDay, func(jobCtx context.Context) error {
				return r.followers(jobCtx, page)
			})
			monthEnd := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, r.opts.Location)
			monthStart := monthEnd.AddDate(0, -1, 0)
			r.job(ctx, page, "ig_month:"+monthStart.Format(dayLayout), nextDay, func(jobCtx context.Context) error {
				return r.accounts(jobCtx, page, monthStart, monthEnd, "month")
			})
		}
		r.job(ctx, page, "content", nextDay, func(jobCtx context.Context) error {
			return r.content(jobCtx, page, today.AddDate(0, 0, -r.opts.ContentDays))
		})
	}
	return nil
}

// Recover dates missed during downtime and retry failed dates even after they
// leave the normal rolling refresh window. Meta's oldest days remain bounded.
func (r *Reporter) accountDays(ctx context.Context, page domain.Page, today time.Time) ([]int, error) {
	jobs, err := r.store.CollectionStatuses(ctx, page.TenantID, page.PageID)
	if err != nil {
		return nil, err
	}
	offsets := map[int]bool{}
	for day := 1; day <= r.opts.BackfillDays; day++ {
		offsets[day] = true
	}
	var latest time.Time
	for _, job := range jobs {
		raw, ok := strings.CutPrefix(job.Job, "accounts:")
		if !ok {
			continue
		}
		date, err := time.ParseInLocation(dayLayout, raw, r.opts.Location)
		if err != nil {
			continue
		}
		if date.After(latest) {
			latest = date
		}
		days := calendarDays(today, date)
		if job.Status != "complete" && days >= 1 && days <= 89 {
			offsets[days] = true
		}
	}
	if !latest.IsZero() {
		missing := min(89, calendarDays(today, latest))
		for day := 1; day <= missing; day++ {
			offsets[day] = true
		}
	}
	out := make([]int, 0, len(offsets))
	for day := range offsets {
		out = append(out, day)
	}
	sort.Ints(out)
	return out, nil
}

func calendarDays(end, start time.Time) int {
	endDate := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
	startDate := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	return int(endDate.Sub(startDate).Hours() / 24)
}

func (r *Reporter) job(ctx context.Context, page domain.Page, name string, next time.Time, run func(context.Context) error) {
	started := time.Now()
	claimed, err := r.store.ClaimCollection(ctx, page.TenantID, page.PageID, name, started)
	if err != nil || !claimed {
		return
	}
	timeout := 30 * time.Minute
	if name == "stories" {
		timeout = 5 * time.Minute
	}
	jobCtx, cancel := context.WithTimeout(ctx, timeout)
	err = run(jobCtx)
	cancel()
	success := err == nil
	if !success {
		next = time.Now().Add(time.Hour)
		r.logger.Warn("reporting job incomplete", "page_id", page.PageID, "job", name)
	}
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finishCancel()
	if err := r.store.FinishCollection(finishCtx, page.TenantID, page.PageID, name, started, next, success); err != nil {
		r.logger.Error("reporting status could not be saved", "page_id", page.PageID, "job", name)
	}
}

type snapshotData struct {
	Insights  []domain.Insight `json:"insights"`
	Requested []string         `json:"requested_metrics,omitempty"`
	Rejected  []string         `json:"rejected_metrics,omitempty"`
	Missing   []string         `json:"missing_metrics,omitempty"`
	Content   any              `json:"content,omitempty"`
	Error     string           `json:"error,omitempty"`
	Note      string           `json:"note,omitempty"`
}

func (r *Reporter) save(ctx context.Context, page domain.Page, kind, objectID string, start, end time.Time, slot int64, data snapshotData) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	status := "complete"
	if data.Error != "" || len(data.Rejected) > 0 || len(data.Missing) > 0 {
		status = "partial"
	}
	return r.store.SaveSnapshot(ctx, domain.Snapshot{
		TenantID: page.TenantID, PageID: page.PageID, Kind: kind, ObjectID: objectID,
		ReportDate:  start.In(r.opts.Location).Format(dayLayout),
		PeriodStart: start.UTC().Format(time.RFC3339), PeriodEnd: end.UTC().Format(time.RFC3339),
		CapturedAt: time.Now().UTC(), Slot: slot, Source: "poll", Status: status, Payload: raw,
	})
}

// safeCollectionError deliberately excludes Meta's free-form error message,
// transport URLs, tokens, and app-secret proof.
func safeCollectionError(err error) string {
	if err == nil {
		return ""
	}
	if ge, ok := domain.AsGraphError(err); ok {
		return fmt.Sprintf("Meta API error %d/%d", ge.Code, ge.Subcode)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "collection timeout"
	}
	return "collection failed"
}

func insightData(set domain.InsightSet, requested []string, err error) snapshotData {
	data := snapshotData{Insights: set.Insights, Requested: requested, Rejected: set.Rejected, Error: safeCollectionError(err)}
	for _, name := range requested {
		found := false
		for _, metric := range set.Insights {
			if metric.Metric == name {
				for _, value := range metric.Values {
					if len(value.Value) > 0 && string(value.Value) != "null" {
						found = true
					}
				}
			}
		}
		if !found {
			data.Missing = append(data.Missing, name)
		}
	}
	return data
}

func (r *Reporter) accounts(ctx context.Context, page domain.Page, start, end time.Time, period string) error {
	var problems []error
	platforms := []bool{false, true}
	if period == "month" {
		platforms = []bool{true}
	}
	for _, ig := range platforms {
		if ig && !page.HasInstagram() {
			continue
		}
		id, kind := page.PageID, "page_account"
		metrics := []string{"page_media_view", "page_total_media_view_unique", "page_post_engagements", "page_daily_follows", "page_daily_unfollows", "page_follows"}
		if ig {
			id, kind = page.IGUserID, "ig_account"
			metrics = []string{"reach", "views", "accounts_engaged", "total_interactions", "likes", "comments", "shares", "saves", "follows_and_unfollows"}
		}
		if period == "month" {
			kind += "_month"
		}
		set, err := r.graph.ReportingAccountInsights(ctx, page.PageToken, id, ig, metrics, start, end)
		data := insightData(set, metrics, err)
		data.Note = "Exact requested interval. Preserve API end_time boundaries. Unique metrics must not be summed across days."
		saveErr := r.save(ctx, page, kind, id, start, end, 0, data)
		if err != nil || saveErr != nil {
			problems = append(problems, errors.New("account collection failed"))
		}
	}
	return errors.Join(problems...)
}

func (r *Reporter) followers(ctx context.Context, page domain.Page) error {
	now := time.Now().In(r.opts.Location)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, r.opts.Location)
	profile, err := r.graph.IGProfile(ctx, page.PageToken, page.IGUserID)
	data := snapshotData{Content: profile, Error: safeCollectionError(err),
		Note: "Observed follower total at captured_at. Difference between totals is net change, not exact unfollows."}
	if profile.FollowersCount == nil {
		data.Missing = []string{"followers_count"}
		if err == nil {
			err = errors.New("follower total unavailable")
		}
	}
	if saveErr := r.save(ctx, page, "ig_followers", page.IGUserID, start, start.AddDate(0, 0, 1), 0, data); saveErr != nil {
		return saveErr
	}
	return err
}

func (r *Reporter) stories(ctx context.Context, page domain.Page) error {
	stories, err := r.graph.IGStories(ctx, page.PageToken, page.IGUserID)
	if err != nil {
		return err
	}
	var problems []error
	metrics := []string{"reach", "views", "replies", "navigation", "total_interactions"}
	for _, story := range stories {
		start, err := time.Parse(time.RFC3339, story.Timestamp)
		if err != nil {
			start, err = time.Parse("2006-01-02T15:04:05-0700", story.Timestamp)
		}
		if err != nil {
			problems = append(problems, errors.New("story timestamp missing"))
			continue
		}
		set, err := r.graph.IGMediaInsights(ctx, page.PageToken, story.MediaID, metrics)
		data := insightData(set, metrics, err)
		data.Content = map[string]any{"media_id": story.MediaID, "timestamp": story.Timestamp, "type": story.Type, "caption": story.Caption, "permalink": story.Permalink}
		data.Note = "Intermediate polling snapshot. Last polling sample may miss engagement before expiry."
		slot := time.Now().Unix() / 3600
		saveErr := r.save(ctx, page, "ig_story", story.MediaID, start, start.Add(24*time.Hour), slot, data)
		if err != nil || saveErr != nil {
			problems = append(problems, errors.New("story capture failed"))
		}
	}
	return errors.Join(problems...)
}

func (r *Reporter) content(ctx context.Context, page domain.Page, since time.Time) error {
	var problems []error
	now := time.Now().In(r.opts.Location)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, r.opts.Location)
	end := start.AddDate(0, 0, 1)
	posts, truncated, err := r.graph.ReportingPagePosts(ctx, page.PageToken, page.PageID, since, r.opts.ContentLimit)
	if truncated || err != nil {
		problems = append(problems, errors.New("Facebook content listing incomplete"))
	}
	for _, post := range posts {
		set, err := r.graph.PostInsights(ctx, page.PageToken, post.PostID, DefaultPostMetrics)
		data := insightData(set, DefaultPostMetrics, err)
		data.Content = map[string]any{"post_id": post.PostID, "created_time": post.CreatedTime, "message": post.Message, "permalink": post.Permalink}
		data.Note = "Lifetime counters observed on report_date. Do not sum daily snapshots."
		saveErr := r.save(ctx, page, "page_post", post.PostID, start, end, 0, data)
		if err != nil || saveErr != nil {
			problems = append(problems, errors.New("post capture failed"))
		}
	}
	if !page.HasInstagram() {
		return errors.Join(problems...)
	}
	media, truncated, err := r.graph.ReportingIGMedia(ctx, page.PageToken, page.IGUserID, since, r.opts.ContentLimit)
	if truncated || err != nil {
		problems = append(problems, errors.New("Instagram content listing incomplete"))
	}
	for _, item := range media {
		set, err := r.graph.IGMediaInsights(ctx, page.PageToken, item.MediaID, DefaultIGMediaMetrics)
		data := insightData(set, DefaultIGMediaMetrics, err)
		data.Content = map[string]any{"media_id": item.MediaID, "timestamp": item.Timestamp, "type": item.Type, "caption": item.Caption, "permalink": item.Permalink}
		data.Note = "Lifetime counters observed on report_date. Do not sum daily snapshots."
		saveErr := r.save(ctx, page, "ig_media", item.MediaID, start, end, 0, data)
		if err != nil || saveErr != nil {
			problems = append(problems, errors.New("media capture failed"))
		}
	}
	return errors.Join(problems...)
}
