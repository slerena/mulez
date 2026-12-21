#!/bin/sh
# Build the Linux daemon, copy it to a remote host over SSH and install a
# systemd unit.
#
# Required environment:
#   HOST         SSH destination, e.g. user@example.com
#   SERVER       eD2k server host:port
# Optional environment:
#   REMOTE_USER  System user that runs the service (default: $USER)
#   REMOTE       Remote installation directory name (default: mulez)
set -eu
: "${HOST:?set HOST=user@host}"
: "${SERVER:?set SERVER=server.example:port}"
REMOTE_USER=${REMOTE_USER:-${USER:-mulez}}
REMOTE=${REMOTE:-mulez}
REMOTE_HOME=${REMOTE_HOME:-/home/$REMOTE_USER}
REMOTE_DIR=$REMOTE_HOME/$REMOTE

make build-linux-amd64 >/dev/null

ssh "$HOST" "mkdir -p '$REMOTE_DIR/data'"
ssh "$HOST" "sudo systemctl stop mulez 2>/dev/null || true"
scp -q bin/linux-amd64/mulezd "$HOST:$REMOTE_DIR/mulezd"
scp -q bin/linux-amd64/mulez-hash "$HOST:$REMOTE_DIR/mulez-hash"

ssh "$HOST" "sudo tee /etc/systemd/system/mulez.service >/dev/null <<UNIT
[Unit]
Description=MuleZ P2P daemon
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=$REMOTE_USER
Group=$REMOTE_USER
WorkingDirectory=$REMOTE_DIR
ExecStart=$REMOTE_DIR/mulezd -listen 0.0.0.0:12000 -api 0.0.0.0:8080 -server $SERVER -server-met $REMOTE_DIR/server.met -data $REMOTE_DIR/data -log-level info
Restart=always
RestartSec=5
TimeoutStopSec=15
KillSignal=SIGTERM
LimitNOFILE=65536
StandardOutput=append:$REMOTE_DIR/mulezd.log
StandardError=append:$REMOTE_DIR/mulezd.log

[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl daemon-reload
sudo systemctl enable mulez >/dev/null
sudo systemctl restart mulez"

# Open the MuleZ ports in firewalld when it is active (eD2k TCP/UDP, Kad UDP,
# BitTorrent TCP/UDP, API and DLNA). Without this, port forwarding on the
# router is useless because the host itself rejects the connections.
ssh "$HOST" "if systemctl is-active --quiet firewalld 2>/dev/null; then
  sudo firewall-cmd --permanent --add-port=12000/tcp --add-port=12003/udp \
    --add-port=51413/tcp --add-port=51413/udp \
    --add-port=8080/tcp --add-port=8200/tcp --add-port=1900/udp >/dev/null 2>&1 || true
  sudo firewall-cmd --reload >/dev/null 2>&1 || true
fi" || true

sleep 4
ssh "$HOST" "systemctl is-active mulez; curl -sk https://127.0.0.1:8080/api/health; echo; pgrep -n -x mulezd > '$REMOTE_DIR/mulezd.pid' || true"
