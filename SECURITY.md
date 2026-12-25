# Security and resource limits

Knock accepts hostile protocol traffic to capture security proofs. Captured HTTP bodies, DNS packets, email messages, and credentials are untrusted data. They remain available as bounded raw captures; the dashboard renders them as escaped text rather than executable HTML. Control characters and Unicode direction controls appear as visible escape sequences in payload details. Copying captured input preserves its original decoded text.

## Review findings and fixes

| Finding | Protection |
| --- | --- |
| HTTP/2 pseudo headers in malformed trailers indexed absent request fields and could panic in a reader goroutine. | Trailer repair records and omits pseudo headers. TLS reader workers and DNS handlers recover and log unexpected panics. |
| HTTP/2 continuations and abandoned stream bookkeeping could grow without bounds. | Frames are limited to 16 KiB, compressed header blocks to 256 KiB and 64 continuations, and tracked streams to 128. Reset streams release their bookkeeping. |
| Client headers could impersonate internal HTTP/2 capture metadata. | Reserved headers are rewritten, and capture metadata is trusted only in the internal HTTP/2 connection context. |
| Accepted TCP connections and TLS handshake workers could exhaust memory and file descriptors. | Shared TCP admission limits apply before TLS or protocol workers start. Pending TLS handshakes are tracked and closed on shutdown. |
| SMTP close/shutdown raced with worker registration, STARTTLS transport replacement, and asynchronous BDAT cleanup. | Registration and shutdown share a lock. Shutdown closes an immutable transport. Aborted BDAT workers finish before session reset or logout. |
| Plain SMTP AUTH could redirect a capture away from its EHLO tenant by using another tenant's username. | TLS SNI and EHLO identify the receiving tenant. A username may narrow an apex to its child zone, but cannot redirect to an unrelated tenant. SMTP remains a capture-only blackhole with no outbound delivery. |
| Capture traffic could occupy every PostgreSQL connection, while some API queries lacked propagated deadlines. | The connection pool leaves room for dashboard API requests and a health check even at the capture ceiling. API concurrency and query deadlines are bounded, with PostgreSQL timeouts as an additional safeguard. |
| Rule/template JSON and rule computations could cause large allocations. | JSON limits, AST and iteration budgets, bounded string concatenation, and removal of allocation-amplifying functions constrain these paths. |
| Invalid UTF-8 or NUL in captured response text caused PostgreSQL write failures. | Text columns receive valid UTF-8 with escaped NUL; original request byte fields stay base64 encoded. |
| Dashboard cookies and origin checks needed stronger isolation from hostile sibling domains. | HTTPS sessions use a Secure, HttpOnly, host-prefixed cookie. Mutation checks validate scheme and host and reject sibling browser requests. Dashboard CSP blocks scripts from other origins, framing, object content, and base URL changes. The dashboard hostname cannot be claimed as a user zone. |

## Capacity and overload

| Resource | Limit |
| --- | --- |
| Public HTTP and HTTPS TCP connections, combined | Adaptive, ceiling up to 2048 |
| Concurrent public site file requests | Adaptive, ceiling up to 256 |
| Dashboard TCP connections | Adaptive, ceiling up to 512 |
| SMTP TCP connections across all four ports | Adaptive, ceiling up to 1024 |
| DNS TCP connections | Adaptive, ceiling up to 1024 |
| Valid and malformed DNS UDP handlers, combined | Adaptive, ceiling up to 1024 |
| Concurrent capture storage operations | Adaptive from 1 up to a CPU-based ceiling of 8–32 by default, configurable up to 64 |
| Concurrent dashboard API requests | Adaptive, ceiling up to 32 |
| Pending / in-flight rule webhook alerts | 64 / 1 |
| PostgreSQL open / idle connections | Capture and dashboard API ceilings plus 2 / one quarter of the combined ceilings rounded down, with a minimum of 4 idle |
| PostgreSQL connection / statement / lock wait | 5 s / 5 s / 2 s |
| Idle PostgreSQL transaction | 10 s |
| General JSON / rule and template JSON | 64 KiB / 2 MiB |
| HTTP request body / SMTP message capture | 64 KiB each |
| Captured HTTP response body / stored response text | 64 KiB / 128 KiB |
| Profile photo | 2 MiB, 4 megapixels, 4096 pixels per dimension |

Knock sizes ceilings for the installation at startup and adjusts active admission limits on demand. A lower active limit leaves existing connections and work in flight to finish. Excess TCP connections are closed immediately. Excess DNS datagrams are dropped before worker creation. Busy dashboard requests return HTTP 503. When capture storage is saturated, listeners keep their normal default responses and skip excess database operations; a successful callback response does not guarantee persistence. Recording the response can also be skipped under load. Storage overload warnings are limited to one per second and include the cumulative skipped operation count. These bounds protect process resources and dashboard availability; they do not guarantee delivery during a sustained flood or prevent network bandwidth or disk exhaustion.

Rules allow at most 8192 source bytes and 512 AST nodes. Each evaluation uses a fresh VM with an allocation accounting budget of 32768 units, at most 4096 predicate iterations across nested predicates, and at most four nesting levels. String concatenation results are capped at 128 KiB; concatenation and string-producing helpers share a cumulative 4 MiB output budget. Untyped dynamic addition is rejected. `repeat`, `replace`, `join`, `reduce`, `toJSON`, `string`, `concat`, and `flatten` are unavailable because they can allocate output before the VM's accounting can stop them. `/api/rules/schema` and autocomplete expose the supported functions. Rule errors are logged and normal listener replies remain available.

Rule webhook alerts use one worker with a five-second request timeout and at least one second between attempts. Only the server operator configures the Slack or Discord HTTPS destination and selects the rule IDs. Delivery skips redirects. Request and response captures, credentials, remote addresses, and webhook URLs stay out of the alert messages. Delivery errors omit URLs and response bodies.

## Deployment

The server has one Administrator, created during initial setup; a PostgreSQL unique index prevents multiple administrators, including during concurrent startup. Administrator status cannot be assigned, revoked, or transferred through the dashboard or API, and the Administrator account cannot be deleted through either. Only the Administrator can grant or revoke other users' server-wide Create zones and Manage rule templates permissions. Manage rule templates authorizes changes to the shared catalog for everyone, grants no zone access, and does not bypass the Rule manager requirement for importing into a zone. New and existing users receive this permission only when it is granted; the Administrator always has template management access. Users cannot change their own server permissions or update/remove their own zone memberships, including via membership upserts. The API enforces these protections independently of dashboard controls. Profile updates remain available.

Use a dashboard hostname on a separate registrable domain from callback hosts. Cookies do not isolate ports, and callback rules intentionally serve user-controlled content. Restrict dashboard access at the network boundary as appropriate. Keep PostgreSQL private, protect database backups and certificate keys, and keep environment files out of logs and source control. Captured payloads can contain real credentials and other sensitive information; zone membership grants access to them.

Treat each `sites/<domain>/` folder as a public document root. Give write access only to trusted operators. Knock serves regular files, rejects dot-prefixed URL components, disables directory listings, and confines file lookup to the site's directory.

A separate dashboard domain delegated to Knock can use automatic TLS while staying outside `KNOCK_DOMAINS`. Its DNS authority serves only the dashboard address, nameserver/authority records, and ACME challenges; other subdomains return NXDOMAIN. It is not registered in the payload domain registry or database, and its DNS queries bypass capture storage and rule evaluation. Keep it outside the payload apex list and domains added through the API to preserve this isolation.

The Administrator can configure per-zone interaction retention by age and count. Retention runs in the background with one database connection and deletes up to 1,000 interactions per zone per pass. Starred interactions are exempt from automatic retention and count toward the limit; the limit can be exceeded if stars alone exceed it. Review capture storage usage, especially when retention is disabled, interactions are starred, or traffic exceeds the cleanup rate. SMTP never forwards or queues mail.

The Administrator and Zone managers can star interactions in their zones and manually delete up to 100 selected interactions per request. The API authorizes the requested zone and scopes deletion to its interaction IDs.

## Verification

Run `go vet ./...` from a GitHub checkout. In a checkout with the local test files, run `npm --prefix ui test` for the frontend unit tests and `go test -race ./...` to exercise malformed HTTP/2 trailers, capture metadata injection, admission limits, TLS shutdown, aborted SMTP BDAT transfers, concurrent SMTP shutdown, credential tenant routing, rule computation limits, and PostgreSQL timeout configuration. Rebuild tracked frontend assets with `npm --prefix ui run build` after UI changes. Actual PostgreSQL failure and saturation behavior additionally requires a disposable local database; public DNS and ACME checks require a fresh VPS and its delegated domain.

The database pool design follows [Go's connection management guidance](https://go.dev/doc/database/manage-connections). Rule AST instrumentation uses the installed Expr library's [AST patching API](https://expr-lang.org/docs/patch).

In a checkout with the local browser test scripts and Chromium installed, `python3 scripts/test-ui-security.py` tests the built dashboard against a local fixture server using the production CSP. It checks hostile request and response HTML, visible control escapes, absence of executable payload elements, and saved dark-theme restoration. It also checks read-only payload boxes, visible borders, keyboard cursor movement, selection scoped to each box, and scrolling for large payloads in both themes and the side panel and dialog. It uses a temporary browser profile and never connects to a deployment.

The local `python3 scripts/test-ui-access.py` test checks the built dashboard's role-based navigation, the separate Create zones and Manage rule templates permissions, shared template creation/editing/deletion, member controls, and saved role assignments against local fixtures. In a checkout with the local Go test files, set `KNOCK_TEST_DATABASE_URL` privately to a disposable PostgreSQL database and run `go test ./internal/http -run TestAccessIntegration -v` to verify sessions, role constraints, tenant isolation, and administrator-only API operations on a fresh schema.

The review's `govulncheck` scan found no affected imported packages or reachable code paths. Its only module-level advisory was [GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932), concerning the unused `golang.org/x/crypto/openpgp` packages; this advisory has no fixed version. Knock does not import those packages.
