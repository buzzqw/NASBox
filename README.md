<div align="center">

# NASBox

### Your cloud. Your NAS. No subscription.

**A calm, self-hosted Dropbox alternative for the files you actually care about.**

Sincronizza i tuoi PC, sfoglia il NAS dal browser, recupera le versioni precedenti e
mantieni il controllo dei tuoi dati — senza account, cloud di terze parti o canoni mensili.

[![Release](https://img.shields.io/github/v/release/buzzqw/NASBox?style=for-the-badge)](https://github.com/buzzqw/NASBox/releases/latest)
[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white&style=for-the-badge)](https://go.dev/)
[![License](https://img.shields.io/github/license/buzzqw/NASBox?style=for-the-badge)](LICENSE)
[![Platform](https://img.shields.io/badge/Linux-X11%20%2F%20Wayland-2F855A?style=for-the-badge)](#requirements)

**[Download](https://github.com/buzzqw/NASBox/releases/latest)** ·
**[User manual](MANUAL.md)** ·
**[Deployment guide](DEPLOYMENT.md)** ·
**[Security](SECURITY.md)**

</div>

---

## Why NASBox?

Most cloud drives ask you to trade convenience for control. NASBox keeps both.

- **Your files stay yours.** They live on your NAS and your computers. There is no
  NASBox cloud, no account and no subscription.
- **Sync that feels immediate.** Local changes are picked up by the filesystem
  watcher; the NAS change feed wakes the other PCs within seconds.
- **Mistakes are recoverable.** Replaced and deleted files are kept in history,
  with mass-deletion guards and conflict copies instead of silent overwrites.
- **One interface, not a toolbox.** A compact desktop client for everyday work and
  a browser UI when you are away from your PC.
- **Small footprint.** Built in Go, designed for modest NAS hardware and large
  real-world folders.

> **NASBox synchronizes; it is not a backup.** Keep a separate copy of the NAS.

## What you get

| | |
|---|---|
| **Desktop client** | A single Go/Fyne application for Linux X11 and Wayland, with system tray, shortcuts, command palette and optional desktop integration. |
| **NAS daemon** | One small binary for ARM64 and x86-64, with journal, manifest, SQLite index, chunk store, retention, web UI and automatic maintenance. |
| **Browser access** | Browse, search, preview, upload, download, restore versions and create expiring share links from any browser. |
| **Chunk transfers** | Network deduplication, compression when useful, resumable checkpoints and bandwidth limits. The historical `rsync` backend remains available. |
| **Safety tools** | Delete confirmation, cumulative guards, conflict history, integrity audits, persistent recovery intents and **rewind** to a past date — the whole tree, or just the file/folder you right-clicked in *Files* (preview first, then apply). |
| **Consultation mode** | `nasbox-go -ghost gui` browses, downloads and uploads without starting the sync engine. |
| **Virtual folder (the only mode)** | The folder you choose on each PC *is* a read-write mount of the whole NAS tree: files are placeholders fetched on first open and evicted back to online-only with **Make online-only**, while **Keep on this PC** pins them locally. Edits sync like normal files through a hidden local backing. Ghost mode is the same mount read-only. |
| **Portable settings** | Export every client setting to one JSON file and import it on another PC with one click. The current configuration is backed up before import; private keys and sync state stay local. |

## Built for real life

### Two PCs, one source of truth

Edit a document on the desktop, open it unchanged on the laptop a moment later.
Photos, projects and shared folders converge without manually copying files around.

### Work from anywhere

At home, the client uses the LAN. Away from home, it can use a configured WAN address
or SSH bastion and recover when the network route changes.

### The browser is enough when you are away

Open the NAS UI to find a file, preview it, upload a missing document or download a
copy. Share a single file with a link that expires and can be revoked.

### A delete is not the end of the story

Browse the local or NAS history, restore an earlier version and keep the current
one safe. If a folder is deleted by mistake, NASBox stops and asks instead of
silently emptying every PC.

### Big folders stay manageable

Choose which folders are mirrored, pause sync for an hour or until tomorrow, cap
transfer speed and keep tool caches or build output out of the sync with ready-made
exclusion profiles.

## A calm interface

The desktop client keeps the everyday path short:

**Home → Files → Settings** — everything else is reached from where it is needed:

- **Home** tells you what needs a decision: conflicts, held deletions, waiting
  files, audit differences and a dead virtual mount each appear as one card with
  the action attached.
- **Files** is a single list, like Dropbox's: browse and search, and right-click
  any file or folder for *Open*, *Previous versions*, *Keep on this PC* /
  *Make online-only* and *Rewind to a date…* (that item only). Conflicts,
  deleted/previous versions and integrity differences open as dialogs from the
  Home card, the tray or the palette — same functions, no permanent tabs.
- **Activity** (what moved, with the technical log one toggle away) and the
  **NAS** details (health, devices, storage, virtual-mount state) are one click
  from the Home cards or the palette, and can stay out of the sidebar until
  you ask for them (*More tools*).
- **Settings** keeps connection, sync, safety, integrity and advanced controls
  reachable without hiding sections behind an “expert mode”.

The virtual mount service restarts itself if it is ever killed, and the app
flags a stale mount on Home with a one-click restart — a blocked folder should
never be something you have to debug.

Press **Ctrl+K** to find a file, folder or action from anywhere. Search in
*Files* asks the NAS manifest first (so it finds every file on the NAS, even
those never downloaded on this PC) and falls back to the local index when the
nas is unreachable. A file opened online-only stays local while unchanged; if
you edit it, it returns online-only within 24 hours after the edit is synced —
pinned files are never touched. With `nasbox-go integrate`
the same pin/evict/versions/rewind actions live in the file manager's
right-click menu, including multi-file selections.

## Ghost mode: browse without syncing

Sometimes you want the NAS files without turning a PC into another synchronized
copy. **Ghost mode** opens the client, lets you browse and move files manually, and
keeps the sync engine completely idle: no filesystem watcher, no change feed, no
automatic upload, download or delete.

```bash
# Per-session consultation mode
nasbox-go -ghost gui

# Or use the launcher installed by install.sh
nasbox-ghost
```

Typical uses:

- a borrowed or shared PC where you do not want a full local mirror;
- a support or consulting machine that only needs to fetch a few files;
- a kiosk or secondary desktop that should not react to background changes;
- troubleshooting the NAS without starting another sync client.

Ghost mode is **not read-only**: browsing, downloading and explicit uploads still
work. What it refuses are commands that start or alter the sync engine:

```text
sync · undo · confirm-delete · remote-restore · prune-trash
```

For a dedicated consultation installation, set `"mode": "ghost"` in `client.json`
so the GUI starts in ghost mode at every login, including autostart.

## Quick start

### 1. On the NAS

Download `nasbox-server-linux-arm64` (most Synology/QNAP boxes) or
`nasbox-server-linux-amd64` and `server.conf.example` from the
[latest release](https://github.com/buzzqw/NASBox/releases/latest), then:

```bash
chmod +x nasbox-server-linux-arm64
cp server.conf.example server.conf      # set SHARE_ROOT=/volume1/NASBox
./nasbox-server-linux-arm64 -c server.conf --init-repository
./nasbox-server-linux-arm64 -c server.conf --start
./nasbox-server-linux-arm64 -c server.conf --status
```

Keep the binary and configuration on a data volume, not in `/tmp`. On Synology,
start it at boot with *Control Panel → Task Scheduler → Triggered Task → Boot-up*.

### 2. On each PC

From the [latest release](https://github.com/buzzqw/NASBox/releases/latest), download
`nasbox-go-<version>-linux-amd64.tar.gz` and run its installer — no root needed:

```bash
tar xzf nasbox-go-<version>-linux-amd64.tar.gz
cd nasbox-go-<version>-linux-amd64
./install.sh            # ./uninstall.sh removes it again
```

`install.sh` puts everything in your home folder:

| What | Where |
|---|---|
| Program | `~/.local/bin/nasbox-go` (and the `nasbox-ghost` launcher) |
| Menu entries | *NASBox* and *NASBox GHOST* in `~/.local/share/applications` |
| Autostart at login | `~/.config/autostart/nasbox-go.desktop` |
| Icon | `~/.local/share/icons/hicolor/scalable/apps/nasbox-go.svg` |

From there the app **updates itself**. Running `install.sh` again repairs or
reinstalls; on a PC with the virtual folder it also points the mount service at
the installed program and restarts it.

Start **NASBox** from the menu. The first-run wizard asks for the NAS address and
SSH user, sets up the key and asks where you want the NAS files on this PC (for
example `~/NASBox`). That folder is a **virtual folder**: the whole NAS tree is
visible at once, files are placeholders that download on first open, and the
wizard starts the mount service that keeps the folder mounted at every login.
If the folder already contains files (for example from an older installation),
they are moved into the hidden local backing, so nothing is lost. A PC updated
from an older physical-folder release is converted automatically the first time
the GUI starts; a backup of the configuration is written first. Drop a file into
the folder: the other PCs follow.

#### Coming from the old `.deb`

Releases up to 1.44.4 shipped a `.deb` that installed into `/usr/bin`, where the
app cannot update itself; it is no longer built. To switch:

```bash
# quit NASBox (tray icon → Quit), then:
./install.sh                 # from the extracted archive; it detects the .deb
sudo apt remove nasbox-go    # removes /usr/bin/nasbox-go and the system autostart
```

Settings, sync state and files are kept: nothing has to be configured again.

#### Uninstalling

```bash
./uninstall.sh               # or: ~/path/to/install.sh --uninstall
```

It removes the program, menu entries, autostart and the virtual-folder mount
service. Settings (`~/.config/sync-daemon`), sync state
(`~/.local/state/sync-daemon`) and your files stay where they are.

### 3. From a browser

Set `WEB_LISTEN`, `WEB_USER` and `WEB_PASSWORD` in `server.conf`, restart the daemon
and open `http://<nas>:8080`. The web app is Files-first like the desktop client
(Files with trash and versions/restore, Recent, Shared, Search, Status), with
in-page login and sessions, browser-side previews, streaming per-file and folder
uploads with progress, and share links with PBKDF2 passwords. Without
`WEB_PASSWORD`, the UI is read-only and loopback-only. `WEB_TLS_CERT` and `WEB_TLS_KEY` enable HTTPS.

Use it at home, behind a VPN or behind an HTTPS reverse proxy. Do not expose port
8080 to the Internet without TLS.

## Under the hood

NASBox is deliberately lean:

- **Virtual folder first.** The synced tree lives in a hidden local backing and the
  folder you use is a FUSE mount of it: online-only placeholders download on open,
  eviction frees space without deleting anything on the NAS.
- **Mirrors without a second copy.** An external folder mirrored into the NAS is
  hardlinked to its source in virtual mode (same filesystem), so it costs no extra
  disk blocks while the normal sync uploads its changes.
- **Event-driven sync**, not a scheduled copy job. The 12-hour daemon timer is only
  housekeeping: retention, drift audit and chunk maintenance.
- **Chunk protocol by default.** Files are split into content-addressed chunks;
  only missing chunks cross the network, transfers can resume and bandwidth is
  configurable.
- **SQLite state.** The client tracks baselines, tombstones, observations and undo
  history without rebuilding the whole manifest on every event.
- **Persistent recovery.** Interrupted publish, delete, rename and restore operations
  leave intents that the next lease can complete idempotently.
- **Safe rsync compatibility.** The optional backend avoids options unsupported by
  the NAS system rsync 3.1.2.

## Safe by design

- PC ↔ NAS traffic goes through SSH.
- Failed web logins are rate-limited and mutations require same-origin protection.
- Share links use 192-bit random tokens, can expire or be revoked and are served as
  attachments.
- Mass deletions stop sync until confirmed.
- Conflicts keep the losing copy recoverable.
- Client updates verify an Ed25519 signature and SHA-256 before installation, with
  rollback if the new binary fails to start.
- The daemon updater verifies the running version and restores the previous binary
  on failure.

## Performance on real hardware

On a Synology DS420j with 4 cores, 988 MB RAM, rotational ext4 and about 98,000 tracked
files, sampled 2026-11-29:

| Metric | Reading |
|---|---:|
| Daemon RSS | ~11 MB |
| Daemon CPU at rest | ~0.0% |
| Change-feed helper | ~8 MB, only while waiting |
| Threads | 9 for the daemon |
| Chunk store | 506 objects, 169 MB |

The expensive work — hashing, chunking and SSH transfer — runs on the clients, not
in the NAS daemon. Chunk GC/fsck run in the nightly window at `nice=10`.

## Everyday commands

```bash
nasbox-go gui                       # open the app
nasbox-go sync                      # run one sync pass
nasbox-go doctor --json             # check setup, SSH, locks and daemon
nasbox-go browse [path]             # browse the NAS
nasbox-go upload <file> [path]      # publish a file
nasbox-go download <path>           # download a file or folder
nasbox-go versions <file...>        # previous versions
nasbox-go pin <path...>             # keep on this PC (download + pin)
nasbox-go evict <path...>           # make online-only (free space)
nasbox-go reveal <path...>          # show the file in the Files view
nasbox-go integrate                 # file-manager actions (Thunar/Nautilus/Nemo/Dolphin)
nasbox-go rewind --to <date> [--path <file-or-folder>] [--execute]
                                    # roll back (preview unless --execute)
nasbox-go virtual-setup             # (re)convert an old physical folder to the virtual layout
nasbox-go virtual-service           # (re)install the mount service on a virtual PC
nasbox-go virtual-evict <path>      # make a file/folder online-only
nasbox-go mount | unmount           # start/stop the virtual mount manually
nasbox-go status | show             # sync status / bring the window forward
nasbox-go confirm-delete            # approve a blocked mass deletion
nasbox-go update-install            # install the checked client update
```

On the NAS:

```bash
nasbox-server --status
nasbox-server --capabilities
nasbox-server --metrics
nasbox-server --self-check
nasbox-server --run-once
nasbox-server --restart
```

Run `nasbox-go` without arguments for the full client command list.

## Requirements

- **NAS:** Linux, ARM64 or x86-64, reachable over SSH with a key and a shared folder
  for the data (typically `/volume1/NASBox` on Synology).
- **PC:** Linux with `ssh`; the desktop app supports X11 and Wayland.
  The virtual folder needs FUSE (`fusermount3`, package `fuse3`) and a user
  systemd session for the mount service (otherwise start `nasbox-go mount` at
  login). No root is needed to install or update the app.
- **Windows:** experimental client build, not yet validated on real Windows hardware
  and without automatic updates.
- **Optional:** `rsync` is needed only when the `rsync` backend is selected. The
  default `chunks` backend does not require it.

## Updates

The desktop app checks at startup and every few hours. It verifies the signed
`go-stable` manifest and artifact hash, then rolls back automatically if the new
version fails to start twice. A copy in a folder the user cannot write (such as
`/usr/bin` from the old `.deb`) cannot update itself: reinstall it with `install.sh`.

Manual checks:

```bash
nasbox-go update-check
nasbox-go server-update-check
```

## Building from source

```bash
cd client-go
go vet ./... && go test ./...
go build -trimpath -ldflags='-s -w' -o nasbox-go ./cmd/nasbox
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o nasbox-server ./cmd/nasbox-server
```

Install the binary you just built, or package it the way releases are:

```bash
client-go/install.sh client-go/nasbox-go           # install from the checkout
packaging/build-tarball-go.sh client-go/nasbox-go  # dist/nasbox-go-<ver>-linux-amd64.tar.gz
packaging/test-tarball-install.sh dist/nasbox-go-*-linux-amd64.tar.gz
```

Sources live in `client-go/cmd/nasbox` and `client-go/cmd/nasbox-server`. See
[CONTRIBUTING.md](CONTRIBUTING.md) before opening a change.

## Support the project

NASBox is free software. If it is useful to you, you can support its development:

[![Donate with PayPal](https://img.shields.io/badge/Donate-PayPal-00457C?style=for-the-badge&logo=paypal&logoColor=white)](https://www.paypal.com/donate/?business=azanzani%40gmail.com&item_name=NASBox)

Bug reports and suggestions are welcome as GitHub issues.

## License

NASBox is released under the [MIT License](LICENSE).
