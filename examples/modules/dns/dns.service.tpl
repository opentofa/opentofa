[Unit]
Description=DNS server of one interface
After=network.target systemd-resolved.service
# It tries again for ever.
StartLimitIntervalSec=0

[Service]
ExecStartPre=/usr/sbin/dnsmasq --test --conf-file=${config}
ExecStart=/usr/sbin/dnsmasq --keep-in-foreground --conf-file=${config}
ExecReload=/bin/kill -HUP $MAINPID
Restart=always
RestartSec=2
User=${user}
Group=${user}
RuntimeDirectory=${name}
MemoryMax=64M
TasksMax=64

# The port 53 is all that it needs from root.
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
LockPersonality=yes
MemoryDenyWriteExecute=yes
NoNewPrivileges=yes
PrivateDevices=yes
PrivateTmp=yes
ProtectClock=yes
ProtectControlGroups=yes
ProtectHome=yes
ProtectHostname=yes
ProtectKernelLogs=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectProc=invisible
ProtectSystem=strict
RestrictAddressFamilies=AF_INET AF_INET6 AF_NETLINK AF_UNIX
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
UMask=0077

[Install]
WantedBy=multi-user.target
