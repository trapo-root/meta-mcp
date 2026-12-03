-- History is owned by a tenant, and survives ReplacePages. Reads additionally
-- require current Page access. Deleting a tenant deletes its reporting data.
CREATE TABLE reporting_snapshots (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  page_id TEXT NOT NULL,
  object_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  report_date TEXT NOT NULL,
  period_start TEXT NOT NULL,
  period_end TEXT NOT NULL,
  captured_at INTEGER NOT NULL,
  slot INTEGER NOT NULL,
  source TEXT NOT NULL,
  status TEXT NOT NULL,
  payload TEXT NOT NULL CHECK(json_valid(payload)),
  UNIQUE(tenant_id, page_id, object_id, kind, period_start, period_end, slot, source)
);
CREATE INDEX reporting_history ON reporting_snapshots(tenant_id, page_id, report_date, id);
CREATE INDEX reporting_stories ON reporting_snapshots(kind, object_id, captured_at);

CREATE TABLE reporting_jobs (
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  page_id TEXT NOT NULL,
  job TEXT NOT NULL,
  last_attempt INTEGER NOT NULL,
  last_success INTEGER NOT NULL DEFAULT 0,
  next_attempt INTEGER NOT NULL,
  lease_until INTEGER NOT NULL,
  status TEXT NOT NULL,
  PRIMARY KEY(tenant_id, page_id, job)
);

-- A business token is attached only to an explicitly authorized tenant/Page.
-- Personal login refresh and Page resynchronization cannot overwrite it.
CREATE TABLE system_page_tokens (
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  page_id TEXT NOT NULL,
  token_enc BLOB NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY(tenant_id, page_id)
);

-- An explicit operator grant connects a person's Claude identity to company
-- data. Deleting that person removes their grant, not the company's history.
CREATE TABLE business_page_access (
  tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  owner_tenant_id TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  page_id TEXT NOT NULL,
  PRIMARY KEY(tenant_id,page_id)
);
