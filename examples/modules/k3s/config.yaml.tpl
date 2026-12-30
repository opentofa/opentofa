# Provided by another program: the network, its policies and the entrances.
flannel-backend: none
disable-network-policy: true
disable-kube-proxy: true
disable:
  - traefik
  - servicelb
  - gateway-api-crd

# The credentials of the administrator are for root only.
write-kubeconfig-mode: "0600"
secrets-encryption: true
secrets-encryption-provider: secretbox
tls-san: ${jsonencode(api_names)}
%{ if token != null ~}

# The servers keep the state of the cluster together, with etcd.
token-file: ${token}
%{ if join == null ~}
cluster-init: true
%{ else ~}
server: https://${join}:6443
%{ endif ~}
%{ endif ~}
