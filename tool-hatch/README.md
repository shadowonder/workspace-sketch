# ToolHatch

An independent local-first Go + Wails v3 desktop utility with a compact Mantine/React/Vite frontend. The String tab exposes **Avro JSON → Plain JSON**; the **Schema Registry** tab browses a topic’s value-schema versions through Go; the **Dynamic Proxy** tab runs a local programmable HTTP reverse proxy. Input and Namespace Prefix changes run automatically through Go; check **Manual apply** to run only with **Apply**. Output is read-only, with green Done or a red failure reason. Copy actions and System/Light/Dark themes remain; text is not persisted.

The converter recursively unwraps recognized Avro union labels using documented type/value-shape rules. It preserves ambiguous objects, precision-sensitive numbers, field order and schema-like definitions. Conversion is **schema-free and best-effort**, not guaranteed equivalent to full Avro deserialization; metadata warnings are displayed under the status. No schema input/resolution, schema normalization or Avro Parsing Canonical Form is implemented.

Examples: {"string":"hello"} becomes the JSON string "hello"; {"long":9007199254740993} becomes 9007199254740993. Unknown single-key business objects keep their keys. Set optional **Namespace Prefix** below Input to restrict named-type unwrapping (for example, com.example. matches com.example.Address). Empty uses the original automatic detection of qualified names and narrow PascalCase-like simple names. A nonempty prefix uses only literal matching, without heuristic fallback; primitives convert in either mode. Configured-prefix matching is exact, literal and case-sensitive, without trimming, regex or automatic separators; record/enum value-shape checks still apply. Nonmatching object keys remain, with recursive conversion of nested values; ambiguous/mismatched cases are preserved and reported. Actual map/record payload containers remain intact.

Each editor header copies its entire current string through the native clipboard. Output Copy is enabled only for a current successful result. Native selection/keyboard copying remain available; prefix text is not included in editor copies or persisted. Mantine persists only the theme preference.

## Schema Registry

Configuration uses two compact inline-label rows: URL/Fetch first, then a nearly full-width editable Topic input. Profile and SSL are thin divider-style sections, both initially collapsed; only their title/status is shown until expanded. Subject labels in the Versions sidebar and schema header are right aligned and preserve the end when space is limited; tooltips expose the full subject. Topic input scrolls horizontally without changing the request value.

Enter a required Schema Registry URL (`http://` or `https://`, optionally with a base path) and Topic Name. Press **Enter** or **Fetch** to retrieve `<topic>-value` versions, newest first; the latest is selected automatically. Select a sidebar version to load its formatted read-only Avro schema and use **Copy** for the whole schema. This tool makes only GET requests; it never registers, changes or deletes schemas. Schema references are displayed as returned, not resolved or normalized.

**SSL configuration** is collapsed initially. Leave Keystore Path, Truststore Path and Password all empty for ordinary HTTP/HTTPS with system trust. Any partial configuration lists the missing fields. Custom SSL requires HTTPS and all three fields; the indicator reports field completeness, not certificate validity. TLS is verified during each request.

Supported local files (read by Go, not the frontend):

- Keystore: `.jks` containing exactly one private-key entry and certificate chain; `.p12`/`.pfx` containing a private key and certificate chain; or combined `.pem` containing a certificate chain and unencrypted private key.
- Truststore: `.jks` trusted-certificate entries; Java-compatible trusted-certificate `.p12`/`.pfx`; or CA certificates in `.pem`/`.crt`. Configured trust replaces system roots for that connection.
- Native `.jks` files are decoded directly in Go; no conversion to P12 or PEM files is needed. Password is shared by both stores and JKS private keys. It is still required when enabling SSL with PEM files; unencrypted PEM itself does not use it. Encrypted PEM keys are unsupported—use PKCS#12/JKS instead. Multiple JKS private-key aliases and separate key passwords are not supported.

TLS 1.2+ retains chain/hostname validation; there is no insecure bypass. Requests time out after 20 seconds each, do not follow redirects, and accept at most 4 MiB per response; local files are regular files up to 16 MiB. Errors describe missing inputs/files, store/password problems, TLS, HTTP 401/403/404 and invalid responses without displaying raw server bodies or credentials. HTTP Basic/Bearer login is not implemented; the Password field unlocks SSL files, not HTTP authentication. Do not embed credentials in the URL.

### Profile v1

Expand **Profile** to select/apply a connection, **Save** a named profile, **Save As** a new one, or **Delete** a named profile. Selecting a target does not apply it; **Not applied** blocks Fetch until Apply or selection back to the current profile. Applying a named profile replaces URL, both SSL paths and Password while keeping Topic. Unsaved named edits still require discard confirmation. Last applied/saved selection and active tab are restored.

**Default Profile** replaces the old temporary Manual mode. It is built in, cannot be deleted, and automatically saves connection changes without Save. Empty and incomplete URL/SSL drafts are retained; Fetch still enforces URL/topic and all-or-empty SSL validation. Inline credentials/query/fragment are not saved in Default URLs. Topic is never saved. The status indicator shows Saving, Saved or Attention; wait for Saved before quitting. Writes are serialized, keeping the latest snapshot when edits arrive during a save. Editing a named profile never autosaves into Default; deleting the active named profile restores the separately stored Default rather than copying named inputs into it.

Complete profiles, including the shared SSL password, live in `os.UserConfigDir()/ToolHatch/registry-profiles.json` (macOS `~/Library/Application Support/ToolHatch/`). This is ordinary local JSON, not encrypted storage: protect the file and its backups. ToolHatch never logs credentials or stores them in localStorage. Atomic tempfile/sync/rename writes use 0600 files and restrict the dedicated app directory to 0700 where supported. No OS credential manager is used for profiles; application code signing is separate.

Version3 stores Default and named passwords directly. Version1/2 connection settings and selected IDs migrate on the next successful write. Old Keychain passwords are neither read nor deleted: affected profiles show a re-entry warning until Password is explicitly entered and saved. Default nonsecret edits preserve its saved password or legacy re-entry marker. Corrupt data is not silently overwritten. A failed autosave keeps inputs and shows Attention; Default Save permits retry. If restoration failed, fix storage and Apply again before autosave is enabled, preventing blind overwrites.

Named saves retain strict URL/SSL completeness checks; Default stores drafts. Limits remain 100 named profiles plus Default, 1 MiB metadata, 120-byte names and 1024-byte passwords. New named profiles cannot use the reserved Default Profile name; any legacy named profile with that name is shown as `(named)`. Profile sync/export/import, multiple-process coordination, HTTP Basic/Bearer auth and quit-time save interception are outside scope. Drafts persist in memory across tab navigation; Topic and unsaved named edits disappear on quit. Only active-tab ID/theme live in localStorage.

## Dynamic Proxy

A local, programmable HTTP reverse proxy implemented in Go. Enter a **Local Port** (the proxy always listens on `127.0.0.1` only) and a **Target** of the form `http(s)://host[:port]`, then click **Start**. The status badge shows the actual Go server state (polled every second while the tab is visible); the proxy keeps running while you use other tabs and stops when ToolHatch quits. Configuration and script are validated before the port is opened; port conflicts, permission errors and script errors are reported without starting. Edits made while running take effect only after Stop/Start.

Requests are forwarded with Go's `httputil.ReverseProxy`: method, path, query string, headers and body are preserved (hop-by-hop headers are handled by Go, `Host` is set to the target, no `X-Forwarded-*` headers are added). Responses are passed through unchanged unless an `onExchange` or `onResponse` hook changes them. Streaming responses, including `text/event-stream` (SSE), are flushed to the client as they arrive and their bodies never pass through JavaScript; Stop ends open streams promptly. Upstream TLS uses the system trust store with full verification.

**Path Mapping** (collapsed, optional): with Source Path `/api` and Target Path `/v2`, `/api/users?x=1` is forwarded as `/v2/users?x=1` and `/api` as `/v2`. Matching uses whole path segments, so `/apix` does not match and, like every non-matching path, is forwarded unchanged. Both fields are required together.

**Proxy Script** (optional; empty means plain forwarding). One script may define any combination of `function onRequest(req)` (once before the first attempt), `function onExchange(req, res)` (after each upstream response), and `function onResponse(res)` (once for the selected response). No hooks means plain forwarding. A hook name defined as anything other than a function is rejected at Start. The script runs in an embedded [Goja](https://github.com/dop251/goja) JavaScript engine (ES5.1+ with most ES2015+ features plus `console` and `context`; no Node.js APIs, modules or timers). Each hook call gets a fresh runtime and top-level code runs each time (once at Start, then before each hook), so keep it to declarations. JavaScript variables never survive between requests or between hooks of one request; use `context` for values that should. `onRequest` and `onResponse` may be `async`; `onExchange` must return a boolean directly. **Cmd+F** (Ctrl+F elsewhere) in the script editor opens a small literal, case-insensitive Find field: Enter/Shift+Enter move to the next/previous match (wrapping), Escape returns to the editor with the match selected; it never changes the script.

| API | Behavior |
| --- | --- |
| `req.method`, `req.path` | Writable strings; the path is the escaped path after mapping and must start with `/` |
| `req.header(name)`, `req.headers()` | Case-insensitive lookup / snapshot object of all headers (repeated values joined with `, ` in these views only) |
| `req.headerValues(name)` | Array of every value of a repeated header |
| `req.setHeader(name, value)`, `req.addHeader(name, value)`, `req.removeHeader(name)` | Replace, append or remove outgoing headers |
| `req.query(name)`, `req.setQuery(name, value)`, `req.removeQuery(name)` | Query parameters; the original query string is kept byte-for-byte unless modified |
| `req.body` | Read/write UTF-8 string, max 10 MiB. Unread bodies stream through untouched; reading buffers the body and it is re-sent with a correct `Content-Length` (bytes preserved exactly if not assigned) |
| `res.status` | Upstream status; writable to an integer 200–599 (a 101 upgrade cannot be changed; changing to 204/304 drops the body) |
| `res.request.method`, `res.request.path` | The forwarded request (read-only) |
| `res.header/headerValues/headers/setHeader/addHeader/removeHeader` | Same as for `req`; repeated headers such as `Set-Cookie` stay separate. `Content-Length`/`Transfer-Encoding` are managed by the proxy |
| `res.bodyAvailable`, `res.body` | `res.body` is a read/write string only for known-length, uncompressed text/JSON bodies up to 1 MiB, plus small completed unknown-length JSON responses in onExchange (not HEAD/204/304/206); a changed body gets a correct `Content-Length`. For SSE, NDJSON, oversized/slow unknown-length, compressed or binary responses `bodyAvailable` is `false`, the body streams through untouched and reading `res.body` throws |
| `console.log/info/warn/error/debug(...args)` | Writes one Console entry per call; arguments are joined with spaces (strings verbatim, objects/arrays as JSON, others via `String()`; `%s`-style formats are not interpreted). Also works in top-level code, which runs once at Start and again for every request |
| `http.request({ url, method, headers, body, timeoutMs })` | Synchronous Go-backed HTTP call; object `body` is sent as JSON. Returns `{ status, statusText, headers, body, header(name), json() }`. Redirects are returned, not followed |
| `context.get(key)`, `context.set(key, value, ttlSeconds?)`, `context.delete(key)` | String cache shared by all requests and all hooks of the running proxy. `get` returns the string or `null` (missing/expired); `set` without `ttlSeconds` keeps the value until deleted or Stop; `delete` returns whether a value was removed |
| `context.getOrLoad(key, loader)` | Returns the cached string, or calls `loader()` (which must return `{ value: string, ttlSeconds?: number }`), caches and returns its value. Concurrent requests for the same key wait for one loader call |

```js
function onRequest(req) {
  // One token request for all concurrent requests, reused until 60 s before expiry.
  const token = context.getOrLoad('sso-token', () => {
    const started = Date.now();
    const r = http.request({ method: 'POST', url: 'https://sso.example.internal/token', body: { client: 'cli' } });
    if (r.status !== 200) throw new Error('token request failed: ' + r.status);
    const data = r.json();
    const elapsed = (Date.now() - started) / 1000; // the token's lifetime started before the response arrived
    return { value: data.access_token, ttlSeconds: Math.max(1, data.expires_in - elapsed - 60) };
  });
  req.setHeader('Authorization', 'Bearer ' + token);
  const body = JSON.parse(req.body);
  body.model = 'my-model';
  req.body = JSON.stringify(body);
}

function onResponse(res) {
  // Forget a token the upstream rejected; this 401 is still returned to the client (no retry).
  if (res.status === 401) context.delete('sso-token');
  res.setHeader('X-Proxy', 'ToolHatch');
}
```

**Exchange Retry.** `onExchange(req, res)` runs when upstream headers arrive, before client commitment. Return exactly `false` to select the response, or `true` to request a retry. Missing returns, truthy values, promises and defined non-function hooks are script errors. Transport errors without a response bypass this hook and keep the upstream error path. No hook means no replay buffering.

There is **no engine attempt limit**. JavaScript decides when to return false, using local callback metadata or the shared `context` for its own policy. `req.attempt` starts at 1, `req.retryCount` at 0, `req.replayAvailable` describes body replay eligibility, and `req.canRetry` describes method/body eligibility at callback entry. These values are informational snapshots; changing them cannot bypass Go's checks. Request helpers edit an isolated next-attempt request; these edits are discarded on `false`. Response helpers use the same body restrictions as `onResponse`; response edits apply on `false` and are discarded on `true`, including a denied retry. If replay is denied, the current response is selected and `onResponse` still runs once.

GET, HEAD, PUT, DELETE, OPTIONS and TRACE are eligible by method. **Any other sent or proposed method, including POST/PATCH, additionally requires `req.allowNonIdempotentReplay = true` in that callback.** Set this only when your application/server explicitly guarantees that replay is safe, for example a server-supported deduplication key with the same key retained on both attempts, or an authoritative rejection guaranteed to have performed no work. A 401/500 or a header alone does not establish this guarantee; ToolHatch does not infer it. The flag never overrides body replay limits.

Set `TOOLHATCH_PROXY_REPLAY_LIMIT_MIB` in the **ToolHatch process environment before launching the app** (for example, `TOOLHATCH_PROXY_REPLAY_LIMIT_MIB=20 /path/to/ToolHatch.app/Contents/MacOS/ToolHatch`). Values are whole MiB (1 MiB = 1,048,576 bytes), from 1 to 64; unset or invalid values use **10 MiB**. Restart the proxy after changing the environment. This limit affects request replay only; the 1 MiB response JSON probe, Debug, Context and Console limits are separate.

Replay uses the request after path mapping and the single `onRequest` transformation. Known-length bodies up to the configured Request Replay limit reuse `GetBody` or take a bounded snapshot before forwarding; empty bodies are eligible too. At most **16 concurrent exchanges per running proxy** can hold replay admission (including empty-body requests that could gain a body). Admission remains held until the selected upstream response body closes (including long streams), because the transport may retain its request until then. Admission does not wait: excess requests, large bodies and unknown-length/streaming uploads keep forwarding with replay disabled; their `req.body` in `onExchange` throws. Next-attempt body edits use the same configured limit. The slots bound replay payload storage and its transient copies, independently of Debug; they do not bound arbitrary JavaScript allocations. A small eligible upload may wait for its full body before the first attempt. For unknown-length JSON, onExchange probes for EOF for at most 300 ms and 1 MiB. A complete small body becomes available with correct Content-Length; a slow or oversized body forwards every probed byte plus the remaining stream and stays unavailable to JavaScript. SSE/NDJSON are never probed. Unread response streams are never consumed for the decision; discarded responses are closed without draining. No Runtime spans the upstream attempt, no retry occurs after stream commitment or mid-stream failure, and there is no backoff. Retry paths stay on the configured target host.

```js
function onExchange(req, res) {
  // Application policy for an idempotent GET; no automatic retry is configured.
  if (res.status === 401 && req.canRetry && req.method === 'GET') {
    context.delete('sso-token');
    // onRequest does not run again: obtain and apply replacement credentials here.
    // req.setHeader('Authorization', 'Bearer ' + loadToken());
    return true;
  }
  return false;
}
```

Activity remains one logical exchange with its initial method/mapped path and final status. Debug retains only the selected attempt's request and final delivered response, never concatenated intermediate bodies. Replayable request capture becomes available when an attempt is selected (or fails), rather than during the initial attempt. Attempt counts in Activity/Inspector are deferred; scripts can inspect the callback metadata without a new bridge/UI contract. Existing Debug retention, masking and Copy rules are unchanged.

Limits: each hook call (including its HTTP calls) may take 20 s, separately for each hook invocation; each `http.request` defaults to 10 s, at most 8 calls per hook call, 4 MiB response bodies; scripts up to 256 KiB. A thrown error, timeout or invalid change in `onRequest` answers HTTP 500 (413 for an oversized body) with header `X-ToolHatch-Proxy-Error: script` and nothing is forwarded; in `onResponse` it answers the same HTTP 500 instead of the upstream response (which is discarded), because the hook runs before anything is sent to the client. An unreachable target answers 502 with `X-ToolHatch-Proxy-Error: upstream`. Bodies are not decompressed for scripts.

**Activity** lists recent requests (method, forwarded path without query string, status, duration, error) plus counters of completed requests and failures. A request appears as soon as it is forwarded and shows `…`/`open` until it finishes, so long SSE streams are visible while open. The selector keeps 100, 200 (default) or 500 entries; the trash button clears the list. Without Debug, headers, query strings and bodies are never recorded or logged.

**Debug** (switch next to Start, off by default and after every launch, never saved): requests that *start* while it is on are captured in memory — the request as forwarded (after `onRequest`) and the response as the client receives it (after `onResponse`). Captured entries get a **DEBUG** badge; select one to open the **Inspector** below Activity, which shows method/path/status/timing, request and response headers and bodies, each with its retained size, a short preview and **Copy**. Copy is done by Go and copies the complete retained content (binary or compressed bodies as base64); credential headers (`Authorization`, `Cookie`, `Set-Cookie`, …) are hidden in previews but included in an explicit Copy. Bodies are recorded while they stream through, never buffered ahead of forwarding, so SSE latency is unchanged and an open stream can be inspected while it runs. Captures share a 200 MiB memory budget: the oldest finished captures are released first; if a single exchange cannot fit, capturing stops for it, forwarding continues and the Inspector marks it **Incomplete** (Copy then says so). Turning Debug off stops new captures but keeps existing ones; Clear, Stop, an unexpected server exit and quitting release all captures. Only the main proxied exchange is captured, not the script's own `http.request` calls. Captures can contain tokens and personal data: they never leave memory except through Copy.

**Console** (collapsed below the Inspector) shows script `console` output with time and level, oldest first, following new output while scrolled to the bottom. It is independent of Activity, Debug and Start/Stop: entries survive Stop/Start (Activity resets on Start), collapsing never pauses logging or forwarding, and **Clear** empties it. Go keeps the full text of the last 500 entries (selectable 100/500/1000) within 32 MiB in total, in memory only — nothing is written to disk or the system log, and it is lost on quit. The panel shows a preview of at most 2 KiB per entry; the copy icon copies the complete message from Go. A single message over 8 MiB is kept cut to 8 MiB and marked as such. ToolHatch never logs request data automatically; anything a script prints (for example a token) does appear in the Console, so avoid printing secrets.

**Shared context**: each Start creates an empty `context` owned by Go and shared by every request of that running proxy; Stop, a restart, an unexpected server exit or quitting ToolHatch discards it. Editing the draft, saved configurations or switching tabs never touches a running proxy's context. Keys are non-empty strings up to 256 bytes and values are strings up to 1 MiB (store other data with `JSON.stringify`); at most 1000 entries and 8 MiB in total; when full, expired entries are dropped and otherwise `set` throws. `ttlSeconds` is a positive number of seconds (fractions allowed, at most one year); expiry uses Go's monotonic clock, so wall-clock changes do not affect it. `getOrLoad` runs the loader synchronously in the calling request; other requests for the same key wait (each within its own 20 s limit and cancellation) and receive the same string, while different keys load independently. If the loader throws or returns an invalid result, nothing is cached: that request gets the error, requests already waiting fail with `the loader failed in a concurrent request`, and the next call loads again. If the loading request is canceled or times out, a waiting request runs its own loader instead. `getOrLoad` cannot be called inside a loader (`get`/`set`/`delete` can), and `context`, like `http.request`, only works inside `onRequest`/`onExchange`/`onResponse` (not in top-level code). Values are never written to disk, Activity, the Console or logs. Renewal policy belongs to the script: derive `ttlSeconds` from the token's lifetime minus the time the token request took and a safety margin. An `onResponse` hook can `context.delete` a token after an upstream 401, and without an onExchange retry that 401 is returned while the next incoming request loads a new token. Only onExchange can request a bounded safe replay.

Troubleshooting: `ReferenceError: <name> is not defined` names the identifier exactly as the script wrote it (for example `concole` for a misspelled `console`); the activity entry and HTTP 500 body show it with the script line and column. In `wails3 dev`, Vite hot-reloads the frontend immediately while Go is rebuilt by the watcher; if a backend rebuild failed, the new UI can run against an older Go build that lacks newer script APIs. Restart `wails3 dev` after Go changes in that case.

**Saved Configurations**: the current draft (port, target, mapping, script) autosaves and is restored on launch; **Save** stores a named configuration (same name replaces it), **Load** replaces the whole draft (confirming if the draft is not saved under any name), **Delete** removes it. Data lives in `os.UserConfigDir()/ToolHatch/proxy-configs.json` with the same private atomic writes as profiles (0600 file, 0700 directory). Scripts may contain secrets: this is plain local JSON, so protect the file and its backups.

## Prerequisites

- Go 1.26 or later and Wails CLI **v3.0.0**.
- Node 24.x recommended (`frontend/.nvmrc`); supported declaration: Node 22.12+ within 22.x, 24.x, or 26+. npm uses the committed lockfile.
- macOS: Xcode Command Line Tools; this scaffold targets macOS 12+. Windows: WebView2 Runtime. Linux: C compiler, pkg-config, GTK4 and WebKitGTK 6.0 development libraries.

Consult the official [installation requirements](https://v3.wails.io/getting-started/installation/) for your platform, then install the pinned CLI:

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0
# Ensure $(go env GOPATH)/bin is on PATH.
wails3 doctor
```

## Develop and build

Run from `tool-hatch/`, independently of `base-extension/`:

```sh
go mod download
wails3 dev
```

The development workflow generates bindings, installs frontend dependencies with `npm ci`, builds Go in development mode, starts Vite on loopback port 9245, and launches the native window. Frontend changes use Vite; Go changes rebuild the application. To change the port, use `wails3 dev -port 9246`.

```sh
wails3 build       # production frontend and thin host executable in bin/native/
wails3 task run    # launch the built application
# macOS only, optional: create a local .app without launching it
wails3 task mac:bundle
```

Host/development builds use `bin/native/ToolHatch`; Universal slices/output use `bin/universal/`. Packaging never leaves a fat executable in the native output, so `wails3 dev` can run immediately afterward. The legacy `bin/ToolHatch` file is no longer read or overwritten.

On macOS, the run task creates and signs `bin/ToolHatch.app` (configured local identity or ad-hoc fallback). No separate Task installation is needed; `wails3` runs the Taskfile.

## macOS distribution

On macOS with Xcode Command Line Tools, build both Apple Silicon and Intel binaries, combine them with `lipo`, create the complete bundle with its ToolHatch icon, sign it, and archive it:

```sh
wails3 task darwin:package:zip
python3 scripts/verify-macos-archive.py bin/ToolHatch-macos-universal.zip
```

The existing Taskfile follows the [Wails v3 Universal packaging pattern](https://v3.wails.io/guides/build/macos/), building architectures sequentially under `bin/universal/` while sharing generated frontend assets. The release bundle/ZIP names remain unchanged; `mac:bundle` normally bundles the native executable and Universal packaging explicitly supplies its own binary. The ZIP contains `ToolHatch.app`, including its executable, branded `.icns`, bundle metadata and signature. `ditto` preserves bundle structure and executable permissions. Verification extracts the actual archive and checks application identity, icon, both architectures, code signature and absence of workspace/development documents. Only this ZIP is distributed; the raw executable is not an application bundle.

### Optional local signing

By default, packaging uses offline ad-hoc signing. To use your existing self-managed macOS code-signing identity, set its exact name or SHA-1 fingerprint from `security find-identity -v -p codesigning`:

```sh
TOOLHATCH_SIGNING_IDENTITY="ToolHatch Local" wails3 task darwin:package:zip
# The same setting works with mac:bundle, task run and wails3 dev.
```

The identity must include an accessible private key in your normal Keychain search list and be valid for code signing. You manage its creation/import/access permissions in Keychain Access; the project does not create certificates, alter trust, store keys, or change your Keychain. Use a fingerprint if names are ambiguous. When the setting is empty, ad-hoc signing is used. When a configured identity is unavailable, packaging warns and falls back to ad-hoc. A selected identity that fails signing (for example, a locked key or denied access) fails the build so the problem is visible. Signing disables online timestamps; signature verification runs after signing and again on the extracted ZIP.

This option is only a convenience for local/private distribution with a stable signing identity. A self-managed identity is **not Apple Developer ID signing or Apple notarization**, and does not make public downloads trusted. No paid Apple account, notarization or CI secrets are required. The unchanged GitHub workflow has no configured identity and continues to sign ad-hoc.

GitHub-downloaded ZIPs/apps may carry quarantine metadata. Both self-managed and ad-hoc builds can be rejected by Gatekeeper because ToolHatch is not Developer ID signed/notarized. After verifying the source, users can follow Apple's normal [Open Anyway procedure](https://support.apple.com/en-us/102445); managed Macs may prohibit opening the app. A successful `codesign --verify` checks integrity, not Gatekeeper approval. Do not disable system protections or assume a locally trusted certificate transfers trust to another Mac. Older macOS and native Intel execution still require runtime checks; macOS 12 is a deployment target, not a verified compatibility claim.

### Icon assets

`build/appicon.svg` is the editable ToolHatch toolbox/terminal mark; `build/appicon.png` is the 1024px raster source for Wails; `build/darwin/icon.icns` is committed and copied to `Contents/Resources/icon.icns`, referenced by `CFBundleIconFile`. `frontend/public/toolhatch.svg` supplies the matching favicon. Ordinary builds use these checked-in assets and need no extra graphics tools.

After editing the SVG, refresh the PNG with your SVG exporter (ImageMagick was used here), copy the SVG to the frontend, then use the pinned Wails CLI to regenerate `.icns`:

```sh
magick -background none build/appicon.svg -depth 8 build/appicon.png
cp build/appicon.svg frontend/public/toolhatch.svg
wails3 generate icons -input build/appicon.png -macfilename build/darwin/icon.icns -windowsfilename /tmp/toolhatch-icon.ico
```

The temporary ICO is not distributed; no Windows packaging is introduced. Finder/Dock may cache an older icon for an already-open or previously installed copy; rebuild/relaunch the new bundle when checking it.

## Automatic GitHub releases

The repository workflow [toolhatch-release.yml](../.github/workflows/toolhatch-release.yml) runs on every push to `main`, including direct pushes and merged pull requests, with no path filters. One macOS job checks out the triggering commit (`github.sha`), installs pinned Go 1.26.4, Node 24.22.2, npm 10.9.2 and Wails 3.0.0, then runs the existing Universal packaging task. That task uses `npm ci`, generates bindings, builds both architectures and verifies the signed app ZIP. Go tests/vet and frontend tests must pass before publication.

The runner's GitHub CLI publishes `ToolHatch-macos-universal.zip` using the built-in `github.token` with `contents: write`. Tags use `toolhatch-<github.run_id>`, target the triggering commit, and stay unchanged on rerun. If that release already exists, publication is skipped without modifying its assets. GitHub generates release notes; these releases do not replace another project's repository-wide Latest label. No PR-event handling, custom publisher, manifest transfer or concurrency management is needed.

The workflow must be present on `main`, and repository/org policy must allow Actions and release/tag creation by its built-in token. A real hosted run is still needed to verify those permissions and publication. Interrupted publication may require inspecting/removing an incomplete release manually before retrying; there is no automatic draft recovery. No tag or release is created while implementing or locally verifying this workflow. Distribution remains ad-hoc signed and not notarized.

## Source layout

- `main.go`: embedded frontend, Wails service registration and one window.
- `stringservice.go`: processing dispatch, retained legacy operations and response metadata.
- `avrojson.go`: ordered schema-free union-wrapper conversion and warnings.
- `profileservice.go`: versioned complete local profiles, permission-restricted atomic writes and explicit storage errors.
- `registryservice.go`, `registrytls.go`: read-only Schema Registry HTTP/formatting and local TLS stores; `registryservice_test.go` includes HTTP and mutual-TLS fixtures.
- `proxyservice.go`, `proxyscript.go`, `proxyresponse.go`: Dynamic Proxy lifecycle/forwarding/path mapping/activity/saved configurations, the Goja runtime with optional `onRequest`/`onResponse` hooks and the `http.request` helper; `proxydebug.go` holds the memory-only Debug captures and Go-side Copy; `proxyconsole.go` holds the bounded in-memory script Console; `proxycontext.go` holds the per-run shared `context` cache with single-flight `getOrLoad`; `proxy*_test.go` use real loopback servers. Frontend: `DynamicProxy.jsx`, `ProxyInspector.jsx`, `ProxyConsole.jsx`, and `Editor.jsx` (shared editor with opt-in Find).
- `stringservice_test.go`, `avrojson_test.go`: legacy operation, conversion/boundary and response-contract checks.
- `frontend/`: React tool tabs, shared Editor/Copy, transient registry interaction, stable active-tab preference, generated binding imports, npm lockfile, Vite and focused UI tests.
- `Taskfile.yml`, `build/config.yml`: native build and development workflow.
- `build/darwin/Info.plist`: ToolHatch bundle identity, identifier `io.github.shadowonder.toolhatch` (bundle version currently 0.1.0; push releases use separate run identifiers).
- `build/appicon.svg`, `build/appicon.png`, `build/darwin/icon.icns`: editable source and packaged icon assets.
- `scripts/`: local signing selection and archive verification used by the existing packaging task.

`frontend/bindings/`, `frontend/dist/`, `frontend/node_modules/`, `.task/` and `bin/` are generated and ignored. Do not hand-edit bindings. Run `wails3 build` before standalone `go vet ./...` or `go build`; Go embeds the generated frontend. `npm run build` alone requires bindings to have been generated first.

## Verification

After `wails3 build` has finished generating bindings and frontend assets (do not run Go checks concurrently with it):

```sh
go test ./...
go vet ./...
cd frontend
npm test
```

Tests retain legacy operations and cover primitive/named wrappers, map/record containers, ambiguity/schema preservation, precision/order, malformed JSON, response warnings, literal namespace matching/empty-prefix/nested preservation, prefix automatic/manual behavior, request ordering/failures, clipboard, themes and StrictMode replay. Registry tests additionally cover versions/errors/path escaping and real local mutual TLS for PEM/PKCS#12/JKS, including untrusted CA/hostname rejection. UI tests cover registry ordering, copy, stale requests, SSL visibility, long topics, profile restoration/confirmation/CRUD/errors and active-tab persistence. Proxy Go tests cover path mapping, validation, unchanged forwarding, script request transformation with an outbound call, binary bodies, script errors/timeouts, upstream failure, start/stop/port conflict/restart, SSE streaming and stop during an open stream, and saved-configuration storage; hook tests cover each hook alone/both/neither, invalid hooks, shared context across phases, repeated headers, status/body changes and framing, the response body policy, streaming, failures/timeouts/Stop and concurrency; Debug tests cover no capture when off, transformed request/response capture, full Copy and base64, previews, live SSE capture, entry-count and memory eviction, incomplete captures, Debug sampling, Clear/Stop/restart and concurrent use; console tests cover full retention beyond 4 KiB, previews, the memory budget, Copy by ID, levels/formatting, bounds/eviction, clear, independence from Activity and Start/Stop, concurrent requests and timeouts during console loops; context tests cover cross-request strings, TTL expiry, deletion, invalid input and limits, one loader per key under concurrency with independent keys, loader exceptions, leader/waiter cancellation and timeouts, Stop during a load, nested-load rejection, isolation across restarts/instances/config edits, no leakage to status/console/config file, and SSE streaming with a cached token. Proxy UI tests cover start/stop state, polling races, autosave, saved configurations, script Find (shortcut scope, Enter/Shift+Enter wrapping, no results, Escape focus, IME, no edits), Debug/Inspector (switch, selection, stale capture responses, Copy, retention, Clear) and the Console (placement, incremental fetch, collapse/clear independence, stale-fetch-after-clear, discarded-entries notice, previews and Copy). Go profile tests use temporary local files, verify complete password restoration, permissions, migration/re-entry, named/Default isolation and failure handling. Tests and application profile persistence never access a credential manager. UI tests mock the Wails boundary; native launch checks are separate. Windows/Linux and real GitHub publication remain unverified. Current native test evidence and limitations live in the local ignored workspace status/history.

The Go response is `{ result, metadata: { operation, success, message } }`. Preserve this contract; metadata is also reserved for future optional content information such as JSON detection and format details, which are not implemented yet. The optional warnings string array is implemented for best-effort conversion limits; required outcome fields remain unchanged. Input/operation/mode changes clear previous output and invalidate in-flight requests; only the latest applicable response can update the interface.

Official reference: [first application and build workflow](https://v3.wails.io/getting-started/your-first-app/).
