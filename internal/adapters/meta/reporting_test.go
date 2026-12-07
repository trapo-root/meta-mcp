package meta

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestFollowerMovementsPreserveBreakdowns(t *testing.T) {
	g := newFakeGraph(t)
	g.handle("GET /ig-1/insights", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("breakdown") != "follow_type" || req.URL.Query().Get("metric_type") != "total_value" {
			t.Error("follower movement breakdown was not requested")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":[{"name":"follows_and_unfollows","period":"day","total_value":{"value":14,"breakdowns":[{"dimension_keys":["follow_type"],"results":[{"dimension_values":["FOLLOW"],"value":10},{"dimension_values":["UNFOLLOW"],"value":4}]}]}}]}`))
	})
	set, err := g.newTestClient().IGAccountInsights(t.Context(), "token", "ig-1", []string{"follows_and_unfollows"}, testSince, testUntil)
	if err != nil || len(set.Insights) != 1 || !strings.Contains(string(set.Insights[0].Breakdowns), "UNFOLLOW") {
		t.Fatal("movement breakdown was lost", set, err)
	}
}

func TestOptionalPostCountsDistinguishNullFromZero(t *testing.T) {
	for _, body := range []string{`{}`, `{"total_value":{"value":null}}`} {
		var item insightItem
		if err := json.Unmarshal([]byte(body), &item); err != nil {
			t.Fatal(err)
		}
		if optionalMetricValue(item) != nil {
			t.Fatal("missing counter reported as zero")
		}
	}
	var zero insightItem
	if err := json.Unmarshal([]byte(`{"total_value":{"value":0}}`), &zero); err != nil {
		t.Fatal(err)
	}
	if value := optionalMetricValue(zero); value == nil || *value != 0 {
		t.Fatal("real zero was lost")
	}
}

func TestPostInsightsReadsNewViewsAndSeparateCounts(t *testing.T) {
	g := newFakeGraph(t)
	g.handle("GET /post-1/insights", func(w http.ResponseWriter, req *http.Request) {
		if strings.Contains(req.URL.Query().Get("metric"), "comments") || strings.Contains(req.URL.Query().Get("metric"), "shares") {
			t.Error("post count fields sent as insights metrics")
		}
		w.Write([]byte(`{"data":[{"name":"post_media_view","period":"lifetime","values":[{"value":100}]},{"name":"post_total_media_view_unique","period":"lifetime","values":[{"value":80}]}]}`))
	})
	g.handle("GET /post-1", func(w http.ResponseWriter, req *http.Request) {
		w.Write([]byte(`{"comments":{"summary":{"total_count":7}},"shares":{"count":3}}`))
	})
	set, err := g.newTestClient().PostInsights(t.Context(), "token", "post-1", []string{"post_media_view", "post_total_media_view_unique", "comments", "shares"})
	if err != nil || len(set.Insights) != 4 || len(set.Rejected) != 0 {
		t.Fatal("new post metrics failed", set, err)
	}
}

func TestPostSharesOmittedNullAndZero(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		missing bool
	}{
		{"omitted", `{}`, true},
		{"null", `{"shares":{"count":null}}`, true},
		{"zero", `{"shares":{"count":0}}`, false},
		{"positive", `{"shares":{"count":3}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newFakeGraph(t)
			g.handle("GET /post-1", func(w http.ResponseWriter, req *http.Request) {
				if !strings.Contains(req.URL.Query().Get("fields"), "shares") {
					t.Error("post shares field not requested")
				}
				w.Write([]byte(tc.body))
			})
			set, err := g.newTestClient().PostInsights(t.Context(), "token", "post-1", []string{"shares"})
			if err != nil || len(set.Rejected) != 0 {
				t.Fatal("successful field response marked rejected", set, err)
			}
			if tc.missing {
				if len(set.Missing) != 1 || set.Missing[0] != "shares" || len(set.Insights) != 0 {
					t.Fatal("unavailable shares count not preserved", set)
				}
			} else {
				if len(set.Missing) != 0 || len(set.Insights) != 1 || len(set.Insights[0].Values) != 1 {
					t.Fatal("explicit shares count lost", set)
				}
				want := "0"
				if tc.name == "positive" {
					want = "3"
				}
				if string(set.Insights[0].Values[0].Value) != want {
					t.Fatal("explicit shares count changed", set)
				}
			}
		})
	}
}

func TestReportingPostListingAvoidsExpandedInsightsAndDetectsTruncation(t *testing.T) {
	g := newFakeGraph(t)
	g.handle("GET /page-1/posts", func(w http.ResponseWriter, req *http.Request) {
		if strings.Contains(req.URL.Query().Get("fields"), "insights") {
			http.Error(w, `{"error":{"code":1,"message":"Please reduce the amount of data"}}`, http.StatusInternalServerError)
			return
		}
		if req.URL.Query().Get("since") == "" {
			t.Error("reporting window omitted")
		}
		w.Write([]byte(`{"data":[{"id":"post-1","message":"first","shares":{"count":0}},{"id":"post-2"}]}`))
	})
	posts, truncated, err := g.newTestClient().ReportingPagePosts(t.Context(), "token", "page-1", testSince, 1)
	if err != nil || !truncated || len(posts) != 1 || posts[0].PostID != "post-1" || posts[0].Shares == nil || *posts[0].Shares != 0 {
		t.Fatal("plain reporting listing or coverage detection failed", posts, truncated, err)
	}
}
