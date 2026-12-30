client
dev tun
proto udp
remote ${endpoint} ${port}
nobind
persist-tun
explicit-exit-notify 1
remote-cert-tls server
verify-x509-name ${server} name
data-ciphers AES-256-GCM:CHACHA20-POLY1305
verb 3
