# pve-cli cookbook

Practical, copy-pasteable recipes for day-to-day work with `pc`. For install and
config see [install.md](install.md) and [configuration.md](configuration.md);
for the PVE-vs-PDM capability split see [providers.md](providers.md); for the
exact endpoint coverage see [coverage.md](coverage.md).

> Conventions: `json` is the stable scripting contract (table layout is not).
> `-o value` strips headers/borders for `awk`/`xargs`. Exit codes are
> deterministic (`0` ok · `2` auth/config · `3` not-found · `4` API/5xx ·
> `5` task-failed · `6` validation · `7`/`8` `cluster check` warn/crit) —
> script against them.

## Contexts & providers

```bash
pc context list                       # configured contexts
pc context use corp                   # switch default
pc --context homelab node list        # one-off override
pc --provider pdm remote list         # talk to PDM instead of a cluster
```

## Cluster health

```bash
pc cluster status                     # quorum and node membership (no verdict: exit 0 even without quorum)
pc cluster check                      # quorum, storage, failed tasks, HA, Ceph, node CPU/mem
pc cluster check -o json | jq '.checks[] | select(.status != "ok")'
pc cluster check --storage-warn 85 --storage-crit 95 --since 6h
pc cluster check --skip tasks --fail-on crit   # monitoring: exit 8 only on crit
```

Statuses: `ok`; `warn` = degraded or partially observed (items with an
`incomplete: …` detail mark gaps such as a node task list that's unreadable or
cut short, `Sys.Audit` missing or unverifiable, missing/unusable node metrics,
or an unreadable `/storage` config); `crit` = a real problem
(outage); `error` = the check could not grade anything (nothing gradable, every
read failed, or a required inventory read failed); `skip` = not applicable.

Exit `0` = healthy, `7` = warn (unless `--fail-on crit`, which lets warnings and
incomplete data pass by design) or any check in `error` (always), `8` = crit.
No report is printed and the usual codes apply (`2` auth, `4` API/transport)
when the token is rejected at any point, the API is unreachable before it first
answers (any HTTP response counts), or every check failed. A later connection
failure errors the current and all remaining checks without further requests,
so a hung API costs one read's retries, not one per check.

PVE's API can intermittently still say "quorate" after quorum was lost, so the
`quorum` check may show `warn` or `ok` instead of `crit`, and `pc cluster status`
may show `quorate: yes`
([Proxmox bug 8412](https://bugzilla.proxmox.com/show_bug.cgi?id=8412), reported
for a two-node cluster with a QDevice on PVE 9.3.1). Confirm with `pvecm status`
on a node.

The task window is on end time, but PVE filters task lists by start time, so
only tasks started within `--since` + 7 days are scanned. The token needs
`Sys.Audit` and `Datastore.Audit` (e.g. PVEAuditor on `/`); without them PVE
hides other users' tasks, node metrics and storages, which the check flags.
The json schema is `{"status", "checks": [{"name", "status", "detail", "items": [...]}]}`;
`items` lists only the offending nodes/storages/tasks/HA resources/Ceph checks.

## Find things fast

```bash
pc vm list                            # VMs (node auto-resolved)
pc vm list --status running           # filter
pc guest list                         # VMs + containers, unified
pc guest list -o json | jq '.[]|select(.lock)|{vmid,name,lock}'   # locked guests (PVE)
pc vm list -c id -c name -c status -o value | sort -k3   # script-friendly columns
pc vm show 100                        # full snapshot: config + live status
pc vm show web-01                     # …or address a guest by name (any single-guest verb)
pc vm config 100                      # raw config only (--set to modify)
pc vm status 100                      # live runtime status only
pc node/guest list -o json | jq '.[]|select(.status=="running")|.vmid'

# Don't know (or care) whether an id is a VM or a container? Use `pc guest`:
# it resolves the type from the vmid and routes accordingly.
pc guest show 102 ; pc guest status 102      # works for a VM or a CT
pc guest start 102 ; pc guest stop 102 --yes # same verbs, type auto-detected
pc guest console 100                          # serial console (PVE, ticket auth)
```

## Lifecycle (every mutation supports `--wait`/`--no-wait`/`--wait-timeout`)

```bash
pc vm start 100 --wait                # spinner → ✔ (TTY); UPID immediately otherwise
pc vm shutdown 100 --wait             # graceful (ACPI); `stop` is hard
pc vm reboot 100 ; pc vm suspend 100 ; pc vm resume 100
pc vm reset 100 --yes                 # hard reset
pc vm migrate 100 --target-node pve-02 --online
pc vm clone 100 200 --name web-02 --full --storage local-zfs --wait
pc vm delete 200 --yes --purge --wait
```

Is anything still working on a guest?

```bash
pc task list --running --vmid 100     # PVE; other users' tasks need Sys.Audit
```

A backup of several guests runs as one task without a guest id, so `--vmid` doesn't
find it. `pc vm unlock` looks for those too before it clears a stale lock:

```bash
pc vm unlock 100      # PVE; needs a root@pam password login, not an API token
```

Containers can't be unlocked through the API: run `pct unlock <vmid>` on the node.

## Disks, cloud-init, console

```bash
pc vm resize 100 --disk scsi0 --size +10G
pc vm move-disk 100 --disk scsi0 --storage local-zfs --delete
pc vm unlink 100 --disks unused0
pc vm config 100 --set memory=4096 --set cores=4
pc vm cloudinit 100                   # pending cloud-init changes
pc vm cloudinit 100 --dump user       # rendered user-data
pc vm cloudinit 100 --regenerate
pc vm console 100                     # serial console (ticket auth; Ctrl-] to detach)
pc vm template 100 --yes              # convert to a template
```

## Guest agent

```bash
pc vm agent ping 100                  # liveness (exit 0 = healthy)
pc vm agent network 100               # interfaces/IPs
pc vm agent osinfo 100                # distro / version / kernel
pc vm agent exec 100 -- uname -a      # run a command in the guest
pc vm agent fstrim 100 ; pc vm agent set-password 100 --user root --password ...
```

## Snapshots & backups

```bash
pc vm snapshot create 100 pre-upgrade
pc vm snapshot list 100
pc vm snapshot rollback 100 pre-upgrade --yes
pc vm snapshot delete 100 pre-upgrade --yes
# rotation: pc-managed = name pc-<label>-YYYYMMDD-HHMMSS (UTC) AND the
# [pc-rotate:<label>] marker in the description (written by --keep/rotate).
# Snapshots without the marker are never touched, even ones named pc-auto-...
pc vm snapshot create 100 --keep 7 --label daily --yes  # create, keep newest 7
pc guest snapshot rotate 100 --keep 24 --label hourly --dry-run
# cron: 0 * * * *  pc guest snapshot rotate 100 --keep 24 --label hourly --yes -o json
pc backup create 100 --storage backup-nfs --mode snapshot --wait
pc backup list --storage backup-nfs                  # --node optional (shared storage)
pc backup job list                                   # scheduled vzdump jobs
pc backup job create --storage backup-nfs --schedule '02:00' --all   # first-class flags
pc backup job create --storage backup-nfs --vmid 100,101 --mode snapshot
#   (--set k=v still works as an escape hatch for any other field)
```

## Storage, pools, HA

```bash
pc storage list ; pc storage status local           # --node optional (defaults to an online node)
pc storage list --usage                             # how full each storage is, across the cluster
pc storage list --node pve-01                       # one node's storages with usage
pc storage content list local --node pve-01 --type iso
pc storage content upload local /isos/debian-13.iso        # ISO/template upload (content auto-detected)
pc storage content upload local tmpl.tar.zst --content vztmpl --checksum <sha256> --checksum-algorithm sha256
pc storage content delete local backup/vzdump-qemu-100-....vma.zst --node pve-01
pc storage prune-backups backup-nfs --node pve-01            # dry-run; add --apply
pc pool list ; pc pool create web ; pc pool update web --vms 100,101
pc ha status ; pc ha resource list ; pc ha resource add vm:100 --group dc1 --state started
```

## Networking: host interfaces, firewall & SDN

```bash
# node interfaces (host ifupdown) — changes STAGE until `apply` (may drop your session)
pc node network pve-01                                 # list interfaces
pc node network create pve-01 bond0  --type bond   --bond-mode active-backup --slaves eno1,eno2
pc node network create pve-01 vmbr0  --type bridge --bridge-ports bond0 --vlan-aware --vids 2-4094 --cidr 192.0.2.10/24 --gateway 192.0.2.1
pc node network create pve-01 vmbr0.10 --type vlan --cidr 10.0.0.10/24 --comment storage
pc node network apply  pve-01                          # reload (ifupdown2); revert = discard staged
# firewall — scope with --node / --vmid (default: cluster)
pc firewall rules ; pc firewall rules --node pve-01 ; pc firewall rules --vmid 100
pc firewall rule add --node pve-01 --set type=in --set action=ACCEPT --set proto=tcp --set dport=22
pc firewall options --vmid 100 ; pc firewall macros
# SDN (PVE /cluster/sdn) — the overlay on top of the VLAN-aware bridge above; remember to apply
pc sdn zone list ; pc sdn vnet list ; pc sdn subnet list vnet0
pc sdn zone create dmz --type vlan --bridge vmbr0
pc sdn vnet create v100 --zone dmz --tag 100
pc sdn subnet create v100 10.0.0.0/24 --gateway 10.0.0.1 --snat
pc sdn apply                                          # commit pending SDN config
```

## Ceph (PVE, node-scoped)

```bash
pc ceph health                       # cluster-wide reads: --node optional (auto-picks a node)
pc ceph health --activity            # plus client I/O and recovery progress
pc ceph osd list ; pc ceph osd out 12 --node pve-01   # writes need --node + confirm (--yes to skip)
pc ceph pool list
pc ceph service restart --node pve-01 --service mon.pve-01
```

## Access (users, tokens, roles, ACLs)

```bash
pc access user list ; pc access user create svc@pve --set comment=automation
pc access token create svc@pve cli   # prints the secret ONCE
pc access acl set --path /vms/100 --roles PVEVMAdmin --ids svc@pve
pc access role list ; pc access realm list ; pc access realm show keycloak
# OIDC realm — keep the client secret off argv via --client-key-ref (env or keyring)
pc access realm create keycloak --type openid \
  --issuer-url https://auth.example.com/realms/infra \
  --client-id pve-cluster --client-key-ref env:KEYCLOAK_SECRET \
  --username-claim preferred_username --autocreate
op read op://vault/oidc/secret | pc access realm create google --type openid \
  --issuer-url https://accounts.google.com --client-id 123.apps.googleusercontent.com \
  --client-key - --username-claim email --autocreate     # secret piped via stdin
```

## PDM (fleet across clusters)

```bash
pc --provider pdm remote list                         # managed clusters
pc --provider pdm guest list                          # guests across all remotes (remote column)
pc --provider pdm vm start 100 --remote MP02          # --remote disambiguates a shared vmid
pc --provider pdm vm snapshot create 100 pre --remote MP02
pc --provider pdm remote cluster status MP02 ; pc --provider pdm remote updates
pc --provider pdm ceph clusters                       # cross-cluster Ceph health
```

**What PDM does NOT proxy** (use `provider: pve` against the cluster directly):
provisioning (`create`/`clone`/`config --set`/`delete`), the **guest agent**
(`agent`, so no live OS/IP detail), `cloudinit`, disk ops (`resize`/`move-disk`/
`unlink`), `console`, `sendkey`, `template`, `reset`. The tool refuses these
cleanly on PDM. snapshot/migrate/power/status/pending/rrddata/firewall work.

## Escape hatch (anything not curated)

```bash
pc raw                                # discover the live API tree
pc raw nodes pve-01 qemu 100 status current --method GET
pc api GET /cluster/resources -o json | jq '.[].type' | sort -u
pc --provider pdm api GET /resources/status
```

> A mutating method (`POST`/`PUT`/`DELETE`) on `raw`/`api` prompts for
> confirmation first — pass `--yes` to skip it in scripts.

## Reports (compose `vm list` + per-guest probes)

### Guest-agent health
```bash
pc vm list -o json \
  | jq -r '.[]|select(.status=="running")|.vmid' \
  | while read v; do
      pc vm agent ping "$v" >/dev/null 2>&1 && s=healthy || s=NO-AGENT
      echo "$v $s"
    done
```

### OS type & version inventory
`ostype` (config) is a coarse hint (`l26`, `win11`); the **guest agent** gives the
real distro/version/kernel — so the report uses the agent when available and
falls back to `ostype`:
```bash
pc vm list -o json | jq -r '.[]|"\(.vmid)\t\(.status)"' | while IFS=$'\t' read -r v st; do
  ostype=$(pc vm show "$v" -o json | jq -r '.[]|select(.key=="ostype").value // "-"')
  os="-"
  [ "$st" = running ] && os=$(pc vm agent osinfo "$v" -o json 2>/dev/null \
        | jq -r '.result["pretty-name"] // "(no agent)"')
  printf "%-6s %-9s %-8s %s\n" "$v" "$st" "$ostype" "$os"
done
```
Fleet-wide via PDM gives inventory + `ostype` only; for real OS **version** you
must reach each cluster's PVE API directly (the agent isn't proxied — see above).
