package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/domain"
)

// BindBusinessPage moves reporting ownership into a business principal and
// explicitly grants an existing user access, independently of their lifecycle.
func (s *Store) BindBusinessPage(ctx context.Context, tenant, businessID, businessName string, page domain.Page) error {
	if businessID == "" || businessName == "" || page.PageToken == "" {
		return fmt.Errorf("business identity and Page token are required")
	}
	existing, err := s.PageByID(ctx, tenant, page.PageID)
	if err != nil {
		return err
	}
	owner := "business:" + businessID
	if existing.TenantID != tenant && existing.TenantID != owner {
		return fmt.Errorf("Page already belongs to a different business principal")
	}
	encrypted, err := s.cipher.Encrypt(page.PageToken)
	if err != nil {
		return err
	}
	emptyToken, err := s.cipher.Encrypt("")
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if _, err = tx.ExecContext(ctx, `INSERT INTO tenants
		(id,meta_user_id,display_name,user_token_enc,created_at,updated_at,user_token_expires_at)
		VALUES(?,?,?,?,?,?,0)
		ON CONFLICT(id) DO UPDATE SET display_name=excluded.display_name,updated_at=excluded.updated_at`,
		owner, owner, businessName, emptyToken, now, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO pages
		(tenant_id,page_id,name,ig_user_id,ig_username,page_token_enc,synced_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(tenant_id,page_id) DO UPDATE SET name=excluded.name,
		ig_user_id=excluded.ig_user_id,ig_username=excluded.ig_username,
		page_token_enc=excluded.page_token_enc,synced_at=excluded.synced_at`,
		owner, page.PageID, page.Name, nullable(page.IGUserID), nullable(page.IGUsername), encrypted, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO system_page_tokens(tenant_id,page_id,token_enc,updated_at)
		VALUES(?,?,?,?) ON CONFLICT(tenant_id,page_id) DO UPDATE SET
		token_enc=excluded.token_enc,updated_at=excluded.updated_at`, owner, page.PageID, encrypted, now); err != nil {
		return err
	}
	if existing.TenantID != owner {
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO reporting_snapshots
			(tenant_id,page_id,object_id,kind,report_date,period_start,period_end,captured_at,slot,source,status,payload)
			SELECT ?,page_id,object_id,kind,report_date,period_start,period_end,captured_at,slot,source,status,payload
			FROM reporting_snapshots WHERE tenant_id=? AND page_id=?`, owner, existing.TenantID, page.PageID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM reporting_snapshots WHERE tenant_id=? AND page_id=?`,
			existing.TenantID, page.PageID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO reporting_jobs
			(tenant_id,page_id,job,last_attempt,last_success,next_attempt,lease_until,status)
			SELECT ?,page_id,job,last_attempt,last_success,next_attempt,0,
			CASE WHEN status='running' THEN 'interrupted' ELSE status END
			FROM reporting_jobs WHERE tenant_id=? AND page_id=?`, owner, existing.TenantID, page.PageID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM reporting_jobs WHERE tenant_id=? AND page_id=?`,
			existing.TenantID, page.PageID); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO business_page_access(tenant_id,owner_tenant_id,page_id)
		VALUES(?,?,?) ON CONFLICT(tenant_id,page_id) DO UPDATE SET owner_tenant_id=excluded.owner_tenant_id`,
		tenant, owner, page.PageID); err != nil {
		return err
	}
	return tx.Commit()
}
