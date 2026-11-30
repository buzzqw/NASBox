# NASBox — your cloud, on your NAS

NASBox keeps a folder in sync across your computers through **your own NAS**.
Your files stay on your hardware: no account, no subscription, no third-party
cloud. Think of it as a self-hosted Dropbox. Both the desktop client and the NAS
daemon are written in **Go**; the current release is client **1.32.0** and daemon
**3.40.0**.

- **Sync that just works** — edit a file on one PC and it appears on the others
  within seconds, at home or over the Internet through SSH.
- **Nothing is lost by accident** — replaced and deleted files are kept in a
  history you can browse and restore, both on the PCs and on the NAS.
- **A calm interface** — a compact Status banner and a simple Status / Files /
  Settings view by default; the extra tools are one click away.
- **Browser access** — browse, search, preview, upload, download and manage files
  from any browser, and share a file with a link that expires.
- **Safe by default** — mass-deletion guards, no silent conflict overwrites and
  fail-closed recovery after an interrupted operation.

> Guides: [User manual](MANUAL.md) · [Changelog](CHANGELOG.md) · [Security](SECURITY.md)

## What you get

| | |
|---|---|
| **Desktop client (Go)** | One Fyne binary for Linux (X11 and Wayland) with a system tray; an experimental Windows build is also published. |
| **NAS daemon (Go)** | One small binary for ARM64 and x86-64 NAS boxes. Runs on a 12-hour timer with a journal, manifest, SQLite index and chunk store; serves the web UI, applies retention and performs nightly maintenance. |
| **Web UI / API** | Served by the daemon: browsing, search, previews, upload, download, versions, share links and a Status page. |

Transfers use the **chunks** backend by default: network deduplication, zlib
compression when it helps, resumable checkpoints and bandwidth limits. The
`rsync` backend is still available if you prefer it.

## Load on the NAS

NASBox is deliberately small on the NAS. Reference readings from a Synology
DS420j (4 cores, 988 MB RAM, rotational ext4, ~98,000 tracked files), sampled
2026-11-29:

| Metric | Reading |
|---|---|
| Daemon resident memory | ~11 MB RSS — the ~1.27 GB VSZ is Go's reserved address space, not RAM |
| Daemon CPU | ~0.0% at rest; ~1.4% average since boot, iowait ~1.1% |
| Threads | 9 for the daemon, 5–6 for each change-feed helper |
| Change-feed helpers | ~8 MB each, only while a client is waiting |
| Load average | 0.39 / 0.22 / 0.17 on 4 cores |
| RAM | 988 MB total, ~308 MB available |
| Chunk store | 506 objects, 169 MB with 1 MiB chunks |
| Volume | 76% used (13.5 TB of 17.8 TB) |

**File sync is event-driven, not scheduled.** Local changes are picked up by
the filesystem watcher with a 2-second debounce, and the NAS change feed wakes
waiting clients as soon as the manifest revision moves — normally within
seconds. The 12-hour timer is **only housekeeping** (retention, drift audit and
chunk maintenance); it has nothing to do with how often files sync.

The expensive work — hashing, chunking and SSH transfers — runs in the **client**
processes, not in the daemon. In that housekeeping pass the manifest is rendered
once, the drift audit runs at most daily, and chunk GC/fsck run only inside the
03:00–07:59 window at `nice=10`. SQLite gets `PRAGMA optimize` daily and a
throttled `VACUUM` only when free pages exceed ~8 MB and 20% of the file. Your
numbers will depend on hardware and workload: `nasbox-server --metrics` and
`--status` give a live reading on your NAS.

## Quick start

### 1. On the NAS

Download `nasbox-server-linux-arm64` (most Synology/QNAP boxes) or
`nasbox-server-linux-amd64` and `server.conf.example` from the
[latest release](../../releases/latest), then:

```bash
chmod +x nasbox-server-linux-arm64
cp server.conf.example server.conf      # set SHARE_ROOT=/volume1/NASBox
./nasbox-server-linux-arm64 -c server.conf --init-repository   # first time only
./nasbox-server-linux-arm64 -c server.conf --start
./nasbox-server-linux-arm64 -c server.conf --status
```

Keep the binary and `server.conf` on a data volume, not in `/tmp`. On Synology,
start it at boot with *Control Panel → Task Scheduler → Triggered Task →
Boot-up*, running the `--start` command above.

### 2. On each PC

From the [latest release](../../releases/latest) download either the `.deb`
package (Debian/Ubuntu) or the standalone `nasbox-go-<version>` binary (any
Linux distribution, no root needed):

```bash
# Option A — Debian / Ubuntu package:
sudo apt install ./nasbox-go_<version>_amd64.deb

# Option B — standalone binary from the release:
chmod +x nasbox-go-<version>
mkdir -p ~/.local/bin
cp nasbox-go-<version> ~/.local/bin/nasbox-go
~/.local/bin/nasbox-go gui
```

For desktop integration (menu entry, icon, autostart, `nasbox-ghost` launcher),
run `client-go/install.sh ./nasbox-go-<version>` from a source checkout instead;
the standalone binary works on its own but does not install those files.

Start **NASBox**. The first-run wizard asks for the NAS address and user, sets up
the SSH key for you (the password is needed only once) and chooses the local folder.
Drop files in it and they sync. Repeat on the other PCs, pointing at the same NAS.
See [DEPLOYMENT.md](DEPLOYMENT.md) for a real-world setup.

### 3. From a browser (optional)

Set `WEB_LISTEN`, `WEB_USER` and `WEB_PASSWORD` in the NAS `server.conf`, restart
the daemon (`--restart`) and open `http://<nas>:8080`. Without `WEB_PASSWORD` the
page is read-only and loopback-only. `WEB_PUBLIC_URL` sets the address in share
links; `WEB_TLS_CERT` / `WEB_TLS_KEY` enable HTTPS. Use it at home or behind a
VPN / HTTPS reverse proxy — never expose port 8080 without TLS.

## Requirements

- **NAS**: Linux, ARM64 or x86-64, reachable over SSH with a key, with a shared
  folder for the data (typically `/volume1/NASBox` on Synology).
- **PC**: Linux with `ssh`; the desktop app supports X11 and Wayland. The Windows
  build is experimental and has no automatic updates.
- **Optional**: `rsync` is used only if you select the `rsync` transfer backend;
  the default `chunks` backend does not need it.

## Everyday use

The window has **Status**, **Activity**, **Files**, **NAS** and **Settings**,
always one click away. **More tools** only adds the home counters and the
technical actions; it never hides a section. Highlights:

- The home screen keeps a compact sync banner and **What needs you**: conflicts,
  deletions waiting for a decision, files waiting for a retry and audit
  differences, each with its action. The banner turns yellow until that list is
  empty, so "all synced" is never shown while something needs attention.
- NAS health (CPU, RAM, uptime, disk, devices — from the existing metrics poll)
  and a seven-day local activity summary.
- Press **Ctrl+K** for one field that finds a file, a folder or an action
  (sync, pause, open folder, audit…) and runs it with Enter.
- Search from the Files browser; browse the NAS, restore versions or deleted files from
  *Files → History / Trash*, resolve edits in *Files → Conflicts*, and inspect the
  last full integrity audit in *Files → Differences*.
- Pause from the tray for an hour or until tomorrow, cap the transfer speed with
  one click, and choose which NAS folders are mirrored to this PC.
- **Ghost mode** (`nasbox-go -ghost gui`) browses, downloads and uploads files
  without starting the sync engine.
- Newest wins a conflict, but the other copy is kept; mass deletions stop sync
  until you confirm them. SQLite gets daily `PRAGMA optimize` and a throttled
  `VACUUM` only when it actually reclaims space.

> NASBox synchronizes; it is **not a backup**. Keep a separate copy of the NAS.

## Updates

The desktop app checks at startup and every few hours. It verifies the Ed25519
signature of the `go-stable` channel manifest and the artifact hash, and rolls
back by itself if a new version fails to start twice. The daemon can be updated
from *Settings → About* after confirmation; `.deb` installs update via your
package manager. Manual checks: `nasbox-go update-check` / `server-update-check`.

## Command line highlights

```
nasbox-go gui                       open the app (single instance)
nasbox-go sync                      run one sync pass
nasbox-go doctor [--json]           check setup, SSH, locks and daemon
nasbox-go browse [path]             browse the NAS (works in ghost mode)
nasbox-go upload <file> [path]      publish a file to the NAS
nasbox-go download <path>           download a file or folder
nasbox-go versions <file>           previous versions of a file
nasbox-go status | show             sync status / bring the window forward
nasbox-go confirm-delete            approve a blocked mass deletion
nasbox-go update-install            install the checked client update
```

On the NAS: `nasbox-server --status`, `--print-config`, `--self-check`,
`--capabilities`, `--metrics`, `--run-once`, `--restart`. Run `nasbox-go` with no
arguments for the full client command list.

## Security

- PC ↔ NAS traffic goes through SSH. There is no NASBox cloud and no account.
- The web UI is read-only and loopback-only until a password is set; failed
  logins are rate-limited. Share links are random, can expire or be revoked, and
  always download as attachments.
- Deletions are guarded, interrupted operations recover from persistent intents,
  and an ambiguous case is reported rather than guessed.
- Please report vulnerabilities as described in [SECURITY.md](SECURITY.md).

## Building from source

Sources live in `client-go/cmd/nasbox` (desktop, Fyne) and
`client-go/cmd/nasbox-server` (daemon); see [client-go/README.md](client-go/README.md).

```bash
cd client-go
go vet ./... && go test ./...
go build -trimpath -ldflags='-s -w' -o nasbox-go ./cmd/nasbox                    # desktop, needs CGO
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o nasbox-server ./cmd/nasbox-server
```

Contributions are welcome; see [CONTRIBUTING.md](CONTRIBUTING.md).

## Support the project

NASBox is free software. If it is useful to you, you can support its development:

[![Donate with PayPal](https://img.shields.io/badge/Donate-PayPal-00457C?style=for-the-badge&logo=paypal)](https://www.paypal.com/donate/?business=azanzani%40gmail.com&item_name=NASBox)

The client also links to the [GitHub project](https://github.com/buzzqw/NASBox)
and this donation page from its sidebar and About tab. Bug reports and suggestions
are welcome as GitHub issues.

## License

See [LICENSE](LICENSE).
