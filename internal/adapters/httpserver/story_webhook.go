package httpserver

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/edouard-claude/meta-mcp/internal/domain"
)

// StoryWebhook accepts only Meta-signed notifications and selects owners from
// the stored Instagram/Page association, never from a supplied tenant ID.
func StoryWebhook(store domain.ReportingStore, secret, verifyToken string, location *time.Location) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if req.Method == http.MethodGet {
			if req.URL.Query().Get("hub.mode") != "subscribe" ||
				subtle.ConstantTimeCompare([]byte(req.URL.Query().Get("hub.verify_token")), []byte(verifyToken)) != 1 {
				http.Error(w, "verification failed", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			io.WriteString(w, req.URL.Query().Get("hub.challenge"))
			return
		}
		if req.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxBodyBytes))
		if err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		signature, err := hex.DecodeString(strings.TrimPrefix(req.Header.Get("X-Hub-Signature-256"), "sha256="))
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		if err != nil || !strings.HasPrefix(req.Header.Get("X-Hub-Signature-256"), "sha256=") || !hmac.Equal(signature, mac.Sum(nil)) {
			http.Error(w, "invalid signature", http.StatusForbidden)
			return
		}
		var payload struct {
			Object string `json:"object"`
			Entry  []struct {
				ID      string `json:"id"`
				Time    int64  `json:"time"`
				Changes []struct {
					Field string                     `json:"field"`
					Value map[string]json.RawMessage `json:"value"`
				} `json:"changes"`
			} `json:"entry"`
		}
		if json.Unmarshal(body, &payload) != nil || payload.Object != "instagram" {
			http.Error(w, "invalid notification", http.StatusBadRequest)
			return
		}
		pages, err := store.ReportingPages(req.Context())
		if err != nil {
			http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
			return
		}
		for _, entry := range payload.Entry {
			for _, change := range entry.Changes {
				if change.Field != "story_insights" {
					continue
				}
				var mediaID string
				rawID := change.Value["media_id"]
				if json.Unmarshal(rawID, &mediaID) != nil {
					mediaID = string(rawID)
				}
				if !validStoryID(mediaID) || entry.Time <= 0 {
					http.Error(w, "invalid Story identity", http.StatusBadRequest)
					return
				}
				insights := []domain.Insight{}
				for _, key := range []string{"views", "impressions", "reach", "taps_forward", "taps_back", "exits", "replies"} {
					value, exists := change.Value[key]
					if !exists {
						continue
					}
					var count int64
					if json.Unmarshal(value, &count) != nil || count < -1 {
						http.Error(w, "invalid metric", http.StatusBadRequest)
						return
					}
					insights = append(insights, domain.Insight{Metric: key, Period: "lifetime",
						Values: []domain.InsightValue{{Value: value}}})
				}
				known, err := store.KnownStories(req.Context(), mediaID)
				if err != nil {
					http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
					return
				}
				for _, page := range pages {
					if page.IGUserID != entry.ID {
						continue
					}
					eventTime := time.Unix(entry.Time, 0).UTC()
					record := domain.Snapshot{
						TenantID: page.TenantID, PageID: page.PageID, ObjectID: mediaID, Kind: "ig_story",
						ReportDate: eventTime.In(location).Format("2006-01-02"),
						CapturedAt: eventTime, Source: "webhook", Status: "partial",
					}
					dateBasis := "notification_date"
					for _, previous := range known {
						if previous.TenantID == page.TenantID && previous.PageID == page.PageID && previous.PeriodStart != "" {
							record.PeriodStart, record.PeriodEnd, record.ReportDate = previous.PeriodStart, previous.PeriodEnd, previous.ReportDate
							record.Status = "complete"
							dateBasis = "publication_date"
							break
						}
					}
					data := map[string]any{"insights": insights, "final_notification": true, "date_basis": dateBasis,
						"note": "Only webhook-delivered metrics. -1 means suppressed. Publication date is unknown if polling did not discover this Story."}
					if len(insights) == 0 {
						record.Status = "partial"
					}
					record.Payload, err = json.Marshal(data)
					if err != nil {
						http.Error(w, "encoding failed", http.StatusInternalServerError)
						return
					}
					if err := store.SaveSnapshot(req.Context(), record); err != nil {
						http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
						return
					}
				}
			}
		}
		w.WriteHeader(http.StatusOK)
	})
}

func validStoryID(id string) bool {
	if len(id) == 0 || len(id) > 30 {
		return false
	}
	for _, char := range id {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}
