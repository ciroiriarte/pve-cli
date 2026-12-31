# Changelog

All notable changes to pve-cli. Format based on [Keep a Changelog](https://keepachangelog.com/);
versioning is [SemVer](https://semver.org). While on `0.x`, the CLI/config/`json`
surface may change between minor releases.

## [Unreleased]

## [0.20.0] - 2026-12-30 — API tokens for guest consoles

- **Added**: `pc vm console` and `pc ct console` accept API tokens. The server pc
  connects to needs qemu-server 9.1.7 (VMs) or pve-container 6.1.3 (containers);
  older ones refuse the login, and the error says so (#79).
- **Fixed**: a console connection error could print the short-lived console
  ticket, and a console could fail to open when the guest sent output right away.
- **Fixed**: `pc storage list --usage` showed storages on an offline node as
  available, with old figures, because PVE keeps returning them. The table now
  says `node offline`. json/yaml is unchanged.

## [0.19.0] - 2026-12-29 — clear stale VM locks

- **Added**: `pc vm unlock` clears a stale lock on a VM, like `qm unlock`. It asks
  first, and refuses while a task that may hold the lock is running or when the VM
  is hibernated. PVE only, with a root@pam password login; Proxmox accepts neither
  API tokens nor containers here (#77).
- **Fixed**: an unknown subcommand, such as `pc ct unlock`, printed the group's
  help and exited 0. It now fails with exit code 1 and suggests close matches.

## [0.18.0] - 2026-12-29 — cluster status, readable storage and Ceph tables

- **Changed (table/csv/value)**: `pc ceph health` prints a summary instead of
  nested data. `pc storage list --node` and `pc storage status` show readable
  sizes, a percentage and yes/no instead of raw bytes and 1/0. json/yaml is
  unchanged; scripts that read the old csv/value numbers should use it (#76).
- **Added**: `pc cluster status` shows quorum and each node's id, IP and online
  state (PVE) (#75).
- **Added**: `pc storage list --usage` shows how full each storage is across the
  cluster, with a shared storage listed once in the table (#76).
- **Added**: `pc ceph health --activity` adds client I/O and recovery progress to
  the table (#76).
- **Fixed**: `pc cluster check` called any node without cluster information
  "standalone". PVE replies the same way for a cluster member that started while
  corosync was down, so the text now names both cases. The check still returns ok.
- **Fixed**: `--sort` compared numbers, sizes, percentages and durations as text,
  so 9.0% sorted above 80.0%. It now sorts them by value, and puts
  empty cells last in both directions.

## [0.17.0] - 2026-12-29 — running tasks, guest locks and container console

- **Changed (json/yaml)**: `pc task list` on PVE and PDM now reports `status` as
  `running`/`stopped` with the result in `exitstatus`, as `pc task show` does.
  Before, `status` held the result (`OK` or the error) and `exitstatus` was
  empty. The table also has an `id` column with the guest id (#71).
- **Added**: `pc vm list`, `ct list` and `guest list` show locked guests: a `lock`
  field in json/yaml, and a `lock` column when a listed guest is locked. PVE
  only; PDM's inventory doesn't report locks (#74).
- **Fixed**: `pc task list` left out running tasks on PVE, so an empty list could
  pass for "nothing is running". It now lists them, and adds `--running` and
  `--vmid` (PVE; `--running` also on PBS). PDM can't filter for running tasks, so
  both flags are refused there (#71).
- **Fixed**: `pc ct console` sent a `serial` parameter that PVE's container
  endpoint rejects. `--serial` is now refused for containers (#72).
- **Fixed**: the error for a locked guest no longer claims that the task is
  active; the lock may be left over from an earlier task (#73).
- **Docs**: `pc cluster check --help` and the cookbook describe Proxmox bug 8412:
  PVE can intermittently still say "quorate" after quorum was lost, so the
  `quorum` check may show `warn` or `ok` instead of `crit` (#78).

## [0.16.2] - 2026-12-28 — Go 1.26.12 security update and Nix flake

- **Security**: build CI and release binaries with Go **1.26.12** (was 1.26.11)
  and bump `golang.org/x/net` to v0.64.0 (was v0.63.0). This fixes advisories
  GO-2026-7049, GO-2026-7051 and GO-2026-7052 (`net/http`), flagged by the
  `govulncheck` CI gate.
- **Added**: a Nix flake with a package, an overlay and a dev shell, for Linux
  (x86_64, aarch64) and Apple Silicon macOS. Run it with
  `nix run github:ciroiriarte/pve-cli`. Support is best-effort, and Nix builds
  report `unstable-<commit>` instead of the release version (#66).

## [0.16.1] - 2026-11-26 — node evacuate halt and capacity docs fixes

- **Fixed**: `pc node evacuate` now stops starting migrations when a migrate
  request gets no usable answer: the connection drops after the request was
  sent, a gateway answers 502/503/504 (or pveproxy 595/596), or PVE answers success
  without a readable task id. PVE may already be migrating that guest, so it is
  reported `unknown` (with a `pc task list --node <node>` hint) and the guests
  not yet started are reported `not-attempted`, as for a migration whose task
  status can't be read. Before, it was reported `failed` and the remaining
  migrations still started. An error answer from PVE itself (the migration was
  refused) is still `failed` and the run continues.
- **Fixed (docs)**: the `pc node evacuate` help and the 0.16.0 entry said the
  plan never exceeds `--max-mem-pct`/`--vcpu-ratio` and that `--target` is
  always capacity-checked. Those limits apply to running guests only; stopped
  guests moved with `--all` use no RAM until started and are placed without a
  capacity check. The help and the 0.16.0 entry now say so.

## [0.16.0] - 2026-11-26 — PBS provider, TOTP, node evacuate & cluster check

- **Changed**: building pve-cli now requires **Go 1.26** (`go.mod` declares
  `go 1.26.0`, up from 1.22). OBS packages build with Go 1.26 or later on every
  target: Debian 13 and Ubuntu 24.04 use `golang-1.26-go` (from
  `Debian:13/backports` and `Ubuntu:24.04/universe-update`), Leap 15.6 uses
  `devel:languages:go`. Prebuilt binaries and packages are unaffected at
  runtime (#46).
- **Security**: `golang.org/x/net` bumped from v0.35.0 to v0.63.0 (with
  `golang.org/x/sys` v0.50.0 and `golang.org/x/term` v0.48.0). This clears
  every advisory govulncheck reported against them, none of which reached
  `pc`: GO-2025-3503, GO-2025-3595, GO-2026-4440, GO-2026-4441, GO-2026-4918,
  GO-2026-5024 (x/sys), GO-2026-5025 to 5030, GO-2026-5942, GO-2026-6603,
  6610, 6611, 6612, 6617, GO-2026-6860 and GO-2026-6866 (#46).
- **Added**: `pc node evacuate <node>` migrates the guests off a node for
  maintenance (#21). It moves running guests by default, or all guests with
  `--all`. Destinations are planned greedily, largest guest first, onto the
  online node with the most memory headroom. A running guest is never placed
  past `--max-mem-pct` (default 90) of a node's RAM, or `--vcpu-ratio`
  allocated vCPUs per logical CPU (thread) when that flag is set; stopped
  guests (`--all`) are placed after them without a capacity check (corrected
  after release). `--target` forces a single destination, with running guests
  still capacity-checked unless `--force`. Running VMs are
  live-migrated (with `--with-local-disks` when they have attached local disks)
  and running containers use restart migration (`--restart-timeout`).
  Migrations run one at a time, or up to 8 at once with `--parallel`, and each
  task is polled. If a started migration's wait ends without a final task
  status (`--wait-timeout`, a status-poll error, cancellation), that guest is
  reported as `unknown` because it may still be migrating. No further
  migration starts, and the rest are reported as `not-attempted`.
  Destinations are limited to the nodes the qemu/LXC migrate preconditions
  allow (storage, mappings, HA affinity), the nodes where a container's
  storages are enabled, and a running replicated VM's replication targets.
  Guests that can't move are skipped and reported: HA-managed guests, VMs with
  unmapped local devices, mapped devices that can't live-migrate, a local
  CD-ROM ISO, (running) local disks without `--with-local-disks`, or local
  disks on a storage without content `images`, containers with active local
  bind/device mount points or a volume on a storage without content `rootdir`,
  guests with no allowed destination or not enough capacity, guests listed
  as stopped whose live power state (from the source node's guest lists)
  can't be confirmed, locked guests and templates. `--dry-run`
  prints the plan, which `-o json` emits as an array of objects (`vmid`,
  `name`, `kind`, `status`, `from`, `to`, `mode`, `maxmem`, `skip`, `reason`;
  after a real run also `result`, `error` and `upid`). The command asks for
  confirmation (`--yes` skips it). It exits 5 if any migration failed or ended `unknown`/`not-attempted`, or 6 if
  any guest other than a template could not be moved. PVE only.
- **Added**: live-API tab completion. Shell completion now suggests guest
  vmids (described by name) and names for `pc vm|ct|guest <verb>` (filtered by
  kind, `--node` and the effective remote: `--remote`, else the context's
  `remote:`), vmids only for `--vmid` (including comma lists), online node
  names for `--node`/`--target-node` (local or group-level flags) and
  `<node>`, PDM remote ids for `--remote` and `pc remote … <id>`, and PVE
  storage ids for `--storage`/`<storage>`. It is wired centrally from
  argument/flag names; unknown arguments keep file completion. Config,
  keyring, cache and API access are all bounded by a 1.5s timeout
  (`PVE_CLI_COMPLETION_TIMEOUT`); it never prompts or prints, yields nothing
  when the backend is unreachable, and never contacts an insecure (unverified,
  unpinned) backend; with ticket auth it never logs in or sends a TOTP code,
  only reusing (or renewing) a cached ticket. Results are cached for 45s per
  backend identity in the user cache dir (`$XDG_CACHE_HOME` or `~/.cache`;
  `~/Library/Caches` on macOS), trusting only 0600 files you own in a 0700
  directory you own.
  Tag-name completion now uses the same bounded, cached path. See *Shell
  completion* in `docs/install.md` (#23).
- **Added**: `pc cluster check` — one health verdict for a PVE cluster or
  standalone node: quorum and offline nodes (standalone is ok), storage usage
  (`--storage-warn`/`--storage-crit`, default 80/90%; disabled storages ignored,
  shared storage counted once, unavailable storage warns), tasks that ended
  with a failure within `--since` (default 24h, every online node's task list,
  paged), HA resources in error/fence/freeze/recovery plus a dead HA
  manager/LRM, Ceph health (skipped only when no online node has Ceph), and
  per-node CPU/memory pressure. Each check is ok/warn/crit/skip/error: crit is
  an observed problem, warn is degraded or partially observed (gaps such as
  missing `Sys.Audit` or a truncated task list are `incomplete: …` warn
  items), error means the check could not grade anything. A failed API read
  degrades only its own check, except a connection failure after the API has
  answered: every later API read is then skipped without a request, so checks
  that still need one error, while checks grade whatever data they already
  have. `-o json` emits `{"status", "checks": [{"name",
  "status", "detail", "items"}]}`. New exit codes for monitoring: `7` warn or
  any errored check, `8` crit; `--fail-on crit` ignores warnings but never an
  errored check. A rejected token (at any point), an API unreachable before
  it first answers (any HTTP response counts), or every check failing prints
  no report and exits with the underlying error's usual code (2 auth, 3
  not found, 4 unreachable, …). `--check`/`--skip` select
  checks. Needs `Sys.Audit` and
  `Datastore.Audit` (e.g. PVEAuditor). PVE-only; refused on PDM with the
  provider named (#22).
- **Added**: Proxmox Backup Server as a third backend, `provider: pbs` (#19).
  Token auth (`PBSAPIToken=<id>:<secret>`), ticket auth (`PBSAuthCookie` +
  CSRF), TOFU fingerprint pinning, `pc auth login --provider pbs` and
  `pc config test-auth` all work against PBS. A port-less pbs server URL
  defaults to 8007. New `pc datastore` tree (PBS-only): `list`, `show`,
  `status [store]`, `namespace list`, `group list`, `snapshot list` (`--ns`,
  `--group`), `gc status`/`gc start`, `prune` (`--keep-*`, confirm-gated,
  `--dry-run`), `verify start` and `job list` (prune/verify/sync). `pc task`
  works with PBS tasks, and `pc raw`/`pc api` walk an embedded PBS schema.
  Commands that don't apply to PBS (guests, nodes, storage, remotes, …) are
  refused up front with an error naming the current provider, and
  `pc datastore` is refused on pve/pdm. The PDM-proxied `pc pbs` is unchanged.
  `protocol.ParseUPID` now understands the PBS UPID layout (extra task-id
  field), and the schema parser flattens `allOf` parameter sets, so
  `pc raw … --help` lists every PBS parameter. On `prune` and `verify start`,
  `--set` refuses keys that have a dedicated flag (`dry-run`, `ns`,
  `backup-type`/`backup-id`, `keep-*`, …), so the confirmation always matches
  the request. Provider names are now case-insensitive (`provider: PBS`), and
  backend-agnostic commands (`version`, `config`, `context`, `auth`, `plugin`,
  `task`, `raw`, `api`) are never refused by the provider gate. `datastore job
  list` requests `sync-direction=all`, so push sync jobs are listed too (PBS
  defaults to pull); on PBS < 3.3, which has no push sync and rejects the
  parameter, it retries without it. A PBS ticket login (`pc auth login
  --provider pbs --user … --otp`) caches and replays the ticket as
  `PBSAuthCookie`, the same as the runtime client.
- **Changed (json output)**: a task handle printed for a plain UPID now reports
  the provider that returned it in `backend` (`pbs` on PBS; `pdm` for a PDM
  task without a remote, where it used to say `pve`). PDM-proxied
  `pve:<remote>!UPID:…` handles are unchanged (#19).
- **Fixed**: key/value and generic list tables printed large integers in
  exponent notation (`1.4420443136e+10`); they now print plain integers, as
  column-projected lists already did (table output only; json unchanged) (#19).
- **Added**: two-factor (TOTP) support for ticket auth (#18). `pc auth login
  --user` takes `--otp <code>`, `--otp-ref env:NAME|keyring://…`, or
  `PVE_CLI_OTP`, and prompts for the code on a terminal when the server answers
  with a TFA challenge; `--otp recovery:<key>` uses a recovery key. With a code
  given or on a terminal, `auth login` now verifies the ticket login, so a wrong
  password or code fails (exit 2) without saving the profile. The TFA-confirmed
  ticket is cached in the OS keyring (one entry per provider, user and server:
  `ticket:<provider>:<user>@<server>`) and renewed once it is an hour old (by
  later commands, and in memory by a long-running one), so commands don't need
  a code until it lapses (~2h idle); then they prompt on a terminal, use
  `PVE_CLI_OTP`, or fail with exit 2 and a hint to re-run `pc auth login --otp`.
  A server error during renewal keeps the still-valid ticket. A cached ticket
  the server rejects on first use is dropped and the command logs in again once
  (not for 401s from the auth endpoints themselves, e.g. `pc raw` on
  `/access/ticket`). `pc config test-auth` reports the cached-ticket state.
  `auth login` now refuses a non-loopback `http://` server before sending
  anything, and warns when a recovery key is passed on argv. A rejected ticket
  login is now an auth error (exit 2) and is not retried; a 5xx during login is
  retried for read (GET) requests only, like other transient errors. Its
  message no longer includes server-provided text.
- **Added**: snapshot retention / auto-rotation (#24). `pc vm|ct|guest snapshot
  create <id> --keep N [--label L]` takes a pc-managed snapshot named
  `pc-<label>-YYYYMMDD-HHMMSS` (UTC; default label `auto`) with the ownership
  marker `[pc-rotate:<label>]` appended to its description, waits for it, then
  deletes that label's managed snapshots beyond the newest N, oldest first. The
  new snapshot counts toward N and is never pruned. `pc vm|ct|guest snapshot
  rotate <id> --keep N` is the cron-friendly verb (create + prune;
  `--no-create` prunes only, `--dry-run` changes nothing and never prompts).
  A snapshot is managed only if it has both the label's exact name pattern and
  the marker as the last token of its description; snapshots without the
  marker (hand-made ones, even if named like `pc-auto-…`, snapshots made
  without `--keep`, other labels) are never touched, and removing the marker
  unmanages a snapshot. Deletions are planned first and confirm-gated, naming
  the guest and node, before anything is created (`-y/--yes` for cron; no
  prompt when nothing is to be deleted). Each deletion is reported on stderr,
  and `-o json` emits a summary object (`created`, `kept`, `deleted`, `failed`,
  `not_attempted`). A failed create, including a task ending with `WARNINGS`,
  prunes nothing; a delete that hits `--wait-timeout` (which does not cancel
  the PVE task) stops the remaining deletions, also when the final task-status
  poll fails after the deadline (e.g. exhausted transport retries). Task waits
  in general now report such a failure as a timeout (the error wraps the
  context deadline as well as the poll error, so exit codes are unchanged).
  `snapshot create` also gains `--description`, `--vmstate` (VMs only) and
  `--wait-timeout`, its name is optional with `--keep`, and `pc guest snapshot
  …` is now available (type-agnostic, like the other `guest` verbs).
- **Security**: GitHub Actions in `ci.yml` and `release.yml` (`actions/checkout`,
  `actions/setup-go`, `goreleaser/goreleaser-action`) are pinned to full commit
  SHAs instead of mutable tags, and Dependabot (`github-actions`, weekly) keeps
  the pins current (#45).

## [0.15.0] - 2026-11-25 — PDM token auth, json contract & hardening

- **Changed (json/yaml output)**: `pc node show` and `pc remote show` now emit a
  JSON/YAML **object** instead of a one-element array, matching the documented
  contract for singular reads (#35). Scripts using `jq '.[0]…'` must drop the
  `.[0]`. Also, yaml keys now match the json keys for every typed object
  (nodes, remotes, guests, storages, snapshots, tags, tag style, tasks),
  including in `list` output. Renamed yaml keys: Node `name`→`node`, Storage
  `name`→`storage`, Remote `web`→`web-url`, snapshot `ageseconds`→
  `age_seconds`, tag style `casesensitive`→`case_sensitive` and
  `colormap`→`color_map`. Zero-valued fields are now omitted in yaml, matching
  json's `omitempty`.
- **Changed (json output)**: the task handle that every task-producing
  mutation (guest lifecycle, snapshot, storage incl. upload, ceph, sdn, node
  network, firewall, tags, access, PDM remote/server ops, …) prints with
  `--no-wait` or `-o json|yaml` now uses lowercase keys — `backend`, `node`,
  `upid`, `remote` (PDM only, omitted when empty), `display` — matching
  `pc task show`. They were the Go field names (`Backend`, `Node`, `UPID`, …)
  in json (#47). Scripts must read `.upid` instead of `.UPID`, e.g.
  `pc vm start 100 --no-wait -o json | jq -r .upid | xargs pc task wait`.
- **Fixed**: `pc storage content upload --checksum` always failed against a real
  PVE (`broken pipe`, nothing uploaded): the multipart body sent `checksum`
  before `checksum-algorithm`, and pveproxy's parser requires the opposite
  order. The fields are now sent in PVE's order (#28, reported by @inistor).
  `--checksum-algorithm` without `--checksum` is now rejected instead of being
  silently ignored.
- **Fixed**: `pc <vm> cloudinit --dump` and the `pc storage prune-backups`
  preview sent their query string inside the request path (escaped to `%3F`),
  so they hit a non-existent endpoint; the query is now sent as real query
  parameters (#29).
- **Fixed**: `pc access token create` now prints the created token, including
  the one-time secret `value` (native object for `-o json/yaml`); it was
  silently dropped, leaving an unusable token (#31).
- **Fixed**: mutations no longer report success on a malformed response. Only
  an explicit `data: null`/`""` means synchronous success; an empty body, an
  envelope without `data`, or an unparsable task id (bare, or PDM-prefixed
  `pve:<remote>!UPID:…` including an empty remote or unknown prefix) is an
  error, and any other payload is rendered instead of discarded (#32). The
  same handling now applies to `storage content upload`. Commands that now
  print output include `vm agent …` (the agent's `result` is unwrapped; empty results print
  nothing, `fstrim` shows a per-path table), `subscription key add`, and
  `access token create`.
- **Fixed**: `pc vm agent shutdown`, `move-disk --delete`, `ct move-volume
  --delete` and `access acl set --delete` are now confirm-gated (`-y/--yes` to
  skip), with prompts that name the target (#36).
- **Fixed**: PDM wrong-remote guard hardening (#37):
  - Single-guest resolution no longer trusts an incomplete inventory. If any
    remote's `/resources/list` entry reports an error, an unscoped lookup (by
    vmid or name) is refused (exit 4) naming the failed remotes and pointing at
    `--remote`, since the vmid might also live on the unreachable remote. A
    `--remote`-scoped lookup only fails if that remote errored.
  - `guest list` / `node list` keep working but warn about failed remotes on
    stderr instead of silently dropping them.
  - The context's `remote:` is now honored as the default for single-guest
    commands (`--remote` > context `remote:` > none) and for `snapshot
    list`/`prune`; it was documented but ignored. It is ignored on `provider:
    pve`, and `guest list` / `node list` are not filtered by it. A
    remote-filtered `snapshot list`/`prune` fails (exit 4) if that remote's
    inventory is unavailable, rather than returning nothing.
  - On PDM, `--node` no longer skips guest resolution: the guest is resolved
    (scoped to the remote when one is known) and `--node` must match its node,
    so a mutation can't be sent to an unverified or wrong remote.
  - `backup create` and `firewall --vmid` build PVE node paths and are now
    refused up front on PDM instead of resolving the guest across remotes.
- **Security**: config directory/file permissions are now enforced on existing
  paths too (#33). The `0700`/`0600` hardening from 0.14.3 only applied when the
  path was newly created, so upgraded installs kept a `0755` dir and a `0644`
  `config.yaml` (which may hold an inline credential). Every config write now
  produces a `0600` file, and tightens the directory to `0700` at the default
  location (a `PVE_CLI_CONFIG` override leaves its user-managed directory
  alone). Writes go through a `0600` temp file + fsync + atomic rename onto the
  symlink-resolved target, so a symlinked config stays a symlink and a crash
  can't leave a truncated file; a dangling config symlink is now an error
  rather than being replaced. Because the file is replaced, the config
  directory must be writable, and hardlinks, owner, ACLs and xattrs of the old
  file are not preserved (e.g. `sudo pc config set` on a user's config).
- **Security**: credentials no longer have to be passed in plaintext on argv
  (#39). `pc auth login` takes `--token-secret-ref`/`--password-ref`
  (`env:NAME|keyring://service/key`) and accepts `-` for stdin on
  `--token-secret`/`--password`, keeping the prompt when omitted. A new global
  `--token-secret-ref` complements the global `--token-secret`. A plaintext argv
  secret still works but prints the same stderr warning as the other secret
  flags (on every command, including provider-free ones like
  `config test-auth --offline`). An empty login secret (e.g. blank stdin) is
  rejected instead of being saved.
- **Fixed**: an unavailable/locked keyring no longer blocks a valid
  `PVE_CLI_TOKEN_SECRET`/`PVE_CLI_PASSWORD` or `--token-secret` override (#34).
  The winning secret source is decided first (flag > flag ref > env > profile)
  and the profile's `secret_ref` is dereferenced only when nothing higher is set.
  `pc config test-auth` now reports that winning source (flag, flag ref, env
  var, or profile) instead of always naming the profile's.
- **Fixed**: token auth against Proxmox Datacenter Manager now sends
  `Authorization: PDMAPIToken=<tokenid>:<secret>` (colon separator) instead of
  the PVE `PVEAPIToken=<tokenid>=<secret>` form; PVE is unchanged (#30).
- **Security**: TLS hardening (#38):
  - A configured `--tls-fingerprint` pin now always wins over `--insecure`;
    previously insecure silently ignored the pin. A profile with `insecure`
    plus a stale fingerprint used to work and now fails with a pin mismatch;
    fix or remove the stale fingerprint.
  - `--insecure=false` now overrides a profile/env `insecure: true`.
  - Sending credentials with verification disabled (insecure, no pin) prints a
    one-line warning to stderr, once per process.
  - The API and ticket-login clients refuse HTTP redirects, so an https→http
    redirect can't leak the token in clear and a 307/308 can't replay the
    login password to another target.
- **Security**: build CI and release binaries with Go **1.26.11** (was 1.26.6),
  which fixes standard-library advisory GO-2026-6859 (`net/http`) flagged by
  the `govulncheck` CI gate.
- **Security**: bump `github.com/gorilla/websocket` (console transport) to the
  upstream fix commit for GO-2026-6278 (no tagged release carries it yet). The
  fix pulls in `golang.org/x/net`, pinned at v0.35.0, the newest release that
  still builds with Go 1.22 (the OBS distro floor).

## [0.14.3] - 2026-09-06 — security assessment fixes

- **Security**: fixes from a static security assessment (govulncheck + gosec +
  manual review):
  - Build the release/CI binaries with a supported Go toolchain (**1.26.6**,
    was the out-of-support 1.22) so shipped binaries no longer carry unpatched
    standard-library CVEs; a `govulncheck` gate was added to CI to catch future
    toolchain/dependency drift.
  - The config directory is now created `0700` (it holds the `0600` credential
    file), instead of `0755`.
  - The TLS fingerprint-pinning path disables session resumption so the pin
    verifier runs on every handshake (defense-in-depth).
  - Confirmed clean: no secrets in the tree or across git history.

## [0.14.2] - 2026-09-06 — review hardening

- **Fixed**: repo-wide bug-hunt hardening (multi-model review), verified live:
  - `pc <vm|ct> unlink` is now confirm-gated (it detaches disks, and `--force`
    deletes the disk image — data loss); it was the one destructive verb without
    a gate.
  - **The client refuses to send credentials over plaintext `http://`** to a
    non-loopback host — tokens and ticket passwords would otherwise travel in the
    clear. Loopback http stays allowed for SSH tunnels and tests. Covers both
    token and ticket auth.
  - Secrets kept off argv: `pc <vm|ct> agent set-password` gains
    `--password-ref env:…|keyring://…` / `--password -` (stdin) / TTY prompt, and
    `pc remote add|update` gains `--token-ref` / `--token -` — a plaintext
    `--password`/`--token` now warns.
  - Removed pre-`url.PathEscape` on realm/interface/snapshot API paths that could
    double-encode (`%2F`→`%252F`); standardized on the transport's encode-once
    convention.
  - `ParseUPID` rejects structurally-empty UPIDs (empty node/type).

## [0.14.1] - 2026-09-06 — node network & realm fixes

- **Fixed**: post-0.14.0 hardening of the new `node network` and `access realm`
  commands (multi-model review):
  - `node network update` now sends the interface's `type` (PVE's PUT requires
    it — a partial edit like `--mtu 9000` previously 400'd) by reading it from
    the interface, and drops the unsupported `--digest` flag.
  - `access realm update` no longer offers `--username-claim` (PVE's realm PUT
    rejects it; it is create-only).
  - `--set type=…` now actually forces an uncurated interface type on
    `node network create` (the required-`--type` check ran first and blocked it).
  - `--bond-mode` on a non-bond interface is rejected client-side like `--slaves`.
  - Interactive secret prompts (`promptSecret`, used by realm client-key and
    `auth login`) no longer echo the secret to the terminal, and no longer strip
    intentional leading/trailing whitespace from a piped secret.
  - Interactive prompts gate on stdin being a TTY (`isInputTTY`) instead of
    stdout, so `pc … > file` still prompts and a piped/closed stdin can't hang.
  - `node network apply` only prints the "connection may have dropped" advisory
    on an actual transport error, not on a 4xx/5xx or task failure.
  - `access realm show` path-escapes the realm name; an explicit `list <node>`
    subcommand lists a node whose hostname collides with a verb; `show` no longer
    panics when a guest's config API returns null.

## [0.14.0] - 2026-09-06 — node network & auth realms

- **Added**: `pc node network` interface management — `create`/`update`/`delete`/
  `show`, plus `apply` (reload) and `revert` (discard staged changes) — replacing
  the `pc api` escape hatch for day-0 host networking. Create/update promote the
  common fields as first-class flags (`--type`, `--cidr`, `--gateway`,
  `--bond-mode`, `--slaves`, `--bridge-ports`, `--vlan-aware`, `--vids`,
  `--autostart`, `--mtu`, `--comment`) and keep `--set` as the escape hatch;
  `--slaves`/`--bridge-ports` accept a comma-separated or repeated list and are
  sent in PVE's space-separated form. Changes stage into
  `/etc/network/interfaces.new` (a TTY nudge points at `apply`); `apply`/`revert`/
  `delete` are confirm-gated and `apply` warns it may drop the active session.
  Writes are PVE-only. (#26)
- **Added**: `pc access realm create` (alias `add`) / `update` / `delete` / `show`
  for PVE authentication realms, with OIDC fields promoted as flags
  (`--type`, `--issuer-url`, `--client-id`, `--username-claim`, `--autocreate`,
  `--default`). The client secret can be resolved off-argv via
  `--client-key-ref env:NAME|keyring://service/key`, read from stdin with
  `--client-key -`, or prompted on a TTY; a plaintext `--client-key` warns. Writes
  are PVE-only (on PDM, use `pc server realm`). (#26)
- **Fixed**: `pc <vm|ct|guest> show` no longer flattens `/status/current` into
  the config namespace, where the runtime `cpu` utilization float leaked into (or
  silently shadowed) the config `cpu` model string — same for `balloon`
  (config MiB vs status bytes). Live status now nests under a dedicated `status`
  key, so `.cpu` is unambiguously the config model and `.status.cpu` the
  utilization. This changes the `show` `json`/`yaml` shape. (#27)

## [0.13.1] - 2026-07-28 — version flag

- **Added**: `pc --version` prints the build version on request, matching the
  existing build metadata used by the `pc version` command.

## [0.13.0] - 2026-06-30 — tag colors

- **Added**: `pc tag color` and `pc tag style` — manage the datacenter
  **`tag-style`** option so tag chips render with deterministic colors instead of
  Proxmox's auto-derived (name-hashed) ones. `tag color set <tag> <bg> [text]`
  (6-hex, `#` optional), `color list`, `color rm`, `color clear`; `style show`
  and `style set --shape|--ordering|--case-sensitive` for chip shape/ordering,
  plus `style clear` to drop the whole option. All edits are read-modify-write on
  the single property string so colors and shape survive each other; writes are
  confirm-gated (`-y/--yes`) and PVE-only (the `tag-style` GET returns a parsed
  object while the PUT takes a property string — both forms handled on read).
  (#25)

## [0.12.0] — snapshots and tags

Two new cluster-wide management groups, reviewed by a multi-model pass
(Codex + Antigravity) and live-verified on both backends — PVE (9.1 node)
and PDM (live fleet, 4 remotes).

- **Added**: `pc snapshot` — cluster-wide snapshot management on top of the
  per-guest verbs. `pc snapshot list` aggregates every guest's snapshots in one
  view (vmid/guest/kind/node/snapshot/age); `pc snapshot prune --older-than 30d`
  (or `--before <date>`) bulk-deletes stale snapshots, scoped by
  `--node`/`--vmid`/`--remote`. Previews matches first, `--dry-run` to preview
  only, confirm-gated with `-y/--yes` (cron-friendly).
- **Added**: `pc <vm|ct|guest> tag` — first-class guest tagging
  (`list`/`add`/`rm`/`set`/`clear`); `add`/`rm` are read-modify-write so a single
  tag changes without clobbering the rest. Writes carry the config `digest`
  (optimistic locking).
- **Added**: `--tag` filter on every guest `list` (comma-separated or repeatable,
  matches any) plus a `tags` column shown only when guests are tagged.
- **Added**: `pc tag` cluster group — `list` (distinct tags + counts,
  `--show-guests`), bulk `add`/`rm`/`clear` (require a `--all`/`--vmid`/`--node`/
  `--has-tag` selector), `rename <old> <new>`, and `export`/`import` for JSON
  backup-restore. `import` verifies the live name/kind against the backup and
  skips recycled vmids unless `--force`. Bulk/import preview, `--dry-run`, and
  confirm-gate like snapshot prune.
- **Added**: shell completion of existing tag names on tag flags/arguments.
- **Behavior**: tag/snapshot **reads** work on PVE and PDM; tag **writes** are
  PVE-only (PDM has no config-write API) and refuse fast with a clear message.

## [0.11.2] — address guests by name
- **Added**: single-guest commands accept a guest **name** as well as a vmid
  (`pc vm start web-01`, `pc guest console db-02`). A non-numeric argument is
  resolved against the cluster (scoped by kind/`--node`/`--remote`); a name
  shared by multiple guests is a clear conflict that lists the vmids.

## [0.11.1] — storage upload
- **Added**: `pc storage content upload <storage> <file>` — uploads ISOs,
  container templates, or snippets via the multipart storage API (content type
  auto-detected from the extension, optional `--checksum`). Streams the file with
  a computed `Content-Length` (pveproxy rejects chunked encoding) so multi-GB
  images don't buffer in memory; task-polled like other mutations. Verified live
  (upload → list → delete).
- **Build**: `make check` / `make fmtcheck` mirror CI's gofmt gate locally so
  formatting can't slip into a red CI run.

## [0.11.0] — UX review: command clarity, safety, and onboarding

A sweep driven by a multi-model UX/interface review of the command surface
(16 findings, all live-verified — PVE on a 9.1 node, PDM against a live fleet).

- **Added**: `pc guest` is no longer list-only — it gained type-agnostic
  lifecycle verbs (`show`, `status`, `start`, `stop`, `shutdown`, `reboot`,
  `suspend`, `resume`, `console`). Because Proxmox shares one id namespace, a
  vmid is unambiguous, so `pc guest start 100` resolves whether 100 is a VM or a
  container and routes accordingly — no need to know the type up front.
- **Added**: trust-on-first-use TLS pinning in `pc auth login` — an untrusted
  (self-signed) server cert is shown by SHA-256 fingerprint and pinned into the
  profile on confirmation, replacing the manual `openssl`-over-SSH dance.
- **Added**: ticket (user/password) auth via `pc auth login --user <user@realm>`
  (mutually exclusive with `--token-id`); the password is stored in the keyring.
- **Added**: `pc config test-auth` — diagnoses credential resolution, keyring
  reachability, and connectivity (one authenticated request; `--offline` to skip)
  for the opaque auth failures common on headless hosts.
- **Added**: first-class flags on create commands — `backup job create`
  (`--storage/--schedule/--mode/--vmid/--all/--enabled`) and `sdn`
  (`--bridge/--tag/--alias/--gateway/--snat`); `--set key=value` stays as the
  escape hatch and still overrides.
- **Added**: `--help` now shows an `Active backend: <provider> (context, server)`
  footer, and a one-time shell-completion tip prints after `pc auth login`.
- **Changed**: `pc vm/ct show` is now a full snapshot (config **merged with**
  live status); `config` is the raw config only (`--set` to modify); `status` is
  runtime fields only — three previously-overlapping commands now have distinct
  roles.
- **Changed**: hierarchical noun-verb commands for the PDM subtrees —
  `remote cluster status`, `remote node status|network|storage`,
  `remote updates list`, `auto-install prepared show|delete`,
  `resources location info`. The old hyphenated names keep working as hidden
  aliases.
- **Changed**: `delete` is the canonical destructive verb (`pc remote delete`;
  `remove`/`rm` remain as aliases).
- **Changed**: `--node` is now optional on cluster-wide reads (`ceph
  health/osd list/pool list/config`, `storage status`, `backup list`) — they
  auto-resolve an online node. Writes still require an explicit `--node`.
- **Changed**: the table-only flags (`--column`/`--sort`/`--no-headers`) are
  hidden from help on non-tabular commands (they still work everywhere); only
  `--format` is shown universally.
- **Changed**: provider-mismatch errors now name the active provider.
- **Fixed**: `pc vm/ct show|status|config -o json` emitted an array of
  `{key,value}` pairs instead of a native object, so `jq '.cores'` failed. They
  now emit a native object, restoring the documented json scripting contract.
- **Fixed/Safety**: previously-ungated disruptive operations now confirm
  (respecting `-y/--yes`): `sdn apply`, `ceph osd in/out`, and any non-GET method
  on the `raw`/`api` escape hatches (a buried `--method DELETE` no longer mutates
  silently).

> **0.x surface change:** the json-shape fix and the `show`/`config`/`status`
> role split change those commands' output — scripts should target the
> documented `json`/`yaml` contract.

## [0.10.3] — PDM proxy-boundary guard + docs refresh
- **Fixed**: guest extras that PDM's proxy doesn't expose (agent, cloud-init,
  resize, move-disk/volume, unlink, sendkey, template, reset) now refuse cleanly
  on the PDM provider instead of surfacing a raw `404 Path not found`. (PDM
  proxies status/config/snapshot/migrate/pending/rrddata/firewall/power only —
  confirmed live; the guest agent is not proxied, so cross-cluster OS/IP detail
  needs a direct PVE connection.)
- **Docs**: added [docs/cookbook.md](docs/cookbook.md) — day-to-day recipes
  (lifecycle, disks/cloud-init, snapshots/backups, agent, storage/pools/HA,
  firewall/SDN/Ceph, PDM fleet, and report scripts) to keep the README light.
  Refreshed the README (Status, Commands), `providers.md`, and `configuration.md`
  to match the current surface: both backends live-verified, the full curated
  command set, the PDM proxy boundary, and the ticket-auth-needs-a-profile note.

## [0.10.2] — release pipeline working
- **Fixed**: the `before` hook generated man/completions into `dist/` —
  goreleaser's own output dir — so `goreleaser release` aborted with
  `dist is not empty`. Generated docs now go to `gendocs-out/`. With this and
  the v0.10.1 fix, the `release` workflow finally publishes artifacts (static
  binaries + `.deb`/`.rpm` + archives) — the first working GitHub Release.

## [0.10.1] — fix the release pipeline (partial)
- **Fixed**: `.goreleaser.yaml` had an unquoted `description` containing `: `
  (`(command: pc)`), which broke `goreleaser check` (YAML parse) on every tag
  since v0.6.1. (The release still failed on a second issue — see 0.10.2.)

## [0.10.0] — Tier-2 PVE curation (SDN, firewall, Ceph management)
- **Added**: `pc sdn` is now provider-aware and much richer — zones, vnets,
  subnets, controllers (list/show/create/delete), plus `ipams`, `dns`, and
  `apply` (PVE `/cluster/sdn`; PDM uses `/sdn`).
- **Added**: `pc firewall` (new) — multi-scope via `--node`/`--vmid`/`--ct`
  (cluster, node, or guest): `rules` (list + `rule add`/`delete`), `aliases`,
  `ipset`, `options`, and cluster-scope `groups`/`macros`.
- **Added**: Ceph management under `pc ceph` (PVE, node-scoped via `--node`):
  `health`, `osd` (list/in/out/scrub/destroy), `pool` (list/create/delete),
  `service` (start/stop/restart), `config`. Coexists with the PDM monitoring
  verbs (which take a `<cluster>`).
- Coverage: curated **PVE 126→177 (26%)**. Live-verified against bigiron (PVE 9.1,
  token) and MP02 (PVE 9.2, ticket): firewall + SDN reads on both; Ceph
  health/osd/pool/config + SDN zones/vnets/subnets on MP02 (HEALTH_OK). SDN/Ceph
  writes are confirm-gated and not run against the shared cluster.

## [0.9.0] — Tier-1 PVE curation (daily-driver breadth)
- **Added**: guest extras (vm + ct) — `resize`, `template`; VM-only `reset`,
  `move-disk`, `unlink`, `sendkey`, `cloudinit` (show/dump/regenerate), and a
  `vm agent` group (ping/exec/network/osinfo/users/fstrim/shutdown/set-password);
  CT-only `move-volume`. All provider-aware (work on PVE and the PDM proxy).
- **Added**: `pc access` is now provider-agnostic (works on PVE *and* PDM where
  the `/access/*` paths match) + `access groups`.
- **Added**: `pc pool` (list/show/create/update/delete), `pc ha`
  (status, resource list/show/add/remove, groups).
- **Added**: node ops under `pc node` — `service` (list + start/stop/restart/reload),
  `apt` (versions/updates), `network`, `subscription`.
- **Added**: storage volume ops — `storage status`, `storage content delete`,
  `storage prune-backups` (dry-run list, `--apply` to delete); and scheduled
  `pc backup job` (list/show/create/delete).
- Coverage: curated **PVE 80→126 (19%)**. Live-verified against bigiron (PVE 9.1,
  token auth) and MP02 (PVE 9.2, ticket auth): reads + resize/reset/template
  writes; guest-agent path confirmed (clean "agent not running" where the image
  lacks it).

## [0.8.0] — PDM control-plane curation by functional domain
- **Added**: curated command groups for PDM's control plane (all PDM-provider
  gated; refused with a clear message on PVE):
  - `pc ceph` — clusters/status/summary/pools/osd-tree/mon/mgr/mds/fs/flags (read)
  - `pc access` — users, tokens, roles, acl (list/set), realms (list/sync), tfa
  - `pc sdn` — zones/vnets/controllers (list) + create-zone/create-vnet
  - `pc pbs` — backup-server remotes, status, datastores/namespaces/snapshots
  - `pc subscription` — node-status, keys (list/show/add/remove)
  - `pc server` — auth realms (ad/ldap/openid CRUD), acme, certificate, notes,
    views, and `server node` (PDM appliance host: status/time/dns/network/apt/…)
  - `pc resources` — aggregate status/top-entities/subscription/location-info
  - `pc auto-install` — installations/prepared/tokens (list + delete)
  - `pc remote` gained per-remote PVE reads: resources, options, next-id,
    updates-list, firewall, node-storage/status/network
- Coverage: curated **PDM 45→138 (43%)**, PVE 60→80. Remaining ~180 PDM
  endpoints (deep node/appliance admin, acme/cert writes, openid/tfa flows,
  metric-collection, niche probes) stay reachable via `pc raw` / `pc api`.
- Live-verified the read surface against PDM 1.1 (ceph across 3 clusters,
  access users/roles/realms, sdn zones, subscription node-status, per-remote
  resources/storage, appliance host status). Writes are confirm-gated but not
  run against production PDM.

## [0.7.0] — broad PDM curation (snapshot, migrate, monitoring, remote mgmt)
- **Added**: guest operations are now provider-aware — the same commands work on
  PVE (by node) and PDM (proxied via `/pve/remotes/{remote}`). New `--remote`
  on snapshot/migrate.
  - `vm/ct snapshot rollback`; `snapshot create/list/delete` now work over PDM.
  - `vm/ct migrate` works over PDM (one of PDM's supported operations).
  - `vm/ct status`, `pending`, `rrddata`, `firewall rules|options` (read-only).
- **Added**: PDM remote management — `pc remote add/update/remove`,
  `remote cluster-status <id>`, `remote updates` (per-node update summary).
- **Fixed**: `rawMutate` now recognises the PDM-proxied task id form
  (`pve:<remote>!UPID:...`) returned by snapshot/migrate, so `--wait` actually
  polls the proxied task instead of silently returning. Found via tests, then
  confirmed live (snapshot create polls `/pve/remotes/{remote}/tasks/…/status`).
- Coverage: curated PVE 48→**60**, PDM 20→**45**. The remaining PDM endpoints
  (ceph, sdn, subscriptions, pbs, certificates, access admin, node config) stay
  reachable via `pc raw` / `pc api` by design.

## [0.6.1] — live-hardening of the PDM surface (every PDM-supported op verified)
- **Fixed**: `pc --provider pdm vm show` returned `400 'state' parameter is
  missing` — PDM's proxied config endpoint requires the mandatory `state=active`
  enum (unlike the direct PVE API). Found via live testing against PDM 1.1.
- **Changed**: `pc vm/ct console` now fails fast under token auth with actionable
  guidance — Proxmox rejects API tokens on the console websocket (the upgrade
  succeeds then the server closes with 1006); ticket auth is required. Verified
  live: console works end-to-end with ticket auth, token auth always closes.
- **Added**: `--remote` flag on `vm/ct show`, the power verbs, and `config` to
  disambiguate a vmid that exists on multiple PDM remotes (previously such a vmid
  errored with a conflict and could only be reached via `pc raw`); the conflict
  message now points at `--remote`. Verified live against PDM (vmid 100 shared by
  MP01/MP02/SDC). `--remote` errors clearly on the PVE provider.
- **Added**: `vm/ct suspend` and `resume` power verbs (previously unreachable —
  the PDM provider advertised `resume` but no command invoked it). `resume` is
  PDM-proxied; `suspend` is PVE-only and refused cleanly on PDM. Verified live.
- **Fixed**: `pc --provider pdm task show/wait/log` now accept the prefixed task
  id PDM emits (`pve:<remote>!UPID:...`) — previously rejected as "not a UPID",
  so a `--no-wait` PDM action's printed id could not be fed back in. The remote
  is parsed from the prefix; the full id is used in the PDM task path.
- **Known limitation**: PDM `guest list` status reflects PDM's cached resource
  view and can lag a power action, and a freshly-created guest is not visible to
  PDM until its next poll (use `--node` to act before then). The action itself
  completes — verified against the cluster directly.

## [0.6.0] — coverage matrix, PDM lifecycle verbs, serial console
- **Added**: API coverage matrix — `internal/coverage` registry + `make coverage`
  → `docs/coverage.md` (curated vs raw-only per provider; PVE 44/675, PDM 19/318).
- **Added**: PDM curated lifecycle via the proxy — `pc --provider pdm vm
  start/stop/shutdown/show` and task polling (`/pve/remotes/{remote}/…`);
  provisioning verbs (create/clone/delete/migrate/config --set) refuse cleanly
  on PDM.
- **Added**: `pc vm/ct console [--serial N]` — interactive serial console over a
  websocket (termproxy → vncwebsocket), raw-TTY bridge, Ctrl-] to detach
  (PVE provider; requires a TTY). New deps: gorilla/websocket, x/term (pinned to
  keep the go 1.22 floor).
- Architect-reviewed (THOROUGH); fixed the coverage `create` mis-classification,
  added the ws `binary` subprotocol, and ordered console teardown
  (Close before TTY restore).

## [0.5.7] — live-hardening (found provisioning a real VM via the cluster API)
- **Fixed**: `DELETE` (and other non-body methods) sent params as a form body,
  which PVE rejects (`501 Unexpected content`) — `pc vm delete --purge` failed.
  Params for GET/DELETE now go in the query; only POST/PUT/PATCH carry a body.
- **Added**: `--wait`/`--no-wait`/`--wait-timeout` on `vm/ct clone`, `delete`,
  `migrate`, `create` (previously only on power verbs); shared `waitFlags` helper.
- **Added**: `vm/ct clone --storage` to target a pool on a full clone.

## [0.5.6] — live-verified PDM (found against a real PDM 1.1 endpoint)
- **Fixed**: ticket auth captures the `Set-Cookie` (PDM uses an HttpOnly
  `__Host-PDMAuthCookie` with no body `ticket`); fall back to the body ticket for PVE.
- **Fixed**: PDM provider — remotes live at `/remotes/remote`; resource types are
  prefixed (`pve-qemu`/`pve-lxc`/`pve-node`); render short node hostnames.

## [0.5.5] — offline packaging
- Vendored Go modules in-tree + Debian `.dsc` so OBS builds `.deb`/`.rpm` offline.

## [0.5.4] / [0.5.3] / [0.5.2] / [0.5.1] — packaging, licensing, build
- **Packaging**: OBS project `home:ciriarte:pve-cli` for Debian 12/13,
  Ubuntu 22.04/24.04, Rocky 9/10, openSUSE Leap 15.6/16.0, Slowroll, Tumbleweed
  (x86_64 + aarch64). `tar_scm` + `go_modules` for offline builds.
- **License**: adopted **Apache-2.0** (`LICENSE` + `NOTICE`; SPDX; debian/copyright).
- **Build**: lowered the `go.mod` floor to `go 1.22` (downgraded
  `golang.org/x/time` to a low-floor release) so distro toolchains can build;
  per-distro spec `BuildRequires` (`go` on SUSE, `golang` on RHEL).
- **Docs**: `make docs` generates man pages, shell completions, and a markdown
  command reference (`cmd/gendocs`).

## [0.5.0] — M5: plugins
- **Added**: subprocess plugins — `pc-<name>` on `$PATH` or the plugin dir is
  exposed as `pc <name>` (stdio/args/exit propagated); `pc plugin list`. Built-in
  commands take precedence.
- **Fixed**: `pc config set` coerces scalar types so typed fields
  (`tls.verify`, `rate_limit.qps`) round-trip instead of breaking config load.

## [0.4.0] — M4: Proxmox Datacenter Manager
- **Added**: `pdm` provider over the shared transport; `pc remote list/show`
  (capability-gated, refused on PVE); cross-remote guest/node listing (with a
  `remote` column); global `--provider` flag; provider-aware `pc raw` (walks the
  embedded PDM schema). Proxied per-remote lifecycle returns a clear pointer to
  `pc raw` (deferred).

## [0.3.0] — M3: daily-driver breadth
- **Added**: `pc config`/`context`/`auth login` (keyring secrets); **ticket
  auth** (user+password, cookie+CSRF, auto-refresh); curated guest breadth —
  `create`, `clone`, `migrate`, `config --set`, `snapshot`; `storage list/show`,
  `storage content list`; `backup create/list`; unified `pc guest list`.

## [0.2.1] — fixes (found via live PVE 9.1.6 testing)
- **Fixed**: token-auth task polling — UPIDs containing `!` were double-encoded
  (`%2521`), so `pc task wait`/`log` and `--wait` failed for token auth.
- **Fixed**: `pc api` gained `-d` shorthand; JSON 500 error bodies now surface
  their `message` instead of rendering blank.

## [0.2.0] — M2: generated raw coverage
- **Added**: API-schema ingest (`cmd/schemagen`) + embedded snapshot; schema-driven
  `pc raw` (discovery, describe, execute) for full API reach; golden + breaking-diff
  tests; `pc task log --follow`; explicit `--wait`; client-side rate limiting.

## [0.1.0] — M1: MVP
- **Added**: Go binary `pc`; token auth; TLS fingerprint pinning; direct-PVE
  provider with node auto-resolution; `node`/`vm`/`ct` list·show·power; `task
  show/wait`; `pc api` escape hatch; table/json/yaml output; documented exit codes.

[Unreleased]: https://github.com/ciroiriarte/pve-cli/compare/v0.10.3...HEAD
[0.10.3]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.10.3
[0.10.2]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.10.2
[0.10.1]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.10.1
[0.10.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.10.0
[0.9.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.9.0
[0.8.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.8.0
[0.7.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.7.0
[0.6.1]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.6.1
[0.5.4]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.5.4
[0.5.3]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.5.3
[0.5.2]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.5.2
[0.5.1]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.5.1
[0.5.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.5.0
[0.4.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.4.0
[0.3.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.3.0
[0.2.1]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.2.1
[0.2.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.2.0
[0.1.0]: https://github.com/ciroiriarte/pve-cli/releases/tag/v0.1.0
