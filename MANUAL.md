# NASBox — User Manual

NASBox keeps a folder in sync across your computers through **your own NAS**. Your
files stay at home: no account, no third-party cloud. Change a file on one PC and
it shows up on the others a few seconds later.

This manual is for people who use NASBox. What changed in each version is in the
[CHANGELOG](CHANGELOG.md).

## Contents

1. [How it works](#1-how-it-works)
2. [Installing on the NAS](#2-installing-on-the-nas)
3. [Installing on a PC](#3-installing-on-a-pc)
4. [The window](#4-the-window)
5. [The tray icon](#5-the-tray-icon)
6. [Files: browse, versions, trash, conflicts](#6-files-browse-versions-trash-conflicts)
7. [Pause and speed limit](#7-pause-and-speed-limit)
8. [Folders you don't want to sync](#8-folders-you-dont-want-to-sync)
9. [The web interface](#9-the-web-interface)
10. [Connecting from outside your home](#10-connecting-from-outside-your-home)
11. [Keeping your data safe](#11-keeping-your-data-safe)
12. [NAS maintenance and notifications](#12-nas-maintenance-and-notifications)
13. [Updates](#13-updates)
14. [Troubleshooting](#14-troubleshooting)
15. [Commands and configuration files](#15-commands-and-configuration-files)

---

## 1. How it works

- Each PC has **one** NASBox folder. Whatever you put in it is copied to the NAS and,
  from there, to your other PCs.
- A small program on the NAS (the *daemon*) keeps the **history** of replaced and
  deleted files, serves the web interface and runs periodic maintenance.
- PCs talk to the NAS over **SSH**. There is no NASBox cloud in between.
- If two PCs edit the same file, the newest version wins by default and the other one
  is **kept** — never silently overwritten.

## 2. Installing on the NAS

You need a Linux NAS reachable over SSH with a key, and a shared folder for the data
(usually `/volume1/NASBox` on Synology).

From the [latest release](../../releases/latest) download the daemon for your NAS —
`nasbox-server-linux-arm64` for most ARM NAS models, `nasbox-server-linux-amd64` for
Intel/AMD — and `server.conf.example`. Then:

```bash
chmod +x nasbox-server-linux-arm64
cp server.conf.example server.conf      # set SHARE_ROOT=/volume1/NASBox
./nasbox-server-linux-arm64 -c server.conf --init-repository   # first time only
./nasbox-server-linux-arm64 -c server.conf --start
./nasbox-server-linux-arm64 -c server.conf --status
```

- Keep the program and `server.conf` on a data volume (not in `/tmp`, which many NAS
  models do not allow to run programs from).
- **Start at boot**: on Synology use *Control Panel → Task Scheduler → Triggered Task →
  Boot-up*, running the `--start` command above.
- For NAS models without a suitable binary, the shell-script installer
  (`server/install.sh`) is still available; it is slower but widely compatible.

## 3. Installing on a PC

From the same release page download `nasbox-go-<version>-linux-amd64.tar.gz`
and run its installer. It needs no root and works on any distribution:

```bash
tar xzf nasbox-go-<version>-linux-amd64.tar.gz
cd nasbox-go-<version>-linux-amd64
./install.sh            # ./uninstall.sh removes it (settings and files stay)
```

The program goes to `~/.local/bin`, with menu entries, icon and autostart, so it
can update itself. If you still have the old `.deb` (up to 1.44.4), the installer
tells you to remove it with `sudo apt remove nasbox-go`.

Start **NASBox**. On first run a wizard asks for:

1. the NAS address and user (it finds the NAS by itself on your local network);
2. your password, **once only** — it is used to install the SSH key on the NAS;
3. where you want to see the NAS files on this PC (for example `~/NASBox`).

That folder is a **virtual folder**: a read-write mount of the whole NAS tree
where files appear immediately and download on first open. The real local copy
lives in the hidden backing `~/.local/state/sync-daemon/virtual-backing`. The
wizard installs and starts the mount service (`nasbox-virtual.service`), which
remounts the folder at every login and restarts it if it stalls. If you pick a
folder that already contains files (for example from an older installation),
they are moved into the backing on the same filesystem, so nothing is lost. A
PC updated from an older physical-folder release is converted automatically the
first time the GUI starts (the configuration is backed up first).

After that it runs by itself and lives in the system tray. On a second PC repeat the
same steps and pick the same NAS. The virtual folder needs FUSE
(`fusermount3`, package `fuse3`).

> **Windows**: an *experimental* build is attached to each release
> (`…-windows-amd64-sperimentale.exe`). It has not been tested thoroughly yet: there
> are no automatic updates, so use it for trials only.

## 4. The window

By default the window shows three areas, designed for everyday use:

| Area | What it is for |
|---|---|
| **Status** | Tells you whether everything is in sync, what changed recently, the NAS free space and the **maximum speed**. **What needs you** lists conflicts, held deletions, waiting files and audit differences with the action that resolves each one. |
| **Activity** | One timeline of transfers, your actions and the few things that need a decision, with the filters *Everything*, *Transfers*, *Waiting* and *Problems*. The technical log is one click away. |
| **Files** | One list to browse and search the NAS, download or upload and rename. Right-click any file or folder for *Open*, *Previous versions*, *Keep on this PC* / *Make online-only* and *Rewind to a date…* for that item only. Conflicts, deleted & previous versions and integrity differences open as dialogs, reached from the *What needs you* card, the tray or **Ctrl+K**. Files can also be dragged onto the window. |
| **NAS** | Monitor, devices and storage details. |
| **Settings** | Language and theme, NAS connection, safety, integrity, folders and mirrors, advanced options, version information and updates. Every tab is always available. |

The top bar always offers **Open folder**, **Pause** and **Sync**; while a
transfer runs it also shows **Cancel**. The global shortcuts live in the menu
(*File*, *View*, *Help*): **Ctrl+K** search everywhere, Ctrl+S sync, Ctrl+P
pause, Ctrl+F search in the NAS browser, F5 refresh, Ctrl+1…5 sections, Ctrl+L
technical log. They work even while a text field has the focus.

**Ctrl+K** opens a single field in the middle of the window: type a few letters
of a file, a folder or an action (sync, pause, open folder, audit, add an
external folder…) and press Enter to run the first result. It searches the
files tracked on this PC, not the NAS, so it is instant and works offline.

At the bottom of the sidebar is **More tools** / **Fewer tools**: it only adds
or removes the home counters and the technical actions (preview, audit, undo).
No section or settings tab is hidden by it.

## 5. The tray icon

Clicking the icon shows a short menu:

- the current **status** and the last 3 synced files (click one to open its folder);
- **Show window** and **Open NASBox folder**;
- **Desktop notifications**: a switch (ticked = on) that silences or restores
  every NASBox popup — sync summary, conflicts, errors, updates. The same switch
  is in *Settings → General → Desktop integration*;
- **Sync now**;
- **Pause 1 hour**, **Until tomorrow morning**, **More pauses…** — and **Resume**
  when paused;
- **Limit speed**: a switch (ticked = limited) and **More limits…**;
- **Conflicts to review** (only shown when there are some), **Settings** and **Quit**.

## 6. Files: browse, versions, trash, conflicts

- **Browse NAS**: breadcrumb path, sorting, download, rename, delete (goes to the NAS
  trash) and *download folder*. Each file shows a status: **Synced**, **Uploading**,
  **Downloading**, **Conflict**, **NAS only** or **Not synced**. The status is
  indicative (presence and size); a conflict or an in-flight transfer takes
  precedence. Use **Versions** to restore an earlier copy; **Cancel** on the Status
  screen stops the current transfer batch.
- **Previous versions**: every replaced or deleted file is kept. Open *Files →
  History / Trash* to see and restore them; in your file manager you can also
  right-click a file → **NASBox: previous versions**.
- **Conflicts**: when two PCs edit the same file, the newest version wins by default
  and the other stays available. In *Files → Conflicts* you compare versions, pick one
  or keep both.
- **Search**: type a few letters and find the file among everything that is synced;
  one click opens it.

The space used by history on the NAS is bounded by the daemon's retention rules (days
and maximum size): the oldest versions are removed first.

## 7. Pause and speed limit

- **Pause**: from the top bar or the tray. Stop syncing for an hour, until tomorrow
  morning, or for a duration of your choice; it resumes by itself. In Settings you can
  also schedule a recurring pause (for example at night).
- **Maximum speed**: on the *Status* screen (and in the tray menu) choose
  *Unlimited*, 256 KB/s, 512 KB/s, 1, 2, 5 or 10 MB/s, or a custom value. It applies to
  uploads and downloads and takes effect immediately. Separate upload and download
  limits are in *Settings → Advanced*.

## 8. Folders you don't want to sync

In *Settings → Folders & mirrors* you can:

- choose **which NAS folders** are downloaded to this PC (with the size of each) —
  handy on a laptop with little disk space;
- add **exclusion patterns** (for example `*.tmp`); the most common development
  folders (build output, caches, `.git`…) are already excluded the same way on every PC.

The page shows the **rules that are always active on every PC** (the exact count
is listed there: VCS metadata, build/cache folders, tool caches, editor backups,
Office lock files, system junk) and makes clear that deleting a line from your
own list does not re-enable them. Your list only adds patterns, in both directions.

**Quick profiles** write a prepared bundle of patterns into your list: LaTeX
build files, development/build output, Office temporary files, system junk. The
window shows exactly which patterns the profile contains before you add it, the
lines appear in the editable list, and nothing is saved until you press *Save
exclusions* — so you can drop what you do not want. Patterns that are already
always active are reported as such and not duplicated.

One rule is automatic and needs no profile: a `.log` or `.out` file is skipped
when its LaTeX document is in the same folder (`report.log` beside
`report.tex`/`report.ltx`). Every other `.log`/`.out` — application logs,
compiler output — syncs normally. The LaTeX profile can still exclude them
everywhere if you prefer the blunt rule.

Excluding a folder **never deletes** what is already there.

### The virtual folder

On every normal PC the folder chosen at setup (for example `~/NASBox`) is a
**virtual folder**: a read-write FUSE mount that shows the *whole* NAS tree
without downloading it. The engine keeps the real local copy in a hidden
backing directory, `~/.local/state/sync-daemon/virtual-backing`; browsing and
`stat` are served from the NAS manifest index (no network), and a file's
bytes are downloaded only on first open. The index refreshes itself whenever
the NAS revision moves, so changes from other PCs appear without remounting.

Opening a not-yet-materialized file downloads it into the backing and records
its sync baseline, so the engine does not re-upload it. Edits, creates,
renames and deletes through the folder land in the backing and sync through
the normal engine with all its guards — exactly like editing the folder
directly (deleting a file deletes it everywhere, with the usual guards). The
engine knows placeholder files (`virtual_only` registry): a file that exists
only on the NAS is not read as a local deletion, and if it changes on the NAS
the placeholder simply follows (no download). Materialized files stay on disk
until you evict them; eviction frees space *without* deleting anything on the
NAS:

```bash
nasbox-go virtual-evict path/to/file [...more paths]
nasbox-go virtual-evict path/to/folder   # whole folder, recursively
nasbox-go virtual-evict .                # everything tracked on this PC
```

In the app, the same actions live in *Files*: **Keep on this PC** (pin:
download now, also for a whole folder) and **Make online-only (free space)**
(evict). The *NAS* area shows whether the virtual folder is mounted and
responding, with a restart button if it is stuck. On a normal PC the mount
runs as the systemd user service `nasbox-virtual.service` (restarted at login
and if it stalls); `nasbox-go virtual-service` installs or refreshes it. The
mount can also be started by hand:

```bash
nasbox-go mount                    # start the mount process manually
nasbox-go mount --mountpoint DIR --cache-size-mb 4096
nasbox-go unmount                  # or Ctrl+C in the mount terminal
```

**Without the NAS** the folder is still there: the mount starts from the last
saved index, files already on this PC open normally, and online-only files fail
at once with "network unreachable". When the NAS is back the mount reconnects
and realigns the index by itself.

With `--read-only` the mount uses a separate bounded cache
(`~/.local/state/sync-daemon/virtual-cache`, cap `virtual_cache_max_mb`,
default 2048 MiB, LRU eviction) and refuses writes; consultation (ghost)
mode always mounts the virtual folder read-only. Mutations under excluded
paths are refused by the mount itself (reads stay allowed).

Eviction refuses files with unsynced local edits. Files in
selectively-excluded folders are shown and materialize for reading, but their
edits/deletes are not propagated unless the folder is included in sync;
including it is a Settings change that applies to the backing tree as usual.

On Linux the mount needs FUSE (`fusermount3`, package `fuse3`). If a systemd
user session is not available, run the mount in a terminal or detached with
`setsid nasbox-go mount &`; `nasbox-go unmount` stops it. The *Files* section
is a single list (like Dropbox): right-click any file or folder — in the list
or in search results — for **Open**, **Previous versions**, **Keep on this
PC** / **Make online-only** and **Rewind to a date…**, which rolls back just
that file or folder to its state on a chosen date (preview first, then
confirm). Conflicts, Deleted & previous versions and integrity Differences
open as dialogs from the Home attention card, the tray or the command palette
(`Ctrl+K`); nothing was removed, they are just no longer permanent tabs. The
same per-item rewind is available from a terminal as `nasbox-go rewind --path
<path>` (opens the dialog) or with `--to`/`--execute`. The mount also heals
itself: fetching an online-only file is bounded to 30 seconds per operation
(the program gets an error and stays alive while the download finishes in the
background), and if the mountpoint ever stops responding the mount process
exits and the service restarts it — a file manager must never be left hanging
on the folder.

### Mirroring an external folder

In *Settings → Folders & mirrors* you can mirror a local folder that lives
outside NASBox into a folder on the NAS (one-way, source → NAS). On a virtual
PC the mirror does **not** copy the data into the hidden backing: it creates
hardlinks to the source files (same inode, zero extra disk blocks) and the
normal sync pass uploads every change to the NAS. Source and backing must be
on the same filesystem; otherwise the mirror reports an error instead of
duplicating the files. Adding, editing or deleting files in the source is
reflected on the NAS at the next mirror pass (every ~5 minutes, or immediately
with **Sincronizza cartelle**). The empty-source guard still stops a pass from
deleting the NAS destination when the source looks suspiciously empty.
Mirrored files appear materialized in the virtual folder because their source
must exist locally; they never consume a second copy of the data.

### Converting an old physical installation

Before the virtual folder became the only mode, the client kept a plain
physical `~/NASBox` folder. Those PCs are converted automatically the first
time the GUI starts after the update: the physical folder is renamed to the
hidden backing, the original path becomes the mountpoint, the configuration
is backed up as `client.json.pre-virtual-*` and the mount service is
installed. The same conversion can be done by hand while the GUI is closed:

```bash
nasbox-go unmount
nasbox-go virtual-migrate
# or, from anywhere: close the GUI, migrate, install the service and reopen
nasbox-go virtual-setup
```

`nasbox-go virtual-demigrate` remains only as a manual emergency recovery: it
stops the service, renames the backing tree back to your folder and rewires
the configuration. The automatic conversion does not run again on that PC
(`virtual_legacy_physical` in `client.json`); remove that key to convert it
back to the virtual folder.

**Automatic cleanup of materialized files.** A file downloaded automatically
because you opened it online-only stays on this PC as long as you do not
change it. If you edit it locally, once the edit is synchronized it becomes
eligible and returns online-only after at most 24 hours
(`virtual_auto_evict_hours`, default 24; `0` disables). Unsynced edits are
never evicted, files pinned with **Keep on this PC** are never touched by
this automatic cleanup, and files currently open in a program are skipped
and retried later. Explicit **Make online-only** still works as before.

**File-manager integration.** `nasbox-go integrate` installs the NASBox
actions in Thunar, Nautilus/Caja, Nemo and Dolphin (context menu, multi-file
selection): *Previous versions*, *Keep on this PC* (`nasbox-go pin`),
*Make online-only* (`nasbox-go evict`, alias `virtual-evict`), *Open in
NASBox* (`nasbox-go reveal`) and *Rewind to a date…*. When NASBox is
already open the actions are routed to it over IPC; otherwise `pin`/`evict`
run directly and `versions`/`reveal`/`rewind` start the app with the request.
Errors are reported with the desktop notification if available.

## 9. Consultation mode (ghost)

A PC can be used only to look at what is on the NAS and to transfer individual
files, without keeping a local copy of the whole tree. Start it with:

```bash
nasbox -ghost gui
```

or set `"mode": "ghost"` in `~/.config/sync-daemon/client.json` (useful for
autostart on a dedicated PC). In ghost mode the sync engine never starts: no
watcher, no change feed, no periodic pull and no automatic upload. The window
opens directly on *File → Browse NAS*; the Status, Activity and NAS sections are
hidden.

- The **Go to folder** box opens any shared folder of the NAS tree; it changes
  only what this client shows, not the sync configuration.
- **Download** and **Download folder** copy files into the local folder chosen
  at setup (with both transfer backends).
- **Upload** publishes selected local files into the open NAS folder. New paths
  are journaled as new files; an existing path is replaced with a precondition
  and its previous version is kept in the NAS trash.
- From the shell: `nasbox browse [path]`, `nasbox download <path>` (recursive)
  and `nasbox upload <local-file> [remote-path]`.

The default mode is `normal`: an existing client keeps syncing exactly as before.

## 10. The web interface

The NAS daemon serves a complete web app so you can use your files from any
browser, including your phone. It is Files-first like the desktop client:
**File** (browse with sort and multi-select; a *Eliminati e versioni* view for
the trash and previous versions, with **Ripristina**), **Recenti** (recently
changed files), **Condivisi** (link management), **Cerca** and **Stato**.
In *File* you can preview images (up to 10 MB, rendered by the browser — no
thumbnails are generated on the NAS), text (first 64 KiB), PDF, audio and
video; download; upload by dragging files **or whole folders** (each file is
streamed with its own progress, cancel and retry, never overwriting: a name
collision becomes `name (1).ext`); create folders; rename; delete to the NAS
trash; and share.

Turn it on in `server.conf` on the NAS:

```ini
WEB_LISTEN=0.0.0.0:8080
WEB_USER=yourname
WEB_PASSWORD=a-long-password
```

then restart the daemon (`--restart`) and open `http://your-nas:8080`.

- **Login**: the page shows its own login form (no browser password prompt).
  After login a `NASBOX_SESSION` cookie keeps the session (HttpOnly,
  SameSite=Strict, Secure on HTTPS); mutations also carry a session-bound
  CSRF token and a same-origin check. *Esci* ends the session. The cookie
  expires after 12 hours of inactivity or 7 days; changing `WEB_PASSWORD`
  invalidates all sessions. Scripts can still use HTTP Basic on `/api/*`.
- Without `WEB_PASSWORD` the page is **read-only** and only reachable from the NAS
  itself.
- Files uploaded from the web reach all your PCs like any other file. An empty
  folder created from the web appears on the other PCs once it contains at
  least one file.
- **Delete** moves files and folders to the NAS trash after a confirmation
  showing the size and file count; deleted files remain restorable, while a
  deleted folder is kept as a snapshot under the trash. **Versions** lists the
  previous copies of a file with download and restore.
- **Share links**: the *Condividi* button (or the *Condivisi* page) creates a
  link (1, 7 or 30 days, a custom date, or no expiry) of three kinds:
  **download a file**, **browse/download a folder** (you can navigate its
  subfolders from the link page; internal directories are never listed), or
  **receive-only** (anyone with the link gets an upload page that drops files
  into that folder, named uniquely). An optional password (at least 4
  characters) protects any kind; only a PBKDF2 hash is stored on the NAS, and
  older links are upgraded automatically on first successful use.
  *Condivisi* lists, copies and **revokes** them, with download/upload
  counters (complete downloads only, deduplicated per requester per day).
  Every served download and upload is appended to
  `state/share-downloads.log` on the NAS (timestamp, link id, path, IP, size —
  never the token itself). `WEB_PUBLIC_URL` sets the address written into
  the links.
- Other options: `WEB_MAX_UPLOAD_MB` (default 4096, per file; the browser
  streams one file at a time with at most two concurrent uploads),
  `WEB_TRUST_PROXY=true` (trust `X-Forwarded-For`/`X-Real-IP` from the
  immediate peer — enable only behind a reverse proxy), and `WEB_TLS_CERT` /
  `WEB_TLS_KEY` for HTTPS.
- The web app itself is embedded in the daemon (no external CDN, no npm,
  works offline) with a strict Content-Security-Policy and responsive
  mobile layout. Status metrics are polled only while the *Stato* page is
  visible (every 15 seconds).

> **Important**: the page uses plain HTTP. Use it at home, or behind a VPN or an HTTPS
> *reverse proxy*. **Do not open port 8080 to the Internet** without HTTPS: passwords
> and links would travel in the clear.

## 11. Connecting from outside your home

Away from home a PC reaches the NAS over SSH. In *Settings → General → NAS connection
and SSH* you can enter, besides the home address:

- the **outside address** (DNS name or public IP) and the SSH port;
- an optional **jump host** (another SSH server to go through) if the NAS cannot be
  reached directly.

The client picks the right path by itself: the local network when you are home, the
outside address elsewhere. The simplest and safest way to connect from outside is a
VPN (for example WireGuard or Tailscale) to your home network.

If you run a small VPS or home server you already use as an SSH bastion, an
**outbound reverse tunnel** avoids opening any port on the home router and
adds nothing to the NAS but one `ssh` process: the NAS connects *out* to the
bastion and asks it to listen on localhost only, forwarding to the NAS SSH
port; clients then use the bastion as jump host with target
`127.0.0.1:<tunnel port>`. The repo ships a supervisor script for this
(`tools/nasbox-reverse-tunnel.sh`, run it from the NAS boot task). See
`DEPLOYMENT.md` for the bastion-side hardening notes.

### Moving settings to another PC

In *Settings → General* use **Export configuration** to save every client setting to
one JSON file. On the new PC choose **Import configuration**, select the file and
confirm: NASBox keeps a timestamped backup of the current `client.json`, applies the
settings and restarts.

The export includes NAS addresses, SSH user, folders, exclusions, mirrors, safety and
appearance settings. It does **not** include private SSH keys, passwords or the local
SQLite sync state. The new PC may still need the one-time SSH key authorization.

## 12. Keeping your data safe

NASBox is built so you don't lose files by mistake:

- **History**: nothing is lost in a replacement or a deletion.
- **Rewind**: right-click a file or folder in *Files* → *Rewind to a date…*
  rolls back just that item. The dialog offers a picker with the real
  journal dates (for one item: the dates when that item changed) —
  typing a date still works and takes precedence. The whole-tree rewind is still in the
  *Deleted & previous versions* dialog (opened from *What needs you* or
  **Ctrl+K**), or from a terminal with
  `nasbox-go rewind --to <date> [--path <item>]`. It previews what would be
  restored and deleted and applies it only after confirmation, exactly like
  a sync from that date. Restores whose chunks have been garbage-collected
  are reported as unavailable in the preview and skipped. The rewind
  horizon is the last journal compaction on the NAS.
- **Mass-deletion guard**: if too many files — or most of a folder — disappear in a
  short time, syncing **stops** and asks you to confirm (**Confirm deletions** button).
  A missing "sentinel" folder, usually an unmounted disk, always blocks deletions.
- **Cautious fallback**: if a file cannot be read or is still changing, that pass
  leaves it alone.
- **Integrity check**: *Settings → Integrity* verifies that files match what was
  recorded.
- **Interrupted operations**: if a delete, rename or restore is interrupted (for
  example by a power cut), the next sync lease completes or safely undoes it.
  *Status* and `nasbox doctor` show whether recovery work is pending; an ambiguous
  case is left untouched and reported instead of guessing.

NASBox synchronizes; it is **not a backup**. If you delete a file everywhere and empty
the history, no other copy exists. Keep a separate backup of the NAS.

## 13. NAS maintenance and notifications

At regular intervals (`CHECK_INTERVAL_MINUTES` in `server.conf`) the daemon:

- applies the **history retention** rules (days and maximum size);
- frees internal data that is no longer needed and verifies it weekly;
- makes a **daily copy** of its records (it keeps 7) in `state/backup`;
- checks that the files on disk and the daemon's list agree, and tells you if not.

To get a phone alert, set an **ntfy**-compatible address (or any plain-text webhook) in
`server.conf`:

```ini
NOTIFY_URL=https://ntfy.sh/a-long-secret-topic
NOTIFY_DISK_PERCENT=90
```

You get a message (at most one per kind per day) if the disk passes the threshold, if
the check finds damaged data, or if disk and records disagree. Messages contain only
numbers, never file names. All options, with their defaults, are described in
`server.conf.example`.

**Is everything healthy?** `nasbox-server --self-check` prints one `CHECK_*=ok|fail`
line per item (daemon, journal, last pass, free space, chunk quota, stale lock) and
exits non-zero if something needs attention. Add `--quick` to skip the journal check,
which opens the SQLite index and therefore touches the disk. Point a DSM scheduled
task, every 30 minutes, at `tools/nasbox-watchdog.sh`: it runs the quick check,
restarts the daemon when it is stopped, logs the result and runs the full check once
a day. Keep it at 30 minutes or more: executing a full check on the archive every few
minutes keeps the hard disks from spinning down. Without a watchdog, a dead daemon
stays dead until someone opens the app.

**Abandoned lock.** If a PC is suspended or loses the network while it holds the
global transfer lock, the lock can stay held. Clients from 1.27.0 send a heartbeat
every 30 seconds; set `SYNC_LOCK_MAX_AGE_MINUTES=120` and the daemon will stop a
`--transfer-wait` process that has been silent that long (the next sync recovers the
interrupted operation from its journal). Older clients are never force-released.

**Web access log.** Every request to the web UI and API is written to
`state/access.log` (timestamp, client, method, path, status, bytes, duration, user).
Share links appear as `/s/[token]` and the query string is dropped, so tokens and
paths with parameters never end up in the file. It rotates by size:
`ACCESS_LOG_MAX_BYTES` (default 5 MB) with `ACCESS_LOG_KEEP` generations
(default 3); `--status` shows the current size.

## 14. Updates

- **PC**: the app checks at startup and every few hours, verifies the detached
  Ed25519 signature of the manifest and the artifact hash, and goes back to the
  previous version by itself if the new one fails to start. A manifest without a
  valid signature is refused. A copy in a folder you cannot write (such as
  `/usr/bin` from the old `.deb`) cannot update itself: reinstall with `install.sh`. Manual check:
  *Settings → About → Check for updates*.
- **NAS**: the daemon can be updated from the app (*Settings → About → Check for
  server update*) after you confirm.

## 15. Troubleshooting

First thing to try:

```bash
nasbox-go doctor
```

It checks the connection, the SSH key, locks on the NAS, the daemon version and the
latest errors, and tells you what to do.

| Symptom | What to check |
|---|---|
| "NAS unreachable" | Is the NAS on? Are you on the network? Does `ssh user@nas` work from a terminal? Check the address and port in *Settings → NAS connection*. |
| "NAS busy" | Another PC is syncing: it is normal and it retries by itself. If it lasts, look at *NAS*. |
| Syncing stops with a red warning | It is the mass-deletion guard: review the preview and confirm only if it is intended. |
| A file does not sync | It may be excluded, open in another program, or have an invalid name. See *Activity*. |
| The tray menu does not appear | Some desktops need an extension for status icons (GNOME) or a plugin (XFCE). You can still use the window. |
| The web page keeps asking for the password | Check `WEB_USER` and `WEB_PASSWORD` in `server.conf`; after 5 wrong attempts the block lasts 10 minutes. |

If you need help, open an issue on the project page and attach the output of
`nasbox-go doctor` (it contains no passwords).

## 16. Commands and configuration files

```
nasbox-go gui                      open the app (single instance)
nasbox-go sync                     one sync pass
nasbox-go doctor [--json]          diagnostics (read-only)
nasbox-go diagnostics-bundle       support bundle for bug reports
nasbox-go status | show            status / bring the window to the front
nasbox-go versions <file...>       previous versions of a file (first path opens)
nasbox-go preview --manifest <f>   classify a manifest snapshot locally
nasbox-go undo                     restore locally deleted files from trash
nasbox-go confirm-delete           approve held-back mass deletions
nasbox-go browse [path]            list a NAS folder
nasbox-go download <path>          download a NAS file (alias: browse-download)
nasbox-go upload <file> [remote]   upload a file to the NAS
nasbox-go remote-history           history entries stored on the NAS
nasbox-go remote-restore <p> <sfx> restore a NAS history version locally
nasbox-go prune-trash              empty the local trash
nasbox-go prune-tombstones         forget old deletion markers
nasbox-go mount [--mountpoint D]   start the virtual folder mount manually
nasbox-go unmount [D]              unmount the virtual folder
nasbox-go virtual-setup            convert a legacy physical folder to virtual and install the service
nasbox-go virtual-service          (re)install the mount service
nasbox-go pin <path...>            keep on this PC (download into the backing)
nasbox-go evict <path...>          make online-only (alias: virtual-evict)
nasbox-go reveal <path...>         show the file in the NASBox Files view
nasbox-go rewind --to <data> [--path <item>] [--execute]  preview/apply a rewind to a past date (one item only with --path)
nasbox-go audit                    consistency audit against the NAS
nasbox-go find-nas                 locate the NAS on the network
nasbox-go server-check             probe the NAS daemon
nasbox-go bootstrap-check          check repository binding
nasbox-go update-check | update-install
nasbox-go server-update-check | server-update-install <ver>
nasbox-go integrate [--remove]     file-manager menu entries (5 actions, multi-select)
```

Prefix any command with `-ghost` for browse-only mode (no automatic sync,
download or upload; some mutating commands are refused).

| What | Where |
|---|---|
| PC configuration | `~/.config/sync-daemon/client.json` |
| PC state, log and trash | `~/.local/state/sync-daemon/` |
| Auto-eviction grace (online-only files) | `virtual_auto_evict_hours` in `client.json` (default 24; `0` disables) |
| NAS configuration | `server.conf` (next to the program) |

On the NAS the useful commands are `--status`, `--print-config`, `--self-check`, `--restart`, `--stop`
and `--run-once` (runs maintenance right now). `--search QUERY [--limit N] [--path PREFIX]`
searches the live NAS manifest (all files on the NAS, not only those synced on this
PC); the desktop client uses it automatically when the daemon advertises the
`manifest_search_v1` capability and falls back to the local index otherwise.
