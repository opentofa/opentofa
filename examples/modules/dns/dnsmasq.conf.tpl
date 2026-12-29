# Only the questions that arrive by this interface, which may come and go. The
# address alone would not be enough: another interface can reach it too.
interface=${interface}
except-interface=lo
bind-dynamic

# The names of the files, read again as soon as one of them changes.
no-hosts
%{ for directory in hosts_directories ~}
hostsdir=${directory}
%{ endfor ~}
%{ for domain in local_domains ~}
local=/${domain}/
%{ endfor ~}

# Every other name.
no-resolv
%{ for address in upstreams ~}
server=${address}
%{ endfor ~}
domain-needed
bogus-priv

user=${user}
pid-file=/run/${name}/dnsmasq.pid
