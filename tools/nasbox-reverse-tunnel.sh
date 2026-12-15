#!/bin/sh
# nasbox-reverse-tunnel.sh — outbound SSH reverse tunnel from the NAS to a
# bastion, for remote client access without opening any inbound port on the
# home router and without running anything new on the NAS beyond one ssh
# process (~5 MB RAM, no CPU when idle).
#
# The NAS initiates the connection to the bastion and asks it to listen on
# 127.0.0.1:BACK_PORT, forwarding to the NAS SSH server (127.0.0.1:22).
# Clients then connect *through* the bastion (their existing jump-host
# settings) to 127.0.0.1:BACK_PORT on the bastion, which lands on the NAS.
#
# Configuration (environment or a KEY=VALUE file sourced by this script):
#   BASTION_HOST   bastion hostname/IP   (required)
#   BASTION_PORT   bastion SSH port      (default 22)
#   BASTION_USER   SSH user on bastion   (required)
#   BACK_PORT      tunnel port on bastion(default 22220)
#   LOCAL_PORT     NAS SSH port          (default 22)
#   IDENTITY_FILE  dedicated key for the tunnel (strongly recommended)
#   CONF_FILE      config file path      (default: <script dir>/nasbox-reverse-tunnel.conf)
#   LOG_FILE       log path              (default: /tmp/nasbox-reverse-tunnel.log)
#
# Bastion side: the tunnel user needs only forwarding rights; a dedicated
# locked-down account is ideal, e.g. in sshd_config:
#   Match Group nasbox-tunnel
#       AllowTcpForwarding local
#       PermitTTY no
#       X11Forwarding no
# GatewayPorts stays at its default (no): the -R bind below is explicitly
# 127.0.0.1, so the tunnel port is never reachable from the network.
#
# Run it at boot from the NAS task scheduler (e.g. Synology DSM boot-up
# user task):  nohup sh /path/nasbox-reverse-tunnel.sh >/dev/null 2>&1 &
# The watchdog (tools/nasbox-watchdog.sh) restarts the daemon; this loop
# restarts ssh itself after any disconnect.

set -u

CONF_FILE=${CONF_FILE:-"$(dirname "$0")/nasbox-reverse-tunnel.conf"}
if [ -f "$CONF_FILE" ]; then
    # shellcheck disable=SC1090
    . "$CONF_FILE"
fi

BASTION_HOST=${BASTION_HOST:-}
BASTION_PORT=${BASTION_PORT:-22}
BASTION_USER=${BASTION_USER:-}
BACK_PORT=${BACK_PORT:-22220}
LOCAL_PORT=${LOCAL_PORT:-22}
IDENTITY_FILE=${IDENTITY_FILE:-}
LOG_FILE=${LOG_FILE:-/tmp/nasbox-reverse-tunnel.log}
RETRY_SECONDS=${RETRY_SECONDS:-5}

if [ -z "$BASTION_HOST" ] || [ -z "$BASTION_USER" ]; then
    echo "BASTION_HOST and BASTION_USER must be set (env or $CONF_FILE)" >&2
    exit 2
fi

log() {
    printf '%s %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" >>"$LOG_FILE"
}

ssh_args="-N -R 127.0.0.1:${BACK_PORT}:127.0.0.1:${LOCAL_PORT}"
ssh_args="$ssh_args -p $BASTION_PORT"
ssh_args="$ssh_args -o BatchMode=yes"
ssh_args="$ssh_args -o ExitOnForwardFailure=yes"
ssh_args="$ssh_args -o ServerAliveInterval=30"
ssh_args="$ssh_args -o ServerAliveCountMax=3"
ssh_args="$ssh_args -o StrictHostKeyChecking=accept-new"
ssh_args="$ssh_args -o ConnectTimeout=15"
if [ -n "$IDENTITY_FILE" ]; then
    ssh_args="$ssh_args -i $IDENTITY_FILE -o IdentitiesOnly=yes"
fi

log "tunnel supervisor avviato: -> ${BASTION_USER}@${BASTION_HOST}:${BASTION_PORT} (bind 127.0.0.1:${BACK_PORT} -> 127.0.0.1:${LOCAL_PORT})"
while true; do
    # shellcheck disable=SC2086
    ssh $ssh_args "${BASTION_USER}@${BASTION_HOST}" >>"$LOG_FILE" 2>&1
    rc=$?
    log "ssh uscito (rc=$rc), riprovo tra ${RETRY_SECONDS}s"
    sleep "$RETRY_SECONDS"
done
