This reporting extension is based on upstream commit
`629394fa12511fef56ede58bbf406c203c142f9a`. It retains the prefix-aware login
redirect required by `https://apps.trapo.com/organic-social-media`.

Enable the reporting deployment with these additional environment settings.
Keep the existing Meta app credentials, encryption key, JWT signing key,
PUBLIC_URL and SQLite volume.

```dotenv
READ_ONLY=true
REPORTING_ENABLED=true
REPORTING_TIMEZONE=Asia/Kuala_Lumpur
REPORTING_BACKFILL_DAYS=3
REPORTING_CONTENT_DAYS=90
REPORTING_CONTENT_LIMIT=500
```

Existing callers retain the original default behavior when these settings
are absent. READ_ONLY removes publishing and moderation tools and filters their
permissions out of the requested Meta scopes, including explicitly configured
legacy scope lists. It uses the reporting scope list when META_SCOPES is absent.
Existing Meta grants are not automatically revoked.

Collection starts when the process starts and checks due work every 15 minutes.
Successful daily jobs next run after 03:00 in the configured timezone. The
previous three account days are refreshed to capture delayed updates. A larger
REPORTING_BACKFILL_DAYS value, up to 89, requests a longer account backfill.
Only history still available from Meta can be recovered. Dates missed during
outages and failed dates are retried within that bounded window.

Posts and media created within REPORTING_CONTENT_DAYS are revisited daily,
up to REPORTING_CONTENT_LIMIT objects per platform and Page. The limit is
validated between 1 and 1000. Truncation and request failures leave a partial
collection job. Increase the cap or reduce the window after reviewing coverage.
Content older than the configured window is not revisited by this collector.
Historical post observations before collection began cannot be reconstructed
from a current lifetime counter.

The database migration adds reporting_snapshots, reporting_jobs, explicit
business_page_access grants and encrypted system_page_tokens. Existing tables and encrypted credentials are retained.
Snapshots are scoped by tenant and Page. Historical reads require current Page
access or an explicit company Page grant. A personal tenant deletion removes
that person's grants and personal history. Company-owned history and credentials
remain under the business principal until an authorized business administrator
removes them.

Duplicate collection slots update the observation instead of adding duplicates.
Failed requests do not overwrite an earlier complete observation. SQLite leases
prevent overlapping job claims, and expired leases recover after interruption.
Collection status describes execution success. Each snapshot separately reports
missing metrics, unsupported metrics and partial data.

Use these read tools in Claude.

- reporting_history accepts page_id, since, until, optional kind/object_id,
  after_id and limit. Dates are inclusive YYYY-MM-DD, with at most 366 days per
  query. Follow next_after_id until absent. Default page size is 100, maximum 500.
- ig_story_history uses the same date arguments and returns the latest stored
  observation per Story.
- reporting_status shows scheduling, failures, content limits and business-token
  diagnostics for a Page.
- ig_account_profile reads the current followers_count account field.

History kinds are page_account, ig_account, ig_account_month, page_post,
ig_media, ig_followers and ig_story. The monthly reporting prompt uses stored
history when READ_ONLY is enabled.

Account periods include explicit start/end instants and preserve Meta's metric
end_time values. A date labels the requested reporting interval, not a guarantee
that every source metric uses the same timezone boundary. Daily unique reach
cannot be summed to obtain monthly unique reach. The collector also attempts
the previous complete month's Instagram aggregate. If Meta rejects a month
range or metric, the record is marked partial. Facebook Page responses remain
daily series, including when requesting a range. This extension does not invent
exact monthly unique reach from those series.

Post and media metrics are lifetime observations at captured_at. Comparable
boundary observations can support changes in additive counters such as views.
Subtracting cumulative unique reach does not give the unique audience active
within the month. Facebook reach is explicitly the post_total_media_view_unique
API metric and may differ from the Business Suite label. Views include whichever
organic and paid distribution Meta returns. An organic-only paid breakdown
needs separate supported metric configuration and validation.

Facebook comments and shares are read from the post fields, not requested as
insight metrics. If Meta returns a successful response without shares.count,
the read result lists shares in missing, not rejected. Stored snapshots retain
missing_metrics and partial status. An explicit count of zero remains zero.
Older stored snapshots keep the labels captured by the previous version; this
change does not rewrite historical observations.

followers_count snapshots support observed net growth. follows_and_unfollows
preserves Meta's movement breakdown where available. Missing and suppressed
values remain distinguishable from zero. A follower total unavailable before
the first observation cannot be recreated retrospectively.

Stories are collected by an independent hourly job so daily backfills do not
block them. Polling snapshots are intermediate observations. For final Meta
notifications, add a random secret of at least 32 characters as
STORY_WEBHOOK_VERIFY_TOKEN and configure the Instagram story_insights webhook
at the following URL.

```text
https://apps.trapo.com/organic-social-media/meta/story-insights
```

The endpoint supports Meta's verification challenge and validates each POST's
X-Hub-Signature-256 using META_APP_SECRET. Subscribe the appropriate Page and
Instagram account in Meta. Story subscriptions require instagram_manage_insights,
pages_manage_metadata and the applicable Page read permissions. Meta may require
Advanced Access and business verification. Add pages_manage_metadata explicitly
to META_SCOPES for the setup flow if needed.

Webhook records retain suppressed -1 counts. If polling discovered the Story,
history uses its publication date. Otherwise it retains the notification with
date_basis=notification_date and partial status, because the original publication
time is unknown. Replayed notifications are deduplicated. Final notification
metrics can differ from the polling metric set.

Business connection activation is an operator-only action. A Meta administrator
must provide a valid SYSTEM_USER token for this app with the relevant TRAPO Page
and Instagram assets assigned. The binder validates token type, app identity,
Page identity, Instagram identity and insight access before changing credentials.
It derives and encrypts the Page token, creates a stable business principal,
atomically migrates that Page's reporting archive and grants the selected existing
user access. Personal token refresh cannot overwrite that binding.

Put the following settings in a root-only temporary environment file on the
server. Obtain the internal tenant ID from an administrator's read-only database
inspection. Tenant IDs are not accepted as MCP tool parameters.

```dotenv
BIND_SYSTEM_PAGE=true
SYSTEM_TENANT_ID=<existing-tenant-id>
SYSTEM_BUSINESS_ID=<meta-business-portfolio-id>
SYSTEM_PAGE_ID=<authorized-facebook-page-id>
SYSTEM_USER_ACCESS_TOKEN=<system-user-token>
```

Run the new image once with the existing protected environment files and data
volume, plus that binding file. The process binds the connection and exits before
starting HTTP or the token refresh worker. No listening port is required.

```bash
docker run --rm --read-only --cap-drop ALL --security-opt no-new-privileges \
  --tmpfs /tmp:rw,noexec,nosuid,size=32m,mode=1777 \
  --env-file /etc/organic-social-media/server.env \
  --env-file /etc/organic-social-media/runtime.env \
  --env-file /etc/organic-social-media/system-binding.env \
  --mount type=volume,source=organic-social-media-data,target=/data \
  organic-social-media:reporting
```

Stop the collector service before binding. The command must run only after a
verified database/configuration backup and after confirming the actual live
volume name. Restart the service after the transaction completes. It changes the selected Page's
Graph credential and reporting ownership. Existing Claude identities remain
individual. Repeat the binding for each additional already authorized user/Page
to grant access to that business archive. Access is never automatically granted
to everyone who can discover the Page ID. Collection runs once per company Page
and continues if an employee's personal connection is deleted. The business
principal is excluded from personal-token renewal. Expiring system credentials
still need rotation. Validate business_owned, system_connection and token health
with reporting_status and an actual read. Expiry-free credentials remain subject
to Meta's account and permission policies.

For WJ Tan's existing Trapo Malaysia connection, repeat the operator binding
with WJ's internal tenant ID after confirming his existing access to Page
727651770703941. Reuse the protected system-user credentials; a new Meta token
or Claude connector is not needed. Inspect and validate a database copy first,
then stop the live collector and take a fresh verified backup before binding.
The writable /tmp mount above is required when SQLite moves a larger archive
inside the read-only container. It is temporary and limited to this command.

Pass the selected tenant explicitly after the environment files so a saved
SYSTEM_TENANT_ID for another user cannot select the wrong connection:

```bash
docker run --rm --read-only --cap-drop ALL --security-opt no-new-privileges \
  --tmpfs /tmp:rw,noexec,nosuid,size=32m,mode=1777 \
  --env-file /etc/organic-social-media/server.env \
  --env-file /etc/organic-social-media/runtime.env \
  --env-file /etc/organic-social-media/system-binding.env \
  --env BIND_SYSTEM_PAGE=true \
  --env SYSTEM_TENANT_ID=<verified-wj-tenant-id> \
  --mount type=volume,source=organic-social-media-data,target=/data \
  <verified-running-image>
```

Substitute both angle-bracket placeholders before running the command. After
restarting the collector, verify through WJ's authenticated connection that
reporting_status returns business_owned=true, system_connection=true and
system_token_valid=true. Check his history and a live Instagram read, then
confirm Syahmi's access and the single business-owned collector still work.
The local code change alone does not migrate a production user's connection.

Before rollout, record the running image ID and container options. Back up the
SQLite database using SQLite's online backup API, together with protected
environment files and the encryption/signing keys. Validate integrity and
checksums. Build the new image from this source with the existing Dockerfile,
then recreate only this service with the same loopback binding, persistent
volume, restart policy and the reporting settings above. Existing nginx
prefix routing covers the webhook.

Validate public health, OAuth discovery, an existing authenticated Claude read,
history pagination and collection coverage. Compare representative metrics with
Meta Business Suite using matching definitions and cutoff times. Observe a live
Story through expiry and confirm its signed final notification if enabled.
If rollout fails, stop the new container and restore the recorded previous
image/options. The migration is additive, so do not delete the volume to roll
back. Restore the validated database backup only when required and after
accounting for any observations collected since that backup.

This extension supplies collection and reporting data. Scheduling delivery of
a finished monthly report still requires an agreed report template, destination
and scheduler.
