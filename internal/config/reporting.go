package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

const ReadOnlyScopes = "pages_show_list,pages_read_engagement,pages_read_user_content,read_insights,instagram_basic,instagram_manage_insights,business_management"

func (c *Config) loadReporting() error {
	var err error
	if c.ReadOnly, err = boolEnv("READ_ONLY", false); err != nil {
		return err
	}
	if c.ReportingEnabled, err = boolEnv("REPORTING_ENABLED", false); err != nil {
		return err
	}
	c.ReportingTimezone = env("REPORTING_TIMEZONE", "Asia/Kuala_Lumpur")
	if _, err = time.LoadLocation(c.ReportingTimezone); err != nil {
		return fmt.Errorf("invalid REPORTING_TIMEZONE")
	}
	if c.ReportingBackfillDays, err = boundedInt("REPORTING_BACKFILL_DAYS", 3, 1, 89); err != nil {
		return err
	}
	if c.ReportingContentDays, err = boundedInt("REPORTING_CONTENT_DAYS", 90, 1, 730); err != nil {
		return err
	}
	if c.ReportingContentLimit, err = boundedInt("REPORTING_CONTENT_LIMIT", 500, 1, 1000); err != nil {
		return err
	}
	c.StoryWebhookVerifyToken = os.Getenv("STORY_WEBHOOK_VERIFY_TOKEN")
	if c.StoryWebhookVerifyToken != "" && len(c.StoryWebhookVerifyToken) < 32 {
		return fmt.Errorf("STORY_WEBHOOK_VERIFY_TOKEN must contain at least 32 characters")
	}
	if c.ReadOnly && os.Getenv(EnvMetaScopes) == "" {
		c.MetaScopes = ReadOnlyScopes
	}
	if c.ReadOnly {
		var scopes []string
		for _, scope := range c.ScopeList() {
			switch scope {
			case "pages_manage_posts", "pages_manage_engagement", "instagram_content_publish", "instagram_manage_comments":
				continue
			}
			scopes = append(scopes, scope)
		}
		c.MetaScopes = strings.Join(scopes, ",")
	}
	return nil
}

func boolEnv(name string, fallback bool) (bool, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", name)
	}
	return value, nil
}

func boundedInt(name string, fallback, min, max int) (int, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("%s must be between %d and %d", name, min, max)
	}
	return n, nil
}
