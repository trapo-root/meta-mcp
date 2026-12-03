package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/adapters/meta"
	"github.com/edouard-claude/meta-mcp/internal/adapters/sqlite"
)

// Binding is an operator-only command. Secrets come from a protected env file,
// never from MCP arguments, command-line arguments or logs.
func bindSystemPage(ctx context.Context, store *sqlite.Store, graph *meta.Client) error {
	if os.Getenv("BIND_SYSTEM_PAGE") != "true" {
		return nil
	}
	tenant, pageID, token := os.Getenv("SYSTEM_TENANT_ID"), os.Getenv("SYSTEM_PAGE_ID"), os.Getenv("SYSTEM_USER_ACCESS_TOKEN")
	businessID := os.Getenv("SYSTEM_BUSINESS_ID")
	if tenant == "" || pageID == "" || token == "" || businessID == "" {
		return fmt.Errorf("binding requires SYSTEM_TENANT_ID, SYSTEM_BUSINESS_ID, SYSTEM_PAGE_ID and SYSTEM_USER_ACCESS_TOKEN")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	existing, err := store.PageByID(ctx, tenant, pageID)
	if err != nil {
		return fmt.Errorf("target tenant does not have this Page")
	}
	status, err := graph.DebugToken(ctx, token)
	if err != nil || !status.Valid || status.Type != "SYSTEM_USER" || status.AppID != os.Getenv("META_APP_ID") {
		return fmt.Errorf("a valid SYSTEM_USER token belonging to this Meta app is required")
	}
	page, err := graph.SystemPage(ctx, token, pageID)
	if err != nil {
		return fmt.Errorf("system token could not obtain this Page's access token")
	}
	business, err := graph.SystemBusiness(ctx, token, businessID)
	if err != nil {
		return fmt.Errorf("system token could not verify the requested Meta business")
	}
	if page.IGUserID != existing.IGUserID {
		return fmt.Errorf("Instagram asset differs from the authorized tenant's Page; synchronize and review assets first")
	}
	set, err := graph.PageInsights(ctx, page.PageToken, pageID, []string{"page_media_view"},
		time.Now().Add(-72*time.Hour), time.Now().Add(-24*time.Hour))
	if err != nil || len(set.Rejected) > 0 || len(set.Insights) == 0 {
		return fmt.Errorf("system Page insights access could not be verified")
	}
	if page.HasInstagram() {
		if _, err := graph.IGProfile(ctx, page.PageToken, page.IGUserID); err != nil {
			return fmt.Errorf("system Instagram access could not be verified")
		}
		insights, err := graph.IGAccountInsights(ctx, page.PageToken, page.IGUserID, []string{"reach"},
			time.Now().Add(-72*time.Hour), time.Now().Add(-24*time.Hour))
		if err != nil || len(insights.Rejected) > 0 || len(insights.Insights) == 0 {
			return fmt.Errorf("system Instagram insights access could not be verified")
		}
	}
	if err := store.BindBusinessPage(ctx, tenant, businessID, business.Name, page); err != nil {
		return fmt.Errorf("could not store system Page binding")
	}
	fmt.Fprintln(os.Stderr, "Business-owned Page connection stored. Reporting history retained and access granted to the selected user.")
	return nil
}
