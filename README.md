# gocommon
Shared Go library for HTTP, gRPC, and worker processes.
`context.Context` is the in-process source of truth. HTTP headers and gRPC metadata are only used at process boundaries.
```bash
go get github.com/huponx/gocommon@latest
```
Requires Go 1.26+.
## Packages
| Package | Role |
|---|---|
| [`requestctx`](#requestctx) | Identity on context; header/metadata mapping |
| [`logging`](#logging) | Zap; `FromCtx` adds request fields |
| [`config`](#config) | Env load + reusable blocks (`Server`, `Log`, `Postgres`, `Redis`, `GRPCClient`, `Metrics`) |
| [`pagination`](#pagination) | Token pagination: page size rules and the opaque page token (`Size`, `Encode`, `Decode`) |
| [`grpcserver`](#grpcserver) | Server + interceptors, gRPC health, graceful stop |
| [`grpcclient`](#grpcclient) | Dial + interceptors (ctx → metadata, unary timeout, logging) |
| [`tlsconfig`](#tls-for-in-cluster-grpc-tlsconfig) | TLS from files for gRPC and HTTP: a reloading server certificate, a private CA for clients |
| [`httpx`](#httpx) | Gin middleware: logger, request context, access log |
| [`healthz`](#healthz) | Gin `/healthz` + `/readyz` |
| [`worker`](#worker) | Signals, in-flight drain, optional stdlib probes |
| [`apperror`](#apperror) | Typed errors → gRPC `status` + HTTP JSON |
| [`netsafe`](#netsafe) | HTTP client that reaches public addresses only, `Scrub` (URL out of an error), `SafeLink` |
| [`metrics`](#metrics) | Prometheus registry and `/metrics` server for a service without HTTP |
| [`notifyclient`](#notifyclient) | Send an event to courier (`Notify`) without building the request by hand |
| [`realtime`](#realtime) | Redis pub/sub `Bus` (JSON per topic) and `Relay`, the loop of a server stream (events + heartbeat) |
| [`jwtx`, `authn`, `authz`, `tokenexchange`, `oidcclient`](#jwt-rbac-and-token-exchange) | JWT, RBAC, token exchange, OIDC client |
## `requestctx`
```go
type Values struct {
	CorrelationID, UserID, TenantID, AgencyID string
	RequestID, TraceID, SpanID                string
}
```
| Boundary | API |
|---|---|
| In-process | `WithValues`, `From`, `SetUserID`, `EnsureIDs` |
| HTTP in | `FromHTTP` — reads `Correlation-ID`, `Request-ID`, `Tenant-ID`, `Agency-ID`, `Trace-ID`, `Span-ID`. **Does not read user id.** Resolve auth, then `SetUserID`. |
| HTTP out | `ToHTTPHeaders` |
| gRPC in | `HydrateIncoming` / `FromMD` (`correlation-id`, `user-id`, …) |
| gRPC out | `AppendOutgoing` — copies `Values` onto outgoing metadata without overwriting keys already set |
`EnsureIDs` generates `correlation_id` and `request_id` when missing.
## `logging`
```go
log, err := logging.New(logging.Config{
	Level:    "info",   // zap level
	Encoding: "console", // or "json"
	Service:  "http-server",
	Env:      "dev",
})
defer logging.Sync(log)
ctx = logging.WithCtx(ctx, log)
logging.FromCtx(ctx).Info("ok") // adds correlation_id, user_id, request_id, tenant_id when present
```
## `config`
Embed blocks on your service config and load from env:
```go
type Config struct {
	Server config.Server
	Log    config.Log
	GRPC   config.GRPCClient
}
cfg := config.MustLoad[Config]()
```
`config.Lines(items)` and `config.Fields(items)` flatten a list read with `envSeparator:","`, so a deployment can write one entry per line (a YAML block scalar `|-`) as well as the comma form. `Lines` splits on commas and new lines and keeps spaces inside an entry (`Admin Portal=https://...`); `Fields` also splits on spaces (URLs, origins).

| Block | Env (defaults) |
|---|---|
| `Server` | `HOST` (`0.0.0.0`), `PORT` (`8080`), `SHUTDOWN_TIMEOUT` (`15s`) — `Addr()` |
| `Log` | `LOG_LEVEL` (`info`), `LOG_ENCODING` (`console`), `SERVICE_NAME` (`app`), `ENV` (`dev`, a service decides what the value means; courier treats only `local` as "auth optional") |
| `Postgres` | `POSTGRES_HOST/PORT/USER/PASSWORD/DB/SSLMODE` — `URL()` |
| `Redis` | `REDIS_HOST/PORT/PASSWORD/DB` — `URL()` |
| `GRPCClient` | `GRPC_TARGET` (`localhost:9090`), `GRPC_TIMEOUT` (`5s`), `GRPC_INSECURE` (`true`) |
| `HTTPS` | `HTTPS_ADDR` (empty: off) — second, TLS listener for calls between services; see [TLS](#tls-for-in-cluster-grpc-tlsconfig) |
| `GRPCTLS` | `GRPC_TLS_CERT_FILE`, `GRPC_TLS_KEY_FILE` (server), `GRPC_TLS_CA_FILE`, `GRPC_TLS_SERVER_NAME` (client); all empty by default — see [TLS](#tls-for-in-cluster-grpc-tlsconfig) |
## `workspaceclient`, `identityclient` (data of other services)

A service that keeps only workspace or user ids reads the people and workspaces behind them through these, never through SQL:

- `workspaceclient.Directory` (`NewDirectoryClient`, `FakeDirectory`): `Info`, `Members`, `IsMember`, `BatchGet` (service token, role `workspace_directory_reader`; member lists are cached for a few seconds). Pass the member ids to SQL as `$n::uuid[]`.
- `identityclient.Directory` (`New`, `Fake`): `Users(ids)` in batches of 200 with a short cache (role `user_directory`); `identityclient.Purger` (`NewPurgeClient`, `FakePurger`): the purge loop of deleted accounts (role `identity_user_purger`).
- `workspaceclient.Sweeper`: the orphan sweep of a service that keeps rows per workspace (`List` its workspace ids, `Remove` the data of the ones the workspace service does not know). Guarded: it removes only after a batch lookup and an uncached NOT_FOUND, stops on any other error, refuses a page of ten or more ids that nobody knows, and removes at most `MaxRemovals` (20) per run.
- `financeclient`, `billingclient`, `integrationclient` `Resetter`: `ResetWorkspaceData` and `DeleteWorkspaceData` (delete a workspace without a cascade).
- `tasks/schema.sql` and `auditclient/schema.sql` are the DDL of `async_tasks` and `audit_outbox`, which belong to gocommon: a service copies the one it uses into its own migrations (embedded as `Schema`; a test compares them with the migrations in `db-migration`).

## `httpx`
Gin middleware. Typical order:
```go
r.Use(gin.Recovery())
r.Use(httpx.Logger(log))
r.Use(httpx.RequestContext())
// app auth → requestctx.SetUserID
r.Use(httpx.AccessLog())
```
## `pagination`
Token (keyset) pagination of List calls, shared by the services:
```go
size, err := pagination.Size(req.GetPageSize())          // 0 → 50, above 200 → 200, negative → InvalidArgument
after, err := pagination.Decode(req.GetPageToken(), 1)   // parts of the key of the last item; "" → the first page
items := store.List(ctx, after[0], size+1)                // fetch one more than a page
if len(items) > size {
	items = items[:size]
	resp.NextPageToken = pagination.Encode(items[size-1].Name)   // composite key: Encode(a, b), Decode(token, 2)
}
```
The token is opaque to the caller (base64url of the key parts). A malformed token or one with another number of parts is an `InvalidArgument` error. `SizeWith(n, def, max)` takes other limits.

## `grpcserver`
Interceptors (unary + stream): recovery → hydrate `requestctx` → optional auth hook → logging.
```go
srv := grpcserver.New(
	grpcserver.WithLogger(log),
	grpcserver.WithReflection(dev),
	grpcserver.WithAuth(func(ctx context.Context) (context.Context, error) {
		return requestctx.SetUserID(ctx, userID), nil
	}),
)
pb.RegisterFooServer(srv.GRPC, impl)
srv.SetServing(pb.Foo_ServiceDesc.ServiceName, true)
// on signal:
srv.Stop(shutdownCtx) // health Shutdown, then GracefulStop; hard Stop if ctx expires
```
Options: `WithHealth`, `WithMaxMsgSize`, `WithTLS`, `WithServerOptions`.
## `grpcclient`
```go
conn, err := grpcclient.Dial(ctx, cfg.GRPC.Target,
	grpcclient.WithLogger(log),
	grpcclient.WithTimeout(cfg.GRPC.Timeout),
	grpcclient.WithInsecure(cfg.GRPC.Insecure),
)
```
Unary interceptors copy `requestctx` onto outgoing metadata, apply a per-call timeout, and log. TLS via `WithTLSFiles(cfg.GRPCTLS.ClientTLS())` (trusts the private CA of the file), `WithTLS(*tls.Config)` or `WithInsecure(false)` (system roots only).
## TLS for in-cluster gRPC (`tlsconfig`)
Server-side TLS only: the server presents a certificate, no client certificate is requested. Callers are still authenticated at the application layer (ServiceAccount token, JWT, client credentials). Everything defaults to plaintext; each hop is switched on separately.

```go
// server
type Config struct{ config.GRPCTLS /* ... */ }
var opts []grpcserver.Option
if st := cfg.ServerTLS(); st.Enabled() {
	tc, err := tlsconfig.Server(st)   // fails at startup on an unreadable pair
	opts = append(opts, grpcserver.WithTLS(tc))
}
// client: the per-hop switch decides, the CA comes from GRPC_TLS_CA_FILE
if !cfg.Insecure {
	copts = append(copts, grpcclient.WithTLSFiles(cfg.ClientTLS()))
}
```

| Env | Side | Meaning |
|---|---|---|
| `GRPC_TLS_CERT_FILE`, `GRPC_TLS_KEY_FILE` | server | PEM pair; set the cert file to serve TLS |
| `GRPC_TLS_CA_FILE` | client | PEM bundle trusted **in addition to** the system roots |
| `GRPC_TLS_SERVER_NAME` | client | name the certificate is checked against (default: host of the target) |

**Rotation.** The server config's `GetCertificate` stats the two files on each handshake and reloads the pair when either modification time changes, so a cert-manager renewal (the Secret is updated in place, the kubelet swaps the mounted files) needs no restart. If the pair is momentarily inconsistent (cert swapped, key not yet), the previous certificate keeps being served. Established connections keep their certificate until they reconnect. The client reads the CA once at dial time.

**Errors.** A plaintext client against a TLS server: the client sees `Unavailable` (connection closed) and the server logs `tls: first record does not look like a TLS handshake`. A TLS client against a plaintext server: `Unavailable ... first record does not look like a TLS handshake`-style handshake failure on the client. A client without (or with the wrong) CA: `x509: certificate signed by unknown authority`. A name that is not in the certificate: `x509: certificate is valid for a, b, not c` (set `GRPC_TLS_SERVER_NAME` or fix the `dnsNames`).

**HTTP between services.** The same files serve the calls that are plain HTTP today (JWKS, the token endpoint, back-channel logout). A service keeps its plaintext port (ingress, probes) and adds a second listener over TLS, so clients move one at a time and there is no flip:

```go
// server: HTTPS_ADDR (config.HTTPS) set and a certificate configured
if addr := cfg.HTTPSAddr; addr != "" && cfg.ServerTLS().Enabled() {
	l, _ := net.Listen("tcp", addr)
	go tlsconfig.ServeTLS(&http.Server{Handler: router}, l, cfg.ServerTLS()) // reloads like the gRPC server
}
// client: trusts GRPC_TLS_CA_FILE plus the system roots; use it where the code takes an *http.Client
hc, err := tlsconfig.HTTPClient(cfg.ClientTLS(), 5*time.Second)
jwtx.NewRemoteKeySet(jwtx.RemoteKeySetConfig{URL: cfg.JWKSURL, HTTPClient: hc})
```

`GRPC_TLS_*` keep their names for HTTP too: one certificate pair and one CA per service.

A gRPC port cannot serve both plaintext and TLS: enable the server and set the client's `*_INSECURE=false` in the same rollout.

## `healthz`
Gin handlers. JSON: `{"status":"ok","checks":{"name":"ok"}}`. Failed checks → `503` + `"unavailable"`.
```go
r.GET("/healthz", healthz.Live())
r.GET("/readyz", healthz.Ready(healthz.GRPC("grpc", conn, "")))
```
`Check` is `Name` + `Fn(ctx) error`. Reuse the same `Check` values with `worker.NewHealth`.
## `worker`
No queue client. Service owns consume/ack; this package owns process lifecycle.
1. **`Signals()`** — cancel on SIGINT/SIGTERM. Stop accepting new jobs; in-flight work is not cancelled yet.
2. **`Runner`** — `Go(ctx, fn)` runs a job. Job context keeps parent values (`requestctx`, …) and is cancelled only when **`Drain`'s deadline expires**. After drain starts, `Go` returns `false` (nack/requeue).
3. **`Health`** — optional stdlib `/healthz` + `/readyz`. `SetReady(false)` before drain so readiness fails first.
```go
r := worker.New(worker.WithLogger(log))
h := worker.NewHealth(cfg.Server.Addr(), healthz.Check{Name: "redis", Fn: pingRedis})
go func() { _ = h.ListenAndServe() }()
ctx, stop := worker.Signals()
defer stop()
go consume(ctx, r) // receive → r.Go(jobCtx, handle)
<-ctx.Done()
h.SetReady(false)
drainCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
defer cancel()
_ = r.Drain(drainCtx)
_ = h.Shutdown(drainCtx)
```
`worker.Every(ctx, interval, fn, opts...)` runs `fn` on a schedule (an error or a panic is logged, the loop goes on). **Give every job a name**
with `worker.EveryName("purge_users")` (a short stable word: it is a metric label): its runs, errors and panics, its duration, the time of the last
good run and its interval are then in the `/metrics` of the process with no other code (`worker_job_runs_total{task,result}`,
`worker_job_duration_seconds`, `worker_job_last_success_timestamp_seconds`, `worker_job_interval_seconds`; `metrics.NewRegistry` exposes them), and
the rules `WorkerJobStale`, `WorkerJobNeverSucceeded`, `WorkerJobFailing` and `WorkerJobPanicked` of mm-monitoring watch the job. A job without a
name is not counted, so nothing notices when it fails.

## `apperror`
gRPC `codes.Code` plus a message. Implements `GRPCStatus()` so handlers can `return err` to gRPC.
```go
return apperror.NotFound("user not found")
apperror.WriteHTTP(c, err) // {"error":{"code":"NotFound","message":"user not found"}}
```
Helpers: `InvalidArgument`, `NotFound`, `Unauthenticated`, `PermissionDenied`, `AlreadyExists`, `FailedPrecondition`, `Unavailable`, `Internal`, `Wrap`, `From`.
HTTP mapping includes `InvalidArgument` → 400, `Unauthenticated` → 401, `NotFound` → 404, `Unavailable` → 502, `DeadlineExceeded` → 504, unknown → 500.
## `netsafe`

For a service that calls, or shows, an address somebody else chose (a webhook of an administrator, the push endpoint of a browser, a link in a notification).

- `netsafe.Client(timeout, allowPrivate)`: an HTTP client that refuses to connect to a private address (loopback, RFC 1918, link local, carrier grade NAT, NAT64, reserved ranges) and does not follow redirects. The check is on the connected IP, after the name was resolved, so a name that points inside the cluster is refused too. `allowPrivate` is for local runs. `netsafe.IsRefused(err)` tells that refusal (final: a retry cannot make the address public).
- `netsafe.Scrub(err)`: the error of an HTTP call without its URL (the URL of the Telegram API holds the bot token, a Slack webhook URL is the secret). Use it before an error is stored or logged.
- `netsafe.SafeLink(link)`: a path of the app (`/users/1`, not `//host`) or an http(s) URL with a host; `javascript:` and `data:` are not. Check a link before it is stored or becomes an `href`.

## `metrics`

```go
reg := metrics.NewRegistry(myCollector)               // + the Go runtime and the process
defer metrics.Serve(cfg.MetricsAddr, reg, log)()      // GET /metrics on METRICS_ADDR; "" turns it off
```

Embed `config.Metrics` (`METRICS_ADDR`, default `:9100`) in the config. In the cluster the `go-application` chart sets `metrics.enabled: true`, which adds the annotations `prometheus.io/scrape|port|path`; Grafana Alloy (mm-ansible, role `alloy`) scrapes every annotated pod and ships it to Grafana Cloud.

### The contract every service follows

`metrics.NewRPC(reg)` registers the metrics all services share, so one dashboard and one set of alerts (the `mm-monitoring` repository) cover them without naming a service:

| Metric | Labels |
|---|---|
| `grpc_server_handled_total` | `grpc_service`, `grpc_method`, `grpc_code` |
| `grpc_server_handling_seconds` (histogram, 8 buckets 5 ms to 10 s) | `grpc_service`, `grpc_method` |
| `grpc_client_handled_total` | `grpc_service`, `grpc_method`, `grpc_code`, `target` |
| `grpc_client_handling_seconds` | `grpc_service`, `grpc_method`, `target` |
| `http_requests_total` | `method`, `route`, `status` |
| `http_request_duration_seconds` | `method`, `route` |

`grpc_code` is the name of the status code (`OK`, `PermissionDenied`, `Unauthenticated`). `route` is the gin route template (`c.FullPath()`), `unmatched` when no route matches, never the raw path.

Thin adapters feed it (`metrics` itself imports neither grpc nor gin):

```go
reg := metrics.NewRegistry(myCollector)
rpc := metrics.NewRPC(reg)
defer metrics.Serve(cfg.MetricsAddr, reg, log)()

srv := grpcserver.New(grpcserver.WithMetrics(rpc), ...)      // first interceptors: a rejected call is counted
conn, _ := grpcclient.Dial(ctx, target, grpcclient.WithMetrics(rpc), ...)
router.Use(httpx.Metrics(rpc))                               // gin
```

A nil `*metrics.RPC` does nothing, and calling `NewRPC` twice on one registry shares the series.

**A service's own metrics** are named `<service>_<thing>_<unit>` (`courier_deliveries_pending`, `identity_logins_total`, `dictionary_task_duration_seconds`), counters end in `_total`, and every label takes values from a fixed set (proto methods, route templates, enums, outcome names). Never a user id, e-mail, token, URL or error text: each distinct value is a new series, and the free Grafana Cloud tier holds about 10,000.

**Checklist for a new service**

1. Embed `config.Metrics` in the config; `reg := metrics.NewRegistry(...)`, `rpc := metrics.NewRPC(reg)`, `defer metrics.Serve(cfg.MetricsAddr, reg, log)()`. A second process in the same pod or on the same host needs its own `METRICS_ADDR`.
2. Pass `rpc` to every `grpcserver.New` (`WithMetrics`), every `grpcclient.Dial` (`WithMetrics`) and the gin router (`httpx.Metrics`).
3. In the chart set `application.metrics.enabled: true` (`go-application` >= 1.4.0).
4. Only if the service has metrics of its own: follow the naming rule above and add `rules/<service>.yaml` and `dashboards/<service>.json` in mm-monitoring. Nothing else is needed: the platform alerts and the `platform` dashboard pick the service up by label.

## `notifyclient`

```go
nc, closeConn, err := notifyclient.Dial(ctx, notifyclient.DialConfig{Target: cfg.CourierTarget, TokenFile: cfg.CourierTokenFile, Logger: log})
// TLS: Secure: true, TLS: cfg.GRPCTLS.ClientTLS()
res, err := nc.Notify(ctx, notifyclient.Request{
    EventType: "security.mfa_changed", IdempotencyKey: "mfa-"+id, UserIDs: []string{userID}, Data: map[string]string{"change": "enabled"},
})
```

The service says what happened and to whom (user ids of identity, or raw `Recipients`); courier picks the channels, the address and the language. `Channels` narrows the channels of the type. `notifyclient.New(courierv1.CourierServiceClient)` wraps a client you already have (tests).

## `realtime`

Server-streaming over Redis pub/sub, shared by finance (a workspace changed) and courier (the bell).

```go
bus, err := realtime.New(ctx, cfg.Redis.URL()) // parse + ping; a nil *Bus is valid (Publish no-op, Subscribe -> ErrUnavailable)
_ = bus.Publish(ctx, "finance:ws:"+id, event{Entity: "ledger"}) // after the commit; fire and forget, log the error

// in the streaming RPC: subscribe first (confirmed before it returns), then read what the first message needs
events, err := realtime.Subscribe[event](ctx, bus, "finance:ws:"+id)
_ = stream.Send(&pb.Response{Ready: true})
return realtime.Relay(ctx, events, func(e event) error { return stream.Send(...) }, func() error { return stream.Send(&pb.Response{Heartbeat: true}) })
```

Server-streaming conventions: every SSE message carries `bool heartbeat` (sent every `HeartbeatEvery` = 25 s so proxies
keep the stream open; clients skip it), the stream subscribes before its first read, and a lost subscription ends the
stream with `stream_unavailable` (the browser reconnects by itself). Delivery is at most once: a message carries a hint
("something changed"), never data, and the client refetches through its normal authorized calls. Tests that need
Redis read `GOCOMMON_TEST_REDIS_URL` and skip without it.

## Identity flow
HTTP edge hydrates context from headers, the app sets `user_id` after auth, the gRPC client copies values into metadata, the gRPC server hydrates context again. The same IDs show up on access logs and `logging.FromCtx`.
Workers should copy `Values` from the enqueue payload into `Go`'s `ctx` if they need the same log fields.
## Local development
Services consume tagged releases; to try unreleased changes locally use `replace github.com/huponx/gocommon => ../gocommon` or a `go.work`. Released versions:
```bash
go get github.com/huponx/gocommon@v0.1.0
```
What CI runs on every PR (run it before pushing):
```bash
go mod tidy && git diff --exit-code go.mod go.sum
gofmt -l .            # must print nothing
go vet ./...
go test -race -count=1 ./...
```
## Service-to-service auth

Authenticate a gRPC call between services with a ServiceAccount token inside a cluster, or with client credentials of identity (a service token with permissions). On a laptop a local courier does not authenticate services (`grpcserver.LocalCaller("local")` gives the call a caller name so that method permissions trust it); identity is called with client credentials like in a cluster. For the RPCs of "me" (the inbox, the settings of the signed-in user) `authn.RequireUser(ctx)` returns the user of the token and refuses a service; `authn.RequirePrincipal(ctx)` refuses a caller with no token, which the method permissions would trust (a ServiceAccount) although it must not call the admin screens.

### ServiceAccount token (recommended, no secrets)

The caller sends a projected ServiceAccount token whose audience is the receiver (`authorization: Bearer <token>`). The receiver asks the Kubernetes API server to review it (`TokenReview`), accepts it when the audience matches and the user is in an allowed list, and puts the caller in the context. Nothing to create, store or rotate by hand: the kubelet rotates the token file.

**Receiver**

```go
srv := grpcserver.New(grpcserver.WithKubeAuth(grpcserver.KubeAuthConfig{
	Audience:        "courier",
	AllowedSubjects: []string{"system:serviceaccount:billing:billing-api"},
	// CacheTTL: 60s by default, capped by the token expiry.
}))

// In a handler (also added to the request log as "caller"):
caller := grpcserver.CallerFromContext(ctx) // system:serviceaccount:billing:billing-api
```

- `WithKubeAuth` panics on an invalid config (no audience, unreadable cluster CA), so the process cannot start unprotected. `KubeAuth(cfg)` returns the error instead.
- A ServiceAccount can be written in full (`system:serviceaccount:billing:billing-api`) or short, `billing:billing-api` (exactly one colon, expanded to the full form). Other usernames are used as given.
- An empty `AllowedSubjects` is valid and rejects every caller.
- Errors: unknown or wrong-audience token `Unauthenticated`, caller not in the list `PermissionDenied`, API server or token-review failure `Unavailable` (fail closed). Only accepted tokens are cached, so a revoked token can still pass for up to `CacheTTL`.
- The receiver needs permission to create `TokenReview`s: bind its ServiceAccount to the ClusterRole `system:auth-delegator` (the `go-application` chart does it with `rbac.authDelegator: true`).
- `/grpc.health.v1.Health/*` skips auth, reflection does not.

**Caller**

Run the caller with its own ServiceAccount and a projected token for the receiver's audience:

```yaml
volumes:
  - name: courier-token
    projected:
      sources:
        - serviceAccountToken:
            audience: courier
            expirationSeconds: 3600
            path: token
volumeMounts:
  - name: courier-token
    mountPath: /var/run/secrets/courier
    readOnly: true
```

```go
grpcclient.Dial(ctx, target, grpcclient.WithBearerTokenFile("/var/run/secrets/courier/token"))
```

The file is re-read when it changes, so a rotated token is picked up without a restart. A missing or empty file fails the call with `Unavailable` instead of sending it unauthenticated. From outside the cluster use a short-lived token: `kubectl create token <sa> -n <ns> --audience courier --duration 10m`.

### Static Bearer token (library helper; none of our services uses it)

Prefer client credentials (`tokenexchange`) or a ServiceAccount token: a static token names no caller and carries no permission. The helpers remain for a service of your own that cannot do better.

Token belongs to the **receiver**. Callers must present the same secret. gRPC helpers take a string; they do not read env or hardcode a service name. Convention: env `{RECEIVER}_S2S_TOKEN` (for example `COURIER_S2S_TOKEN`), injected from a Kubernetes `Secret` via `secretKeyRef`, never a ConfigMap.

```go
// Panics at New if the token is empty.
grpcserver.New(grpcserver.WithBearerAuth(token))

// Optional: an empty token leaves the server open. Meant for local development only
// (courier does this when ENV=local).
grpcserver.New(grpcserver.WithOptionalBearerAuth(token))

// Client; an empty token is a no-op (no authorization header).
grpcclient.Dial(ctx, target, grpcclient.WithBearerToken(os.Getenv("COURIER_S2S_TOKEN")))
```

`WithBearerTokenFile` takes precedence over `WithBearerToken` when both are set.

## JWT, RBAC and token exchange

Used with the `identity` service (OAuth 2.0 / OIDC provider). Tokens are RS256 or ES256, carry a `kid` in the header and a `jti`, `iss`, `sub`, `aud`, `exp` in the claims. Every service verifies tokens itself against the JWKS of identity and accepts only tokens whose `aud` is its own name.

| Package | Role |
|---|---|
| `jwtx` | `Signer`, `Verifier` (algorithm pinned, `jti` required), `Claims`, JWKS (`RemoteKeySet`: cache, rotation by unknown `kid`, stale-if-error) |
| `authn` | `Principal` in the context (`authn.FromContext`), `Verify` |
| `authz` | Permission matching on colon separated segments with segment wildcards (`identity:*:read`) |
| `tokenexchange` | Client of the token endpoint: `ServiceToken` (client credentials) and `ExchangeToken` (RFC 8693), cached |
| `oidcclient` | Relying party: discovery, PKCE, ID token, refresh, revoke, logout tokens |

```go
// Server: JWT users and services, plus ServiceAccount callers that are on the allow list.
keys, _ := jwtx.NewRemoteKeySet(jwtx.RemoteKeySetConfig{URL: cfg.JWKSURL})
verifier, _ := jwtx.NewVerifier(jwtx.VerifierConfig{Issuer: cfg.Issuer, Audience: "billing", Keys: keys})

grpcserver.New(
    grpcserver.WithAuth(grpcserver.AnyAuth(grpcserver.JWTAuth(verifier), kubeAuth)),
    // deny by default; the rules are the authz.v1.rule options of the RPCs in the proto
    grpcserver.WithMethodPermissions(grpcserver.PermissionsFromProto(billingv1.File_billing_v1_billing_proto, billingv1.File_billing_v1_permissions_proto)),
    // or by hand: grpcserver.Rule{Any: []string{"invoice:read", "invoice:approve"}} (one is enough),
    // {All: ...} (every one), grpcserver.PublicRule (any authenticated caller)
)

// In the tests of the service: every RPC has exactly one rule and every name in a rule is declared
func TestCoverage(t *testing.T) {
    grpcserver.CheckCoverage(t, billingv1.File_billing_v1_billing_proto, billingv1.File_billing_v1_permissions_proto)
}

// At start, before the service is ready (not ready until identity has the permissions; exits after the timeout)
err := permsync.RegisterWithRetry(ctx, log, identityv1.NewIdentityServiceClient(conn), "billing", 2*time.Minute, billingv1.File_billing_v1_permissions_proto)

// In a handler
p := authn.FromContext(ctx) // Subject, ClientID, TokenID (jti), Perms, Actor, ...
```

A caller authenticated only by `KubeAuth` has no principal and is trusted for every mapped method (its allow list is its authorization). A method missing from the map, or whose `Rule` is empty, is refused for everybody. `Rule.Allows` checks `Any` with `authz.Allowed` per name and `All` with `authz.AllowedAll`; the matcher is shared with the web apps through `authz/testdata/match_vectors.json`. The `permsync` package registers the permissions a service declares with identity (`RegisterPermissions`).

```go
// Client: speak for the user of the current request (token exchange), or as the service
// itself when there is no user (jobs).
tx, _ := tokenexchange.New(tokenexchange.Config{TokenURL: cfg.TokenURL, ClientID: "gatekeeper", ClientSecret: secret})
conn, _ := grpcclient.Dial(ctx, "billing:9090", grpcclient.WithTokenExchange(tx, "billing"))
// or: grpcclient.WithServiceToken(tx, "courier")
```

The exchanged token has the same user as `sub`, the callee as `aud`, the calling service in `act` (`Principal.Actor`), and a short life. HTTP services use `httpx.JWTAuth(verifier)` and `httpx.RequirePermission("invoice:read")`. Logs of the server interceptor carry `sub`, `jti`, `client_id` and `act`; never log the token.

## Releases

Every PR goes through two required checks, then is squash-merged into `main`:

| Workflow | Check | What it does |
|---|---|---|
| [`ci.yml`](.github/workflows/ci.yml) | `verify` | `go mod tidy` leaves no diff, `gofmt`, `go vet`, `go build`, `go test -race` |
| [`pr-title.yml`](.github/workflows/pr-title.yml) | `pr-title` | PR title is a conventional commit (`feat(logging): ...`); re-runs when the title is edited |

[`release.yml`](.github/workflows/release.yml) runs on every push to `main`: it builds and tests, then tags `vX.Y.Z` and creates a GitHub Release. Nothing is ever pushed to `main` by CI.

The bump comes from the PR titles (squash commit subjects) since the previous tag:

| Title | Bump |
|---|---|
| `feat: ...` | minor |
| `fix:`, `perf:`, `refactor:`, `docs:`, `chore:`, ... | patch |
| `feat!: ...` / `type!: ...` or `BREAKING CHANGE` in the body | minor (a breaking change never bumps the major automatically) |

- The first release is `v0.1.0`.
- A merge that changes no Go file since the last tag (no `*.go`, `go.mod`, `go.sum`) is not released.
- **Major bumps are manual**: **Actions > Release > Run workflow**, `bump = major` (or `minor`/`patch` to force one).
- From v2 on a Go module needs a new path. Before running a major bump, change `module` in `go.mod` to `github.com/huponx/gocommon/v2` and every import to the same prefix, merge that, then run the release. The workflow refuses a tag whose major does not match the module path (`v2.0.0` needs `/v2`, `v0`/`v1` must have no `/vN`).

## Setup (one time)

```bash
REPO=huponx/gocommon
```

1. **Merge the workflows to `main` first**, while `main` is unprotected. The checks only appear in the ruleset picker after they have run once.
2. **Repository settings**: squash merge only, so the PR title is the commit subject.
   ```bash
   gh api -X PATCH repos/$REPO -F allow_squash_merge=true -F allow_merge_commit=false \
     -F allow_rebase_merge=false -F delete_branch_on_merge=true \
     -f squash_merge_commit_title=PR_TITLE -f squash_merge_commit_message=PR_BODY
   ```
3. **Token** (optional until you add a tag ruleset): `BOT_TOKEN`, a fine-grained PAT with Contents: Read and write on this repo.
   ```bash
   gh secret set BOT_TOKEN --repo $REPO     # prompts for the value; or: pbpaste | gh secret set BOT_TOKEN --repo $REPO
   ```
   Without it `release.yml` falls back to `GITHUB_TOKEN`, which works as long as no ruleset restricts tags.
4. **Branch protection** for `main`: save as `main-ruleset.json` and apply.
   ```json
   {
     "name": "protect main",
     "target": "branch",
     "enforcement": "active",
     "conditions": { "ref_name": { "include": ["~DEFAULT_BRANCH"], "exclude": [] } },
     "rules": [
       { "type": "deletion" },
       { "type": "non_fast_forward" },
       { "type": "pull_request", "parameters": {
           "required_approving_review_count": 0, "dismiss_stale_reviews_on_push": false,
           "require_code_owner_review": false, "require_last_push_approval": false,
           "required_review_thread_resolution": false } },
       { "type": "required_status_checks", "parameters": {
           "strict_required_status_checks_policy": true,
           "required_status_checks": [ { "context": "verify" }, { "context": "pr-title" } ] } }
     ],
     "bypass_actors": []
   }
   ```
   Apply it (run from the folder containing the file; the file is only an input, do not commit it):
   ```bash
   gh api repos/$REPO/rulesets --method POST --input main-ruleset.json
   gh api repos/$REPO/rulesets --jq '.[] | {id, name, enforcement}'   # verify
   ```
   Or in the UI: **Settings > Rules > Rulesets > New ruleset > Import a ruleset**. To change it later: `gh api repos/$REPO/rulesets/<id> --method PUT --input main-ruleset.json`. Rulesets on a private repo need a paid GitHub plan.
5. **Tag protection** (optional): released tags must never move or be deleted.
   ```json
   {
     "name": "protect release tags",
     "target": "tag",
     "enforcement": "active",
     "conditions": { "ref_name": { "include": ["refs/tags/v*.*.*"], "exclude": [] } },
     "rules": [ { "type": "update" }, { "type": "deletion" }, { "type": "non_fast_forward" } ],
     "bypass_actors": []
   }
   ```
   ```bash
   gh api repos/$REPO/rulesets --method POST --input tag-ruleset.json
   ```
   If you also restrict tag *creation*, add the `creation` rule with a bypass for the admin role (`{"actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always"}`) and set `BOT_TOKEN`.
6. **Private module**: services that import it need `GOPRIVATE=github.com/huponx/*` and git credentials that can read the repo.

### Troubleshooting

| Symptom | Cause |
|---|---|
| `verify` fails on `go mod tidy` | go.mod/go.sum not tidy; run `go mod tidy`, commit the result |
| `verify` or `pr-title` stuck at "Expected" | PR has a merge conflict, or the workflows are not on `main` yet |
| nothing was released after a merge | no Go file changed since the last tag, or `HEAD` is already tagged (see the run summary) |
| released as patch but a minor was expected | the PR title did not start with `feat`; with squash merge only the title counts |
| Release fails with "does not match tag" | major bump without the `/vN` module path (or a `/vN` path on a v0/v1 tag); see Releases |
| `go get` cannot find the new version | the Go proxy caches misses; retry later or use `GOFLAGS=-mod=mod GOPROXY=direct` |

## tasks

Something an administrator asks a worker to run now ("run the cleanup"), for any service. The API records a request in the table `async_tasks` of db-migration (one row per `(service, kind)`: the latest request) and returns at once; one worker replica claims it, runs the handler of its kind and records the result as JSON; the API reads the state back (`pending`, `running`, `done`, `failed`).

```go
st := tasks.New(pool, "dictionary")   // the service name is part of the key, so services do not meet
st.Request(ctx, "cleanup")            // RPC that asks: pending, or the one already pending or running
st.Status(ctx, "cleanup")             // RPC that reads it (empty Status: never asked)
tasks.Run(ctx, st, log, map[string]tasks.Handler{ // worker
    "cleanup": func(ctx context.Context) (any, error) { return Result{...}, nil },
})
```

A task still `running` after `tasks.Lease` (30 minutes) is taken as dead and claimed again, so a handler that can run longer must be split or the lease raised. Tests need `GOCOMMON_TEST_POSTGRES_URL` with the schema of db-migration.
