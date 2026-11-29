# NASBox Go — source

This folder contains the source of both NASBox programs, written in Go:

- `cmd/nasbox` — the desktop client (Fyne GUI, Linux X11/Wayland and an
  experimental Windows build), including the tray app and the `-ghost`
  consultation mode.
- `cmd/nasbox-server` — the NAS daemon (ARM64 and x86-64), with the journal,
  manifest, SQLite index, chunk store, web UI/API and automatic maintenance.
  The default transfer backend is `chunks`; `rsync` is optional.

The current release is client **1.28.6** and daemon **3.39.4**.

- **To use NASBox**: read the [user manual](../MANUAL.md) and download the
  binaries from the [latest release](../../releases/latest).
- **To deploy it**: see [DEPLOYMENT.md](../DEPLOYMENT.md).
- **To build it and contribute**: see the [main README](../README.md), the
  [changelog](../CHANGELOG.md) and [CONTRIBUTING.md](../CONTRIBUTING.md).

```bash
go vet ./... && go test ./...
go build -trimpath -ldflags='-s -w' -o nasbox-go ./cmd/nasbox            # needs CGO
CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o nasbox-server ./cmd/nasbox-server
```

Use `GOOS=linux GOARCH=arm64` when building the daemon for an ARM NAS.
