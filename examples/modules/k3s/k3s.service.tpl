[Unit]
Description=Lightweight Kubernetes
Documentation=https://k3s.io
Wants=network-online.target
After=network-online.target

[Service]
Type=notify
ExecStart=${binary} server
# The containers outlive a restart of k3s.
KillMode=process
Delegate=yes
LimitNOFILE=1048576
LimitNPROC=infinity
LimitCORE=infinity
TasksMax=infinity
TimeoutStartSec=0
# The cluster has no IPv6, and some registries refuse it: the images come over
# IPv4.
IPAddressDeny=2000::/3
Restart=always
RestartSec=5s

[Install]
WantedBy=multi-user.target
