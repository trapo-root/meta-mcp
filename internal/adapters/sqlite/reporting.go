package sqlite

import (
	"context"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/domain"
)

var _ domain.ReportingStore = (*Store)(nil)

func (s *Store) ReportingPages(ctx context.Context) ([]domain.Page, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM tenants ORDER BY id")
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var pages []domain.Page
	seen := map[string]bool{}
	for _, id := range ids {
		found, err := s.ListPages(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, page := range found {
			key := page.TenantID + "\x00" + page.PageID
			if !seen[key] {
				seen[key] = true
				pages = append(pages, page)
			}
		}
	}
	return pages, nil
}

func (s *Store) SaveSnapshot(ctx context.Context, r domain.Snapshot) error {
	owner, err := s.reportingOwner(ctx, r.TenantID, r.PageID)
	if err != nil {
		return err
	}
	r.TenantID = owner
	_, err = s.db.ExecContext(ctx, `INSERT INTO reporting_snapshots
		(tenant_id,page_id,object_id,kind,report_date,period_start,period_end,captured_at,slot,source,status,payload)
		SELECT ?,?,?,?,?,?,?,?,?,?,?,?
		WHERE EXISTS(SELECT 1 FROM pages WHERE tenant_id=? AND page_id=?)
		ON CONFLICT(tenant_id,page_id,object_id,kind,period_start,period_end,slot,source)
		DO UPDATE SET captured_at=excluded.captured_at,status=excluded.status,payload=excluded.payload
		WHERE excluded.captured_at >= reporting_snapshots.captured_at
		AND (excluded.status='complete' OR reporting_snapshots.status<>'complete')
		AND (json_extract(excluded.payload,'$.error') IS NULL
		     OR json_extract(reporting_snapshots.payload,'$.error') IS NOT NULL)`,
		r.TenantID, r.PageID, r.ObjectID, r.Kind, r.ReportDate, r.PeriodStart, r.PeriodEnd,
		r.CapturedAt.Unix(), r.Slot, r.Source, r.Status, string(r.Payload), r.TenantID, r.PageID)
	return err
}

const snapshotColumns = `s.id,s.tenant_id,s.page_id,s.object_id,s.kind,s.report_date,
	s.period_start,s.period_end,s.captured_at,s.slot,s.source,s.status,s.payload`

func scanSnapshot(row scanner) (domain.Snapshot, error) {
	var r domain.Snapshot
	var captured int64
	var payload string
	err := row.Scan(&r.ID, &r.TenantID, &r.PageID, &r.ObjectID, &r.Kind, &r.ReportDate,
		&r.PeriodStart, &r.PeriodEnd, &captured, &r.Slot, &r.Source, &r.Status, &payload)
	r.CapturedAt = time.Unix(captured, 0).UTC()
	r.Payload = []byte(payload)
	return r, err
}

func (s *Store) ReadHistory(ctx context.Context, tenant string, q domain.HistoryQuery) ([]domain.Snapshot, error) {
	owner, err := s.reportingOwner(ctx, tenant, q.PageID)
	if err != nil {
		return nil, err
	}
	query := `SELECT ` + snapshotColumns + ` FROM reporting_snapshots s
		WHERE s.tenant_id=? AND s.page_id=? AND s.report_date>=? AND s.report_date<=? AND s.id>?
		AND EXISTS(SELECT 1 FROM pages p WHERE p.tenant_id=s.tenant_id AND p.page_id=s.page_id)
		AND (s.tenant_id=? OR EXISTS(SELECT 1 FROM business_page_access a
			WHERE a.tenant_id=? AND a.owner_tenant_id=s.tenant_id AND a.page_id=s.page_id))`
	args := []any{owner, q.PageID, q.Since, q.Until, q.AfterID, tenant, tenant}
	for _, filter := range []struct{ column, value string }{{"kind", q.Kind}, {"object_id", q.ObjectID}} {
		if filter.value != "" {
			query += " AND s." + filter.column + "=?"
			args = append(args, filter.value)
		}
	}
	if q.LatestStory {
		query += ` AND NOT EXISTS(SELECT 1 FROM reporting_snapshots newer
			WHERE newer.tenant_id=s.tenant_id AND newer.page_id=s.page_id
			AND newer.kind=s.kind AND newer.object_id=s.object_id
			AND (newer.captured_at>s.captured_at OR (newer.captured_at=s.captured_at AND newer.id>s.id)))`
	}
	query += " ORDER BY s.id LIMIT ?"
	args = append(args, q.Limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Snapshot{}
	for rows.Next() {
		r, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ClaimCollection(ctx context.Context, tenant, page, job string, now time.Time) (bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO reporting_jobs
		(tenant_id,page_id,job,last_attempt,next_attempt,lease_until,status)
		VALUES(?,?,?,?,?,?,'running')
		ON CONFLICT(tenant_id,page_id,job) DO UPDATE SET
		last_attempt=excluded.last_attempt,lease_until=excluded.lease_until,status='running'
		WHERE reporting_jobs.next_attempt<=? AND reporting_jobs.lease_until<=?`,
		tenant, page, job, now.Unix(), now.Unix(), now.Add(35*time.Minute).Unix(), now.Unix(), now.Unix())
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *Store) FinishCollection(ctx context.Context, tenant, page, job string, started, next time.Time, success bool) error {
	status := "partial"
	if success {
		status = "complete"
	}
	_, err := s.db.ExecContext(ctx, `UPDATE reporting_jobs SET status=?,next_attempt=?,lease_until=0,
		last_success=CASE WHEN ? THEN ? ELSE last_success END
		WHERE tenant_id=? AND page_id=? AND job=? AND last_attempt=?`,
		status, next.Unix(), success, time.Now().Unix(), tenant, page, job, started.Unix())
	return err
}

func (s *Store) CollectionStatuses(ctx context.Context, tenant, page string) ([]domain.CollectionStatus, error) {
	owner, err := s.reportingOwner(ctx, tenant, page)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT page_id,job,last_attempt,last_success,next_attempt,
		CASE WHEN status='running' AND lease_until<unixepoch() THEN 'interrupted' ELSE status END
		FROM reporting_jobs WHERE tenant_id=? AND page_id=? ORDER BY job`, owner, page)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.CollectionStatus{}
	for rows.Next() {
		var r domain.CollectionStatus
		var attempt, success, next int64
		if err := rows.Scan(&r.PageID, &r.Job, &attempt, &success, &next, &r.Status); err != nil {
			return nil, err
		}
		r.LastAttempt = time.Unix(attempt, 0).UTC()
		r.NextAttempt = time.Unix(next, 0).UTC()
		if success > 0 {
			r.LastSuccess = time.Unix(success, 0).UTC()
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) reportingOwner(ctx context.Context, tenant, page string) (string, error) {
	var owner string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(
		(SELECT owner_tenant_id FROM business_page_access WHERE tenant_id=? AND page_id=?),?)`,
		tenant, page, tenant).Scan(&owner)
	return owner, err
}

func (s *Store) KnownStories(ctx context.Context, id string) ([]domain.Snapshot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+snapshotColumns+` FROM reporting_snapshots s
		WHERE s.kind='ig_story' AND s.object_id=?
		AND EXISTS(SELECT 1 FROM pages p WHERE p.tenant_id=s.tenant_id AND p.page_id=s.page_id)
		AND NOT EXISTS(SELECT 1 FROM reporting_snapshots n WHERE n.tenant_id=s.tenant_id
		AND n.page_id=s.page_id AND n.kind=s.kind AND n.object_id=s.object_id AND n.id>s.id)`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Snapshot
	for rows.Next() {
		r, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
