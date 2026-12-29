port ${port}
proto udp
dev ${interface}
dev-type tun
topology subnet
server ${network}.0 255.255.255.0 nopool

ca ${directory}/ca.crt
cert ${directory}/server.crt
key ${directory}/server.key
tls-crypt ${directory}/tls-crypt.key
dh none
tls-version-min 1.2
remote-cert-tls client
data-ciphers AES-256-GCM:CHACHA20-POLY1305

# Read at each connection: a device needs a file in the first directory, and the
# serial number of its certificate must not be in the second one.
client-config-dir ${directory}/allowed
ccd-exclusive
crl-verify ${directory}/revoked dir
%{ if dns_domain != null }
# The first form is for the clients that do not know the second one.
push "dhcp-option DNS ${address}"
push "dhcp-option DOMAIN ${dns_domain}"
push "dns server 0 address ${address}"
push "dns server 0 resolve-domains ${dns_domain}"
%{ endif }
management ${socket} unix
management-client-user root

user ${user}
group ${user}
persist-key
persist-tun
keepalive 10 60
explicit-exit-notify 1
verb 3
