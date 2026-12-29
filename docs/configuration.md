# Configuration & authentication

`pc` reads settings from (highest priority first):

1. **command-line flags** (e.g. `--server`, `--token-id`)
2. **environment variables** (`PVE_CLI_*`)
3. the **context**'s selected profile
4. the **profile**'s `defaults`
5. built-in defaults

So a flag always wins; an env var overrides the config file; the file is the
durable fallback.

## Quick setup

```bash
pc auth login https://pve1.example:8006 --token-id 'svc@pve!cli'   # API token
pc auth login https://pve1.example:8006 --user root@pam            # or user/password
```

This prompts for the secret/password, stores it in your OS keyring, writes a
profile + context, and makes it current. Inspect or edit afterwards:

```bash
pc config view            # secrets redacted
pc config path            # where the file lives
pc context list           # configured contexts (current marked with *)
pc context use corp       # switch cluster
```

## Config file

Default location: `${XDG_CONFIG_HOME:-~/.config}/pve-cli/config.yaml`
(override with `PVE_CLI_CONFIG`). kubeconfig-style:

```yaml
current_context: home
contexts:
  home: { profile: homelab }
  corp: { profile: corp-pdm, remote: dc-west }   # 'remote' applies to PDM only
profiles:
  homelab:
    provider: pve                                 # pve | pdm | pbs
    server: https://pve1.example:8006
    auth:
      type: token                                 # token | ticket
      token_id: "svc@pve!cli"
      secret_ref: "keyring://pve-cli/homelab"     # see "Secrets" below
    tls:
      fingerprint: "sha256:AB:CD:..."             # pin self-signed certs
      verify: true
    rate_limit:                                   # optional client-side throttle
      qps: 10
      burst: 20
    defaults:
      output: table
  corp-pdm:
    provider: pdm
    server: https://pdm.example:443
    auth: { type: token, token_id: "svc@pdm!cli", secret_ref: "keyring://pve-cli/corp-pdm" }
    tls:  { ca_file: "/etc/ssl/certs/pdm-ca.pem" }
```

`pc config set` accepts dotted keys and coerces scalar types
(`pc config set profiles.homelab.rate_limit.qps 10`). It rejects
`profiles.<name>.headers` and `profiles.<name>.header_refs` paths so header
values are never coerced (for example `00123` staying a string); use
`pc config header set` instead.

## Custom HTTP headers

Custom headers are sent on API requests, ticket login, and console websocket
upgrades. They are mainly useful when a reverse proxy in front of the Proxmox
API asks the client for extra headers.

A common case is a **Cloudflare Access service token** protecting the API:

```yaml
profiles:
  prod:
    provider: pve
    server: https://pve.example:8006
    auth:
      type: token
      token_id: "svc@pve!pc"
      secret_ref: "keyring://pve-cli/prod"
    header_refs:
      CF-Access-Client-Id: env:CF_ACCESS_CLIENT_ID
      CF-Access-Client-Secret: env:CF_ACCESS_CLIENT_SECRET
```

Only configure these headers when the proxy requires them from the client. If
`pc` connects to Proxmox directly, or the proxy/Access application does not
require a service token from clients, no custom headers are needed. When the
proxy does require them, send Cloudflare's `CF-Access-Client-Id` and
`CF-Access-Client-Secret` headers on every request, including ticket login.
For an interactive workstation, keep the secret in the OS keyring instead of
the environment (see `pc config header set` below).

Headers can be persisted as plaintext literals or as references:

- `headers` stores literal `Name: value` pairs in the config file.
- `header_refs` stores references resolved only when that header is actually
  sent: `env:NAME` reads an environment variable, and
  `keyring://service/key` reads the OS keyring. No secret value is written to
  the config file.

For example, a non-secret routing header can be literal while the service-token
secret lives in the keyring (references may point at any existing keyring entry
with `keyring://service/key`):

```yaml
profiles:
  homelab:
    headers:
      X-Proxy-Project: operations
    header_refs:
      CF-Access-Client-Id: env:CF_ACCESS_CLIENT_ID
      CF-Access-Client-Secret: keyring://pve-cli/cf-access-homelab
```

`pc config header set` can create these references for you. Omitting the value
reads it from stdin (or prompts without echo on a terminal) and stores it in the
OS keyring, writing only a `keyring://` reference to the config:

```bash
pc --profile prod config header set CF-Access-Client-Id --ref env:CF_ACCESS_CLIENT_ID
pc --profile prod config header set CF-Access-Client-Secret   # prompt/stdin -> OS keyring
printf '%s\n' "$CF_ACCESS_CLIENT_SECRET" | pc --profile prod config header set CF-Access-Client-Secret
```

Each keyring-backed `set` writes a fresh, randomly keyed OS keyring entry and
only switches the config reference to it after the config file is saved
successfully. If saving fails, the staged entry is removed and the previous
reference and value remain active. Different `PVE_CLI_CONFIG` files (and
endpoint changes) therefore never share or overwrite each other's generated
keyring entries. Updating or deleting a keyring-backed header removes only the
reference from the config; the previous OS keyring entry is left in place (so
other configs or manual references are not broken) and `pc` prints a note.
Remove obsolete entries with your OS keyring tool; no header command deletes
them automatically.

The same header name cannot appear in both `headers` and `header_refs`; setting
one replaces the other. References are resolved only for headers that will
actually be sent, so an overridden header reference is not dereferenced, a
locked keyring does not block a `--header`/`PVE_CLI_HEADERS` override, and
headers skipped for a different endpoint are never resolved. Resolved values
are validated like literal values; an empty resolved value is an error.

For a one-off or scripted override, repeat `--header` or set
`PVE_CLI_HEADERS` to newline-separated `Name: value` lines (blank lines are
ignored):

```bash
pc --header 'X-Proxy-Project: operations' --header 'X-Request-Source: pc' node list
PVE_CLI_HEADERS=$'X-Proxy-Project: operations\nX-Request-Source: pc' pc node list
```

Header precedence is profile `headers`/`header_refs` < `PVE_CLI_HEADERS` <
each `--header` flag. Names are case-insensitive; later sources replace earlier
values for the same name. Names must use RFC 7230 field-name characters. Values
cannot contain control bytes below `0x20` except HTAB (`0x09`), or DEL (`0x7f`);
printable bytes and obs-text are allowed. The client reserves `Authorization`,
`Proxy-Authorization`, `Cookie`, `Set-Cookie`, `CSRFPreventionToken`,
`Content-Length`, `Transfer-Encoding`, `Connection`, `Host`, `Content-Type`,
`Upgrade`, all `Sec-WebSocket-*` names, `Accept-Encoding` (setting it disables
Go's automatic gzip decompression), `Idempotency-Key`, and `X-Idempotency-Key`.

Persisted profile headers and header references are bound to that profile's
effective endpoint. Endpoint comparison uses each endpoint's own provider
defaults: omitted HTTP/HTTPS ports mean 80/443 for PVE/PDM, and PBS uses 8007.
If `--server`/`PVE_CLI_SERVER` or a provider change selects a different
endpoint, profile headers and header references are skipped and a warning is
printed; `PVE_CLI_HEADERS` and `--header` still apply. Changing a profile's
server or provider clears saved headers and header references when the
effective endpoint changes. Re-run `pc config header set` afterwards to bind
headers to the new endpoint.

Manage the selected profile's persisted headers with:

```bash
pc config header list                    # names only; values/refs hidden
pc config header list --show-values      # include persisted values or refs
pc config header list -o json            # machine-readable; add --show-values for values
pc config header list -o yaml
pc config header set 'X-Proxy-Project: operations'
pc config header set CF-Access-Client-Id --ref env:CF_ACCESS_CLIENT_ID
pc config header set CF-Access-Client-Secret  # prompt/stdin -> OS keyring
pc --context corp config header delete X-Proxy-Project
pc --context corp config header remove X-Proxy-Project  # alias
```

The commands honor `--profile`/`--context`, `PVE_CLI_PROFILE`/
`PVE_CLI_CONTEXT`, and `current_context`. `delete` (`remove` is an alias)
prompts before removing an existing header, accepts `-y`/`--yes` for scripts,
and succeeds without a prompt when the name is already absent. `list` prints
canonicalized names in sorted order without values, and tolerates
malformed/reserved legacy names. Pass `--show-values` to explicitly print
`Name: value` / `Name (ref): ref` lines, or to include `value`/`ref` fields in
`-o json`/`-o yaml` output. If a hand-edited entry is invalid or a name appears
in both `headers` and `header_refs`, `set` reports the entry and points to
`pc config header delete <name>`, which removes it without validating the rest
of the profile.

> **Security:** literal values in `headers` are stored in the config file in
> plaintext. `pc` warns on stderr when a sensitive-looking header (for example
> `CF-Access-Client-Secret` or `X-API-Key`) is supplied in plaintext via
> `--header`, `PVE_CLI_HEADERS`, `pc config header set`, or profile `headers`;
> prefer `header_refs` or `pc config header set <name>` with the value omitted.
> `pc config view` and aggregate `pc config get profiles.<name>` /
> `profiles.<name>.headers` hide every header value regardless of its name
> (while keeping header reference strings visible). Explicit leaf reads such
> as `pc config get profiles.<name>.headers.X-Proxy-Project` remain available
> for scripts. The app-managed config file is written with mode `0600`.

## Authentication

### API token (recommended)

Non-interactive and CSRF-free. Create one in **Datacenter → Permissions → API
Tokens**. Provide `token_id` (`user@realm!tokenname`) + secret.

### Ticket (user + password)

`pc` logs in via `/access/ticket`, caches the ticket (~2 h) and sends the CSRF
token on writes automatically. Set it up with `--user` (prompts for the password
and stores it in the keyring):

```bash
pc auth login https://pve1.example:8006 --user root@pam
```

…which writes:

```yaml
auth: { type: ticket, user: "root@pam", secret_ref: "keyring://pve-cli/home" }
```

The password is the profile "secret" (keyring/env/inline, as below). Provide it
non-interactively with `PVE_CLI_PASSWORD` (or `--password` at login).

#### Two-factor authentication (TOTP)

For a user with TFA enabled, `/access/ticket` first answers with a TFA
challenge; `pc` completes it with a second `/access/ticket` call carrying the
code. Give the code at login with `--otp <code>`, `--otp-ref env:NAME`, or
`PVE_CLI_OTP`; on a terminal it is prompted when the server asks for it. A
recovery key works as `--otp recovery:<key>`:

```bash
pc auth login https://pve1.example:8006 --user ops@pve --otp 123456
```

When a code is given (or stdin is a terminal), `auth login` performs the login
against the server: a wrong password or a rejected code fails with exit code 2
and saves nothing. A server that can't be reached only warns. Without a code
and without a terminal, login stays offline, as for non-TFA users.

The password alone can't produce a ticket for a TFA user, so the TFA-confirmed
ticket is cached in the OS keyring (entry `ticket:<provider>:<user>@<server>` under the
`pve-cli` service) and reused by later commands. A ticket older than 1 h is
renewed by passing it as the password, which keeps the TFA state and does not
ask for a code; a long-running command renews its in-memory ticket the same
way and updates the cache; if renewal hits a server error, the still-valid
ticket stays in use. If the server rejects a cached ticket on first use (e.g.
its auth key changed), the entry is dropped and the command logs in again
once.
`auth login` refuses a non-loopback `http://` server, and warns when a
recovery key is given on the command line. Proxmox tickets expire after 2 h, so after ~2 h without any
command the next one needs a new code: it prompts on a terminal, takes
`PVE_CLI_OTP` if set, and otherwise fails (exit 2) with a hint to re-run
`pc auth login --otp`. Without an OS keyring, nothing is cached and every
command needs `PVE_CLI_OTP` or a terminal prompt. `pc config test-auth` shows
the cached-ticket state on its `tfa:` line.

This is the PVE 7.2+/8/9 flow (`tfa-challenge` + `password=totp:<code>`). PDM
uses the same challenge shape (a `PDM:!tfa!…` ticket in the body), and `pc`
answers it the same way; it has been verified live against PVE only.

> **Note:** the auth *type* is selected only by a profile's `auth.type`
> (default `token`) — there is no `PVE_CLI_AUTH_TYPE` env var. So ticket auth
> needs a profile with `type: ticket`; `PVE_CLI_USER`/`PVE_CLI_PASSWORD` then
> supply the credentials. Env vars alone (no profile) always mean token auth.

## Secrets

The `secret_ref` field dereferences a secret instead of storing it in plaintext:

- `keyring://<service>/<key>` — OS keyring (Secret Service / Keychain / WinCred).
  `pc auth login` writes here by default.
- `env:NAME` — read from environment variable `NAME`.

A plaintext `secret:` is supported but warns on use. Headless machines without a
keyring fall back to env vars or an explicit `secret:`.

The secret source is chosen before anything is dereferenced: `--token-secret` >
`--token-secret-ref` > `PVE_CLI_PASSWORD`/`PVE_CLI_TOKEN_SECRET` > the profile's
`secret_ref`/`secret`. A locked or unavailable keyring therefore never blocks an
env/flag override. Prefer `--token-secret-ref env:NAME|keyring://…` over the
plaintext `--token-secret` (which leaks to shell history and `ps`, and warns).
`pc auth login` likewise takes `--token-secret-ref`/`--password-ref`, or `-` to
read the secret from stdin.

## Troubleshooting auth

When a command fails with a generic auth or connection error, run:

```bash
pc config test-auth            # resolve creds + one live authenticated request
pc config test-auth --offline  # resolution/keyring only, no network
```

It prints the resolved context/profile/provider/server, whether the secret
dereferenced (and from where — keyring, env, or inline), and the result of a
single authenticated request. This pinpoints the common failures: a locked or
absent OS keyring on a headless host, a missing `secret_ref`, or a wrong
token/fingerprint.

## Environment variables

| Variable | Overrides |
|---|---|
| `PVE_CLI_SERVER` | API base URL |
| `PVE_CLI_TOKEN_ID` / `PVE_CLI_TOKEN_SECRET` | token auth |
| `PVE_CLI_USER` / `PVE_CLI_PASSWORD` | ticket-auth credentials (type set via profile `auth.type: ticket`) |
| `PVE_CLI_OTP` | two-factor (TOTP) code for ticket auth, used when the server asks for one |
| `PVE_CLI_TLS_FINGERPRINT` | pinned SHA-256 fingerprint |
| `PVE_CLI_INSECURE` | disable TLS verification (`true`/`false`) |
| `PVE_CLI_HEADERS` | newline-separated custom HTTP `Name: value` headers |
| `PVE_CLI_OUTPUT` | default output format |
| `PVE_CLI_PROFILE` / `PVE_CLI_CONTEXT` | select profile/context |
| `PVE_CLI_CONFIG` | config file path |
| `PVE_CLI_COMPLETION_TIMEOUT` | live tab-completion API budget (Go duration, default `1.5s`) |

## TLS

In order of precedence: system CA → profile `ca_file` / `--cacert` →
**SHA-256 fingerprint pinning** (`tls.fingerprint` / `--tls-fingerprint` /
`PVE_CLI_TLS_FINGERPRINT`) → `--insecure` (opt-in, disables verification).
Fingerprint pinning is the recommended way to trust a self-signed cluster.

### Trust on first use (recommended)

When you run `pc auth login` against a server whose certificate isn't trusted by
your system (the usual case for a fresh Proxmox install), `pc` shows the cert's
SHA-256 fingerprint and offers to pin it into the profile:

```text
$ pc auth login https://pve1.example:8006 --token-id 'svc@pve!cli'

The server's certificate is not trusted by your system (self-signed?).
  SHA-256 fingerprint: sha256:06:05:62:…:9D
Trust and pin this fingerprint? [y/N]: y
[pc] pinned the server fingerprint for this profile.
```

A system-trusted (public-CA) certificate is detected and used as-is — no prompt.
In non-interactive mode `pc` never auto-pins; it prints the fingerprint so you
can re-run with `--fingerprint <value>` (or `--insecure`).

To fetch a node's fingerprint out of band instead:

```bash
ssh root@node "openssl x509 -in /etc/pve/local/pve-ssl.pem -noout -fingerprint -sha256"
```

## Selecting the backend (PVE, PDM or PBS)

Set `provider:` in the profile, or override per-invocation with `--provider
pve|pdm|pbs`. A `pbs` server URL without a port defaults to `:8007`. See
[providers.md](providers.md) for what differs between them.
