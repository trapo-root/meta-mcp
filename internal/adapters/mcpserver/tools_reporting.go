package mcpserver

import (
	"context"

	"github.com/edouard-claude/meta-mcp/internal/domain"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type HistoryArgs struct {
	PageID   string `json:"page_id" jsonschema:"Authorized Facebook Page ID."`
	Since    string `json:"since" jsonschema:"First inclusive report date YYYY-MM-DD."`
	Until    string `json:"until" jsonschema:"Last inclusive report date YYYY-MM-DD. Maximum range 366 days."`
	Kind     string `json:"kind,omitempty" jsonschema:"page_account, ig_account, ig_account_month, page_post, ig_media, ig_followers, or ig_story. Omit for all."`
	ObjectID string `json:"object_id,omitempty" jsonschema:"Optional account, post or Story ID."`
	AfterID  int64  `json:"after_id,omitempty" jsonschema:"Continue using next_after_id from the previous response."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Default 100, maximum 500."`
}

func (d *deps) registerReportingTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "reporting_history", Title: "Stored reporting history",
		Description: "Reads stored metrics by reporting date. Does not fetch Meta. Check status and missing/rejected metrics. Lifetime post totals are snapshots, not daily increments. Daily reach cannot be added to obtain monthly unique reach.",
		Annotations: readOnly()}, d.toolReportingHistory)
	mcp.AddTool(srv, &mcp.Tool{Name: "ig_story_history", Title: "Archived Instagram Story insights",
		Description: "Returns the latest stored observation for each Story published within the date range. Polling is intermediate. Webhook records are final notifications when available. Never treat suppressed -1 counts as zero.",
		Annotations: readOnly()}, d.toolStoryHistory)
	mcp.AddTool(srv, &mcp.Tool{Name: "reporting_status", Title: "Reporting collection status",
		Description: "Shows collection attempts, last success, next attempt and partial jobs. Content polling covers REPORTING_CONTENT_DAYS, with a configured per-platform content cap. Empty history is not evidence of zero performance.",
		Annotations: readOnly()}, d.toolReportingStatus)
	mcp.AddTool(srv, &mcp.Tool{Name: "ig_account_profile", Title: "Instagram follower total",
		Description: "Reads the current followers_count account field. Historical totals are in reporting_history with kind ig_followers. Differences are net growth, not exact unfollows.",
		Annotations: readOnly()}, d.toolIGProfile)
}

func (d *deps) history(ctx context.Context, req *mcp.CallToolRequest, args HistoryArgs, stories bool) (*mcp.CallToolResult, any, error) {
	tenant, err := tenantID(req)
	if err != nil {
		return nil, nil, err
	}
	if stories {
		args.Kind = "ig_story"
	}
	result, err := d.svc.ReportingHistory(ctx, tenant, domain.HistoryQuery{
		PageID: args.PageID, Since: args.Since, Until: args.Until, Kind: args.Kind, ObjectID: args.ObjectID,
		AfterID: args.AfterID, Limit: args.Limit, LatestStory: stories,
	})
	if err != nil {
		return nil, nil, d.toolError("reporting_history", err)
	}
	return jsonResult(result)
}

func (d *deps) toolReportingHistory(ctx context.Context, req *mcp.CallToolRequest, args HistoryArgs) (*mcp.CallToolResult, any, error) {
	return d.history(ctx, req, args, false)
}

func (d *deps) toolStoryHistory(ctx context.Context, req *mcp.CallToolRequest, args HistoryArgs) (*mcp.CallToolResult, any, error) {
	return d.history(ctx, req, args, true)
}

func (d *deps) toolReportingStatus(ctx context.Context, req *mcp.CallToolRequest, args PageArgs) (*mcp.CallToolResult, any, error) {
	tenant, err := tenantID(req)
	if err != nil {
		return nil, nil, err
	}
	status, err := d.svc.ReportingStatus(ctx, tenant, args.PageID)
	if err != nil {
		return nil, nil, d.toolError("reporting_status", err)
	}
	return jsonResult(status)
}

func (d *deps) toolIGProfile(ctx context.Context, req *mcp.CallToolRequest, args PageArgs) (*mcp.CallToolResult, any, error) {
	tenant, err := tenantID(req)
	if err != nil {
		return nil, nil, err
	}
	profile, err := d.svc.IGAccountProfile(ctx, tenant, args.PageID)
	if err != nil {
		return nil, nil, d.toolError("ig_account_profile", err)
	}
	return jsonResult(profile)
}
