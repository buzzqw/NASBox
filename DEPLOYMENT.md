# Installation and deployment — operational notes

This file records **where** NASBox runs and **how** it has been updated. It
contains no passwords, keys or secrets: for the actual configuration, read
`server/server.conf` on the NAS (not committed).

## Installed state (2026-12-15)

| Component | Version | Location |
|---|---|---|
| NAS daemon (Go) | **3.45.0** | `andres@192.168.1.119:/volume1/Varie/nasbox-server/nasbox-server` |
| Daemon wrapper | — | `/volume1/Varie/nasbox-server/nasbox-server.sh` → `nasbox-server -c /volume1/Varie/sync-daemon/server/server.conf "$@"` |
| Daemon config | — | `/volume1/Varie/sync-daemon/server/server.conf` (excluded from git) |
| Daemon state | — | `/volume1/Varie/sync-daemon/server/state/` |
| NAS share | — | `/volume1/NASBox` |
| Linux client | **1.44.1** | `~/.local/bin/nasbox-go` on 122 and 134 (122 auto-updates from the signed channel when powered on; it was unreachable on 2026-12-15; on 134 `virtual_files` is active: physical root in `~/.local/state/sync-daemon/virtual-backing`, mount at `~/NASBox`) |
| Browse-only launcher | — | `~/.local/bin/nasbox-ghost` → `nasbox-go -ghost "$@"` (opens the GUI with no arguments; 122 and 134) |
| Go update channel | `go-stable` | `/volume1/NASBox/.nasbox-client-update-go/` (`manifest-go.json` + `.sig`, `nasbox-go-<ver>`) |

This table is a dated snapshot: the authoritative versions are
`client-go/internal/version/version.go` (client) and `var version` in
`client-go/internal/serverd/serverd.go` (daemon).

The daemon runs as a single process with an internal **720-minute** timer
(12 hours). `--status` is the quick way to check its state.

There are only two NASBox entries in the applications menu: **NASBox** (the Go
client, with sync) and **NASBox GHOST** (browse-only, without automatic sync).
The old `sync-daemon-client.desktop` entry from the Python client was removed:
the Python client is no longer in the repo.

## Backups made during updates

- `nasbox-server.prev-3.37.0-20261127` — daemon before the 3.38.0 release.
- `nasbox-server.prev-3.36.0-20261126` — previous daemon (also
  `nasbox-server.prev-3.36.0` and `.prev-3.35.0` already present in the folder).
- `/volume1/Varie/sync-daemon/server/server.conf.bak-20261126-2000` — config
  before the chunk keys were added.
- Clients have `~/.local/bin/nasbox-go.bak` managed by the updater, with
  `nasbox-go.update-state.json` (`NEW_INSTALLED` / `CONFIRMED`).

## Active chunk configuration (values, not secrets)

```
CHUNK_MAX_MB=4096            # chunk store quota (actual store ~153 MB)
CHUNK_FSCK_DAYS=7
CHUNK_SCRUB_HOUR=3
CHUNK_SCRUB_WINDOW_HOURS=5   # window 03:00-07:59; 0 = always
CHUNK_SCRUB_NICE=10          # CPU priority of GC and fsck
```

The same keys are also accepted by the old bash daemon (allowlist in
`server/sync-daemon-server.sh`), so `server.conf` stays shared.

## Capabilities declared by the NAS (detected, not invented)

```
CPU_COUNT=4  MEM_TOTAL_MB=987  DISK_ROTATIONAL=1  FS_TYPE=ext4
RSYNC_VERSION=3.5.1  RSYNC_SYSTEM_VERSION=3.1.2
FILE_STATES_PARALLELISM=4  CHUNK_TRANSFER_VERSION=3
CAPABILITIES=... chunk_quota_v1, chunk_scrub_v1, server_metrics_v1, private_rsync
```

## Verification commands used

```bash
# on the NAS
/volume1/Varie/nasbox-server/nasbox-server --status
/volume1/Varie/nasbox-server/nasbox-server --capabilities
/volume1/Varie/nasbox-server/nasbox-server --print-config | grep -i chunk
/volume1/Varie/nasbox-server/nasbox-server --metrics | grep -E 'PERF_|CHUNK_HAS|CHUNK_FSCK'

# from the clients
nasbox-go version
nasbox-go doctor --json
nasbox-ghost version          # browse-only launcher mode
```

## Release procedure used

1. Changes and tests in a working copy (`go vet ./... && go test ./...` on a
   client with Go; the NAS has no Go).
2. Commit to the repo, bundle → NAS → `git merge --ff-only` → `git push origin master`.
3. Server: `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build ./cmd/nasbox-server`
   (the NAS is ARM64; an amd64 binary gives `Exec format error`). Copy to the
   volume, back up the previous one, `mv`, `--restart`. Also leave the
   versioned copy and its sidecar next to the daemon
   (`nasbox-server-<ver>` + `nasbox-server-<ver>.sha256`, bare digest): the
   daemon's self-update is fail-closed and refuses a versioned binary
   without a matching sidecar.
4. Client: `go build ./cmd/nasbox` (amd64), copy to the NAS, then publish
   **and sign in one step** (the publish script signs before swapping the
   manifest, so clients never see an unsigned manifest):
   `python3 tools/publish_go_client.py --binary ... --dest-dir /volume1/NASBox/.nasbox-client-update-go --keep 2 --signer /volume1/Varie/nasbox-signing/nasbox-sign-manifest --sign-key /volume1/Varie/nasbox-signing/ed25519-private.pem`.
   (`--requires-server` defaults to the daemon version in `serverd.go`.)
5. Client update: `nasbox-go update-install` + GUI restart
   (122 and 134). Verify `nasbox-go version`.
6. Tag `vX.Y.Z` and push it: the `package` workflow builds every asset
   (client, Linux `tar.gz` with `install.sh` — tested by an install/uninstall
   run in a scratch home — and daemon arm64/amd64 **with `.sha256` sidecars**) and
   creates the GitHub release. Verify the release exists before considering
   the version shipped, and check its changelog section is present (the
   workflow refuses a tag without one).

Note: the Go update channel is called `go-stable` and uses `manifest-go.json`;
the legacy Python channel must no longer be published.

## Remote access: outbound reverse tunnel (no new NAS daemon)

For clients outside the home LAN without exposing any inbound port and
without running anything on the NAS beyond one `ssh` process
(`tools/nasbox-reverse-tunnel.sh`, ~5 MB RAM, supervised by its own
reconnect loop):

1. **Bastion side** (any SSH host you control, e.g. a small VPS): create a
   dedicated account/group whose only right is local forwarding, e.g. in
   `sshd_config`:
   ```
   Match Group nasbox-tunnel
       AllowTcpForwarding local
       PermitTTY no
       X11Forwarding no
   ```
   `GatewayPorts` stays `no` (default): the tunnel binds explicitly to
   `127.0.0.1:<BACK_PORT>` on the bastion, so the port is reachable only
   through that bastion, never from the network.
2. **NAS side**: copy the script to the daemon directory, write
   `nasbox-reverse-tunnel.conf` next to it (`BASTION_HOST`, `BASTION_PORT`,
   `BASTION_USER`, `BACK_PORT=22220`, `IDENTITY_FILE=` a dedicated key
   authorized only on the bastion), authorize that key on the bastion, and
   run it from the DSM boot-up task:
   `nohup sh /volume1/Varie/nasbox-server/nasbox-reverse-tunnel.sh >/dev/null 2>&1 &`
   Log: `/tmp/nasbox-reverse-tunnel.log`.
3. **Client side** (`client.json` / Settings): outside address
   `127.0.0.1`, SSH port `22220`, jump host = the bastion (`jump_port`/
   `jump_user` as usual). The client SSHs to the bastion, then to
   `127.0.0.1:22220` *on the bastion*, which forwards into the NAS SSH
   server. Verify with `nasbox-go doctor` from outside your LAN.

Identity is delegated: who may use the tunnel at all is decided by bastion
accounts/keys and (optionally) a VPN in front of it; NASBox itself keeps its
single-owner repository model (see `SECURITY.md`).

## Operational robustness (3.39.0 / client 1.27.0)

There are three things that cannot be done from the repo and need to be set up
once on the NAS.

1. **Timeout for SSH sessions left open** (requires root/DSM administrator
   access). Without it, a client that disappears without closing its session
   can keep the connection half-open for hours:

   ```bash
   sudo vi /etc/ssh/sshd_config
   # uncomment or add:
   ClientAliveInterval 60
   ClientAliveCountMax 3
   sudo synosystemctl restart sshd   # or: sudo systemctl restart sshd
   ```

   With these values sshd closes a silent session after ~3 minutes. The global
   lease is released by `flock` when the session closes.

2. **DSM scheduled task for the watchdog** (Control Panel → Task Scheduler →
   Create → User-defined script), every **30 minutes**, user `andres`:

   ```bash
   /volume1/Varie/sync-daemon/tools/nasbox-watchdog.sh
   ```

   The script runs `--self-check --quick` (it does not open the SQLite index, so
   it does not touch the disk), restarts the daemon if it is stopped and leaves
   one line in the task log for every failed check. The full check runs once a
   day. Do not go below 30 minutes: a full check every few minutes prevents the
   hard disks from hibernating.

3. **Lease expiry** in `server.conf` (runtime, not committed):

   ```ini
   SYNC_LOCK_MAX_AGE_MINUTES=120
   ```

   The daemon checks the `state/lease-holder.json` file every minute; if a
   client with heartbeats (≥ 1.27.0) has been silent for more than 120 minutes,
   it terminates the `--transfer-wait` process and frees the lock. Older clients
   do not send heartbeats and are never terminated.

Verification after deployment:

```bash
/volume1/Varie/nasbox-server/nasbox-server -c /volume1/Varie/sync-daemon/server/server.conf --self-check
/volume1/Varie/nasbox-server/nasbox-server -c ... --print-config | grep -E 'SYNC_LOCK|ACCESS_LOG'
ls -l /volume1/Varie/sync-daemon/server/state/access.log*
```

### Hard-disk hibernation

What touches the disk and when (measured 2026-11-27 on a DS420j):

- **Lease heartbeat**: exists only while a client holds the lease, i.e. during
  a transfer. When the NAS is idle there is no lease, so no frames and no
  writes. It writes two files of a few hundred bytes every 30 s, but with the
  disks already active for the transfer.
- **Daemon ticker** (every 60 s): only reads `lease-holder.json`, which normally
  does not exist. Measured while idle: the daemon process's `read_bytes` and
  `write_bytes` unchanged (0 bytes) over 90 seconds.
- **Access log**: only written when a request arrives at the UI/API. A monitor
  that queries the web UI every minute keeps the disks awake: it is the only
  case to avoid.
- **Watchdog `--self-check`**: the full version opens the SQLite index and
  therefore reads/writes; that is why the script uses `--quick` on every round
  and the full check once a day.
- **Outside NASBox**: the NAS system still writes ~1 MB every 90 seconds to the
  system partition (RAID1), so hibernation is already hardly practical
  regardless of the daemon.

## Final verification after the 1.23.0 / 3.37.0 deployment

- `--status` → v3.37.0, daemon running, last pass recorded.
- `--capabilities` → `chunk_quota_v1`, `chunk_scrub_v1`, `server_metrics_v1`,
  `private_rsync`; `RSYNC_VERSION=3.5.1` (system 3.1.2).
- `--print-config` → `CHUNK_MAX_MB=4096`, `CHUNK_SCRUB_HOUR=3`,
  `CHUNK_SCRUB_WINDOW_HOURS=5`, `CHUNK_SCRUB_NICE=10`.
- `--metrics` on real data → `CHUNK_HAS_HIT_RATE_PERCENT=85.0`,
  `MANIFEST_DELTA_REQUESTS=212`, `PERF_*` counters populated by the clients.
  `MANIFEST_RENDER_CACHE_HITS=0`: clients have cursors within
  `feed_start_revision`, so they use the per-row delta (the cache is for older
  cursors and was verified with dedicated tests).
- Web UI → "Status" page reachable via `/api/metrics`.
- Clients 122 and 134 → 1.23.0, `doctor` with server reachable and lock free.
- `last_manifest_revision` persisted in 122's `client.json` (tied to the
  repository id): after a restart the full manifest is no longer needed.

## Final verification after the 1.26.0 / 3.38.0 deployment

- Client only: the daemon stays at 3.38.0.
- Clients 122 and 134 → 1.26.0, GUI restarted.
- Go channel: `manifest-go.json` 1.26.0 + `manifest-go.json.sig`; the client
  rejects a missing, corrupt or unsigned manifest.
- **Signing key lives on the NAS** (since 1.31.1): `/volume1/Varie/nasbox-signing/`
  contains
  - `ed25519-private.pem` (mode `0600`), the release key;
  - `nasbox-sign-manifest`, the prebuilt ARM64 signer
    (`GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build ./cmd/nasbox-sign-manifest`).

  The folder is outside the synced share and the git repo: never put the key
  under `/volume1/NASBox` (it would sync to every client) or in
  `server/state/`. Only the public half is embedded in the client, as a list
  (`internal/update/signature.go`) so a rotation can accept two keys at once.
  The key used up to 1.31.0 (`6fd3d5b1…`) was lost; 1.31.1 introduced
  `0c87d0c0…` and had to be installed by hand once on every PC.
- Signing after publication, on the NAS (no PC needed):

  ```bash
  /volume1/Varie/nasbox-signing/nasbox-sign-manifest \
    -key /volume1/Varie/nasbox-signing/ed25519-private.pem \
    -manifest /volume1/NASBox/.nasbox-client-update-go/manifest-go.json
  ```

  The old path still works where `cryptography` is available (122):

  ```bash
  python3 tools/sign_update_manifest.py --manifest /tmp/manifest.json \
    --key ~/.config/nasbox-signing/ed25519-private.pem
  ```

- Negative test: with `.sig` absent or invalid `update-check` stops with a
  signature error; once the signature is restored, it returns to "no update".
- Counts after cleaning up the legacy folder rows: 122 `98.169`
  (active `22.856`, tombstone `75.313`, observed `41.987`), 134 `98.574`
  (active `21.826`, tombstone `76.748`, observed `40.711`). The difference of
  405 is local history (tombstones/conflicts), not missing live files.

## Final verification after the 1.25.0 / 3.38.0 deployment

- `--status` → v3.38.0, daemon running, last pass recorded.
- `--capabilities` → 3.38.0 with the chunk/private_rsync capabilities unchanged.
- `--print-config` → `RECOVERY_PENDING=0`, `RECOVERY_ERROR=` empty.
- `--metrics` → daemon active, lock free.
- Clients 122 and 134 → 1.25.0, `doctor` with server 3.38.0 reachable,
  `chunks` backend, lock free.
- Web UI: `/api/delete`, `/api/rename`, `/api/mkdir`, `/api/entry` endpoints and
  the Recovery card on the Status page.
- Go channel: `manifest-go.json` → 1.25.0, `requires_server=3.38.0`, sha256
  `401d9aa6cf196bc185a7d354c1afbf2d0f39930c27bebdef6b279f903b7fed85`.

## Final verification after the 1.24.0 / 3.37.0 deployment

- Client only: the daemon stays at 3.37.0, `--status` and `--capabilities`
  unchanged.
- Clients 122 and 134 → 1.24.0, `nasbox-go version` after the GUI restart.
- «Versions» dialog: details panel with full date, exact bytes and path of the
  copy in the history; date no longer «—» on recent versions.
