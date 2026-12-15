#!/usr/bin/env bash
# Rimuove NASBox Go installato con install.sh: binario, menu, avvio
# automatico e servizio del mount virtuale. Configurazione, stato e file
# sincronizzati restano dove sono.
set -euo pipefail
exec "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/install.sh" --uninstall
