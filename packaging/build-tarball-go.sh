#!/usr/bin/env bash
# Costruisce l'archivio di installazione Linux del client NASBox Go.
#   packaging/build-tarball-go.sh <binario nasbox-go> [arch]
# Produce dist/nasbox-go-<versione>-linux-<arch>.tar.gz con il binario,
# install.sh/uninstall.sh, il launcher GHOST e l'icona. install.sh installa
# per l'utente in ~/.local (nessun root): solo li' il client si aggiorna da
# solo. Sostituisce il vecchio .deb, che metteva il binario in /usr/bin.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BINARY="${1:?uso: build-tarball-go.sh <binario> [arch]}"
ARCH="${2:-amd64}"
VERSION="$("$BINARY" version | awk '{print $NF}')"
NAME="nasbox-go-${VERSION}-linux-${ARCH}"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
PKG="$WORK/$NAME"
mkdir -p "$PKG/packaging"
install -m 0755 "$BINARY" "$PKG/nasbox-go"
install -m 0755 "$ROOT/client-go/install.sh" "$PKG/install.sh"
install -m 0755 "$ROOT/client-go/uninstall.sh" "$PKG/uninstall.sh"
install -m 0755 "$ROOT/client-go/packaging/nasbox-ghost" "$PKG/packaging/nasbox-ghost"
install -m 0644 "$ROOT/client-go/packaging/nasbox-go.svg" "$PKG/packaging/nasbox-go.svg"
cat > "$PKG/LEGGIMI.txt" <<TXT
NASBox ${VERSION} - client Linux (${ARCH})

Installazione (senza root, in ~/.local):
    ./install.sh

Disinstallazione (configurazione e file restano):
    ./uninstall.sh

Il programma si aggiorna da solo dal NAS. Se avevi il vecchio pacchetto
.deb, install.sh lo segnala: rimuovilo con "sudo apt remove nasbox-go".
TXT
EPOCH="${SOURCE_DATE_EPOCH:-$(git -C "$ROOT" log -1 --format=%ct 2>/dev/null || date +%s)}"
mkdir -p "$ROOT/dist"
OUT="$ROOT/dist/${NAME}.tar.gz"
rm -f "$OUT"
tar --owner=0 --group=0 --numeric-owner --mtime="@$EPOCH" --sort=name \
    -czf "$OUT" -C "$WORK" "$NAME"
echo "$OUT"
