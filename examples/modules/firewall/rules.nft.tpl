chain input {
  type filter hook input priority filter; policy drop;
  iifname "lo" accept
%{ for interface in trusted_interfaces ~}
  iifname "${interface}" accept
%{ endfor ~}
  ct state established,related accept
  meta l4proto { icmp, ipv6-icmp } accept
  # The answers of DHCP.
  udp sport 67 udp dport 68 accept
  ip6 saddr fe80::/10 udp dport 546 accept
%{ if length(tcp_ports) > 0 ~}
  tcp dport { ${join(", ", tcp_ports)} } accept
%{ endif ~}
%{ if length(udp_ports) > 0 ~}
  udp dport { ${join(", ", udp_ports)} } accept
%{ endif ~}
  counter drop
}

# What comes from an interface that is not trusted is not routed to another one.
chain forward {
  type filter hook forward priority filter; policy drop;
%{ for interface in trusted_interfaces ~}
  iifname "${interface}" accept
%{ endfor ~}
  ct state established,related accept
  counter drop
}
