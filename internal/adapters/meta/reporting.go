package meta

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/domain"
)

var _ domain.ReportingGraph = (*Client)(nil)

func (c *Client) SystemBusiness(ctx context.Context, token, id string) (domain.MetaUser, error) {
	var business domain.MetaUser
	err := c.get(ctx, token, id, url.Values{"fields": {"id,name"}}, &business)
	if err != nil {
		return domain.MetaUser{}, err
	}
	if business.ID != id || business.Name == "" {
		return domain.MetaUser{}, fmt.Errorf("business identity could not be verified")
	}
	return business, nil
}

func (c *Client) IGProfile(ctx context.Context, token, id string) (domain.IGProfile, error) {
	var profile domain.IGProfile
	err := c.get(ctx, token, id, url.Values{"fields": {"id,username,followers_count"}}, &profile)
	return profile, err
}

// SystemPage obtains a Page token derived from a system-user token, without
// depending on the person's /me/accounts edge.
func (c *Client) SystemPage(ctx context.Context, token, id string) (domain.Page, error) {
	var result struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		AccessToken string `json:"access_token"`
		Instagram   struct {
			ID       string `json:"id"`
			Username string `json:"username"`
		} `json:"instagram_business_account"`
	}
	err := c.get(ctx, token, id, url.Values{
		"fields": {"id,name,access_token,instagram_business_account{id,username}"},
	}, &result)
	if err != nil {
		return domain.Page{}, err
	}
	if result.ID != id || result.AccessToken == "" {
		return domain.Page{}, fmt.Errorf("system user did not return the requested Page and its access token")
	}
	return domain.Page{PageID: id, Name: result.Name, PageToken: result.AccessToken,
		IGUserID: result.Instagram.ID, IGUsername: result.Instagram.Username}, nil
}

func (c *Client) ReportingPagePosts(ctx context.Context, token, id string, since time.Time, limit int) ([]domain.Post, bool, error) {
	// The collector reads each post's insights separately. Expanding them on
	// the listing duplicates work and can make Meta reject the whole page as
	// too large before any posts can be archived.
	params := unixParams(url.Values{
		"fields": {postFieldsPlain},
		"limit":  {strconv.Itoa(pageSize(limit))},
	}, since, time.Time{})
	items, err := c.collect(ctx, token, id+"/posts", params, limit+1)
	if err != nil {
		return nil, false, err
	}
	truncated := len(items) > limit
	if truncated {
		items = items[:limit]
	}
	posts := make([]domain.Post, 0, len(items))
	for _, raw := range items {
		var item postItem
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, false, err
		}
		posts = append(posts, domain.Post{
			PostID: item.ID, CreatedTime: item.CreatedTime, Message: item.Message,
			Permalink: item.PermalinkURL, Comments: item.Comments.Summary.TotalCount,
			Shares: item.Shares.Count,
		})
	}
	return posts, truncated, nil
}

func (c *Client) ReportingIGMedia(ctx context.Context, token, id string, since time.Time, limit int) ([]domain.Media, bool, error) {
	params := unixParams(url.Values{
		"fields": {igMediaFieldsPlain},
		"limit":  {strconv.Itoa(pageSize(limit))},
	}, since, time.Time{})
	items, err := c.collect(ctx, token, id+"/media", params, limit+1)
	if err != nil {
		return nil, false, err
	}
	truncated := len(items) > limit
	if truncated {
		items = items[:limit]
	}
	media := make([]domain.Media, 0, len(items))
	for _, raw := range items {
		var item mediaItem
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, false, err
		}
		media = append(media, domain.Media{
			MediaID: item.ID, Type: item.MediaType, ProductType: item.ProductType,
			Timestamp: item.Timestamp, Caption: item.Caption, Permalink: item.Permalink,
			LikeCount: item.LikeCount, CommentsCount: item.CommentsCount,
		})
	}
	return media, truncated, nil
}

// IG totals preserve unique counts over the actual requested range. The Page
// API returns a daily series, so the collector labels it as such.
func (c *Client) ReportingAccountInsights(ctx context.Context, token, id string, instagram bool, metrics []string, start, end time.Time) (domain.InsightSet, error) {
	if instagram {
		return c.IGAccountInsights(ctx, token, id, metrics, start, end)
	}
	return c.insightsWithFallback(ctx, token, id+"/insights",
		unixParams(url.Values{"period": {"day"}}, start, end), metrics)
}
