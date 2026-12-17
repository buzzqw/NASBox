#!/usr/bin/env bash
# Installa il client NASBox Go per l'utente corrente (nessun permesso di root).
# E' il metodo di installazione su Linux: il binario in ~/.local/bin si
# aggiorna da solo, cosa impossibile in /usr/bin. Si puo' rilanciare per
# reinstallare o riparare un'installazione.
#
#   ./install.sh [binario]          installa (default: ./nasbox-go)
#   ./install.sh --migrate [bin]    installa e disattiva il client Python
#   ./install.sh --uninstall        rimuove binario, menu, avvio automatico
#                                   e servizio del mount virtuale
#
# Il client Python e quello Go non devono mai girare insieme: condividono
# configurazione e stato, e il lock di istanza li separa.
set -euo pipefail

BIN_DIR="$HOME/.local/bin"
APP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
ICON_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/icons/hicolor/scalable/apps"
AUTOSTART_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/autostart"
UNIT_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
VIRTUAL_UNIT="nasbox-virtual.service"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

migrate=false
have_user_systemd() {
    command -v systemctl >/dev/null && systemctl --user show-environment >/dev/null 2>&1
}

# deb_installed: il vecchio pacchetto .deb (fino a 1.44.4) mette il binario
# in /usr/bin, dove non puo' aggiornarsi da solo.
deb_installed() {
    command -v dpkg-query >/dev/null &&
        [[ "$(dpkg-query -W -f='${Status}' nasbox-go 2>/dev/null)" == "install ok installed" ]]
}

if [[ "${1:-}" == "--uninstall" ]]; then
    "$BIN_DIR/nasbox-go" integrate --remove >/dev/null 2>&1 || true
    pkill -xf "$BIN_DIR/nasbox-go gui" 2>/dev/null || true
    if [[ -f "$UNIT_DIR/$VIRTUAL_UNIT" ]]; then
        if have_user_systemd; then
            systemctl --user disable --now "$VIRTUAL_UNIT" >/dev/null 2>&1 || true
        fi
        rm -f "$UNIT_DIR/$VIRTUAL_UNIT"
        have_user_systemd && systemctl --user daemon-reload >/dev/null 2>&1 || true
        echo "servizio del mount virtuale rimosso (i file restano in ~/.local/state/sync-daemon/virtual-backing)."
    fi
    rm -f "$BIN_DIR/nasbox-go" "$BIN_DIR/nasbox-go.bak" "$BIN_DIR/nasbox-ghost" \
          "$BIN_DIR/nasbox-go.update-state.json" "$BIN_DIR/nasbox-go.update-state.json.lock" \
          "$APP_DIR/nasbox-go.desktop" "$APP_DIR/nasbox-ghost.desktop" \
          "$AUTOSTART_DIR/nasbox-go.desktop" "$ICON_DIR/nasbox-go.svg"
    echo "NASBox Go rimosso (configurazione e stato in ~/.config/sync-daemon e ~/.local/state/sync-daemon conservati)."
    exit 0
fi
if [[ "${1:-}" == "--migrate" ]]; then
    migrate=true
    shift
fi
SOURCE="${1:-$HERE/nasbox-go}"
[[ -x "$SOURCE" ]] || { echo "binario non trovato o non eseguibile: $SOURCE" >&2; exit 1; }
"$SOURCE" version >/dev/null || { echo "il binario non parte: $SOURCE" >&2; exit 1; }

command -v ssh >/dev/null || echo "attenzione: 'ssh' non installato (necessario)." >&2
command -v fusermount3 >/dev/null || command -v fusermount >/dev/null || \
    echo "attenzione: 'fusermount3' non installato: serve per la cartella virtuale (pacchetto fuse3)." >&2
command -v rsync >/dev/null || echo "opzionale: 'rsync' non installato; serve solo con il backend rsync, non con chunks." >&2

if $migrate; then
    if systemctl --user list-unit-files sync-daemon-client.service >/dev/null 2>&1; then
        systemctl --user stop sync-daemon-client.service 2>/dev/null || true
        systemctl --user disable sync-daemon-client.service 2>/dev/null || true
        echo "client Python fermato e disattivato (sync-daemon-client.service)."
    fi
    pkill -f "nasbox/client/main.py" 2>/dev/null || true
fi

mkdir -p "$BIN_DIR" "$APP_DIR" "$ICON_DIR" "$AUTOSTART_DIR"
# Il client Python non e' piu' nel repo: la sua voce di menu resta solo sui PC
# migrati e aprirebbe un binario inesistente.
rm -f "$APP_DIR/sync-daemon-client.desktop"
install -m 0755 "$SOURCE" "$BIN_DIR/nasbox-go.new"
mv -f "$BIN_DIR/nasbox-go.new" "$BIN_DIR/nasbox-go"
if [[ -f "$HERE/packaging/nasbox-go.svg" ]]; then
    install -m 0644 "$HERE/packaging/nasbox-go.svg" "$ICON_DIR/nasbox-go.svg"
fi
if [[ -f "$HERE/packaging/nasbox-ghost" ]]; then
    install -m 0755 "$HERE/packaging/nasbox-ghost" "$BIN_DIR/nasbox-ghost"
fi
desktop() {
    cat <<DESKTOP
[Desktop Entry]
Type=Application
Name=NASBox
GenericName=Sincronizzazione file con il NAS
Comment=Il tuo cloud, sul tuo NAS (client Go)
Exec=$BIN_DIR/nasbox-go gui
Icon=nasbox-go
Terminal=false
Categories=Network;FileTransfer;Utility;
StartupNotify=false
DESKTOP
}
ghost_desktop() {
    cat <<DESKTOP
[Desktop Entry]
Type=Application
Name=NASBox GHOST
GenericName=Consultazione del NAS
Comment=Il tuo cloud, sul tuo NAS — sola consultazione, nessun sync automatico
Exec=$BIN_DIR/nasbox-ghost
Icon=nasbox-go
Terminal=false
Categories=Network;FileTransfer;Utility;
StartupNotify=false
DESKTOP
}
desktop > "$APP_DIR/nasbox-go.desktop"
ghost_desktop > "$APP_DIR/nasbox-ghost.desktop"
{ desktop; echo "X-GNOME-Autostart-enabled=true"; } > "$AUTOSTART_DIR/nasbox-go.desktop"
command -v update-desktop-database >/dev/null && update-desktop-database "$APP_DIR" >/dev/null 2>&1 || true

# Mount virtuale gia' configurato: il servizio deve avviare questo binario
# (prima puntava magari a /usr/bin) e ripartire con la nuova versione.
if [[ -f "$UNIT_DIR/$VIRTUAL_UNIT" ]] && have_user_systemd; then
    if "$BIN_DIR/nasbox-go" virtual-service >/dev/null 2>&1; then
        systemctl --user try-restart "$VIRTUAL_UNIT" >/dev/null 2>&1 || true
        echo "servizio del mount virtuale aggiornato: avvia $BIN_DIR/nasbox-go"
    else
        echo "attenzione: servizio del mount non aggiornato; rilancia: $BIN_DIR/nasbox-go virtual-service" >&2
    fi
fi

echo "NASBox $("$BIN_DIR/nasbox-go" version | awk '{print $NF}') installato in $BIN_DIR/nasbox-go"
echo "Avvio: menu applicazioni › NASBox (sync) o NASBox GHOST (sola consultazione)"
echo "Menu del file manager: Impostazioni › Generale › Integrazione con il desktop (o: nasbox-go integrate)"

if pgrep -f "nasbox-go gui" >/dev/null 2>&1; then
    echo "NASBox e' aperto: chiudilo (icona › Esci) e riaprilo dal menu per usare questa versione."
fi
if deb_installed; then
    echo
    echo "Il vecchio pacchetto .deb e' ancora installato (/usr/bin/nasbox-go): non si aggiorna da solo"
    echo "e il suo avvio automatico e' sostituito da quello appena installato. Rimuovilo con:"
    echo "    sudo apt remove nasbox-go"
fi
