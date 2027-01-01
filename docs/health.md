# Health endpoint

Unauthenticated `GET /healthz` checks local database access with a one-second
deadline. Success returns `200` and `{"status":"ok"}`. A failure returns
`503` and `{"status":"unavailable"}`. Both responses use
`Cache-Control: no-store`.

The probe reads at most one site identifier. An empty table is healthy.
The response is independent of email delivery.
Successful probes do not produce request events. Failed probes produce an
error event and retain the request event.

Docker probes keep failure output. They use a one-second startup interval,
a 30-second steady interval, and a 30-second startup period.
The website publishes `web/healthz`. Local web servers add the no-store header.
GitHub Pages uses its production cache policy for the static health resource.
The operator approved this exception on 2026-09-04. API and local health
responses still require `Cache-Control: no-store`.
Use the API probe to check database access. A cached Pages response only confirms that the static file is available.

## Storage alerts

When a health read, site lookup, team membership lookup, traffic read or visit save fails, LoopAware logs
`storage_operation_failed` and queues a Pingwin email to each configured administrator.
The email identifies the operation. Traffic read alerts include the route template.
The API keeps notification state in memory, so delivery works during a database outage.
Restarting the API clears this state.

A repeated failure retries recipients whose delivery failed. Each successful delivery suppresses
further messages to that address until the operation succeeds. A successful read of another
traffic route leaves the incident active. Missing sites, denied access and canceled requests
do not trigger email. Check `storage_alert_delivery_failed` for delivery failures and
`storage_alert_missing_admins` when no recipients are available.

After an alert, check the API probe, the affected report and the next successful save.
A healthy probe confirms read access. A successful collector request confirms a write
when the request qualifies for collection.
