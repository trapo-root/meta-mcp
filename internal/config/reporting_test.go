package config

import (
	"strings"
	"testing"
)

func TestReadOnlyConfigurationRemovesPublishingScopes(t *testing.T) {
	setValid(t)
	t.Setenv("READ_ONLY", "true")
	t.Setenv("REPORTING_ENABLED", "true")
	t.Setenv("META_SCOPES", DefaultMetaScopes+",pages_manage_metadata")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ReportingEnabled || !cfg.ReadOnly || cfg.ReportingTimezone != "Asia/Kuala_Lumpur" {
		t.Fatal("reporting config was not applied")
	}
	for _, scope := range []string{"pages_manage_posts", "pages_manage_engagement", "instagram_content_publish", "instagram_manage_comments"} {
		if strings.Contains(cfg.MetaScopes, scope) {
			t.Fatal("publishing scope retained", scope)
		}
	}
	if !strings.Contains(cfg.MetaScopes, "pages_manage_metadata") {
		t.Fatal("webhook subscription scope stripped")
	}
	t.Setenv("REPORTING_CONTENT_LIMIT", "0")
	if _, err := Load(); err == nil {
		t.Fatal("invalid collection limit accepted")
	}
}
