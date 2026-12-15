#!/usr/bin/env bash
# Prova l'archivio di installazione in una home temporanea: install.sh deve
# mettere binario, launcher, icona e avvio automatico in ~/.local e ~/.config
# puntando al binario utente; uninstall.sh deve toglierli tutti.
#   packaging/test-tarball-install.sh dist/nasbox-go-<versione>-linux-amd64.tar.gz
set -euo pipefail
ARCHIVE="$(cd "$(dirname "${1:?uso: test-tarball-install.sh <archivio.tar.gz>}")" && pwd)/$(basename "$1")"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
fail() { echo "FALLITO: $*" >&2; exit 1; }

tar -xzf "$ARCHIVE" -C "$WORK"
DIR="$(find "$WORK" -mindepth 1 -maxdepth 1 -type d -name 'nasbox-go-*')"
[[ -n "$DIR" ]] || fail "cartella nasbox-go-* assente nell'archivio"
for f in nasbox-go install.sh uninstall.sh packaging/nasbox-ghost packaging/nasbox-go.svg LEGGIMI.txt; do
    [[ -e "$DIR/$f" ]] || fail "manca $f nell'archivio"
done

HOME_DIR="$WORK/home"
mkdir -p "$HOME_DIR"
run() {
    env -u XDG_CONFIG_HOME -u XDG_DATA_HOME -u XDG_STATE_HOME HOME="$HOME_DIR" "$@"
}
run "$DIR/install.sh" >/dev/null

BIN="$HOME_DIR/.local/bin/nasbox-go"
[[ -x "$BIN" ]] || fail "binario non installato"
[[ -x "$HOME_DIR/.local/bin/nasbox-ghost" ]] || fail "nasbox-ghost non installato"
[[ -f "$HOME_DIR/.local/share/icons/hicolor/scalable/apps/nasbox-go.svg" ]] || fail "icona non installata"
for desktop in .local/share/applications/nasbox-go.desktop .local/share/applications/nasbox-ghost.desktop .config/autostart/nasbox-go.desktop; do
    [[ -f "$HOME_DIR/$desktop" ]] || fail "manca $desktop"
    grep -q "^Exec=$HOME_DIR/.local/bin/" "$HOME_DIR/$desktop" || fail "$desktop non punta a ~/.local/bin"
done
grep -q "X-GNOME-Autostart-enabled=true" "$HOME_DIR/.config/autostart/nasbox-go.desktop" || fail "autostart non abilitato"
cmp -s "$DIR/nasbox-go" "$BIN" || fail "binario installato diverso da quello dell'archivio"

# Reinstallare deve funzionare (aggiornamento/riparazione).
run "$DIR/install.sh" >/dev/null

run "$DIR/uninstall.sh" >/dev/null
leftover="$(find "$HOME_DIR" -name 'nasbox*' -print)"
[[ -z "$leftover" ]] || fail "file rimasti dopo uninstall.sh: $leftover"
echo "installazione da archivio ok: $(basename "$ARCHIVE")"
