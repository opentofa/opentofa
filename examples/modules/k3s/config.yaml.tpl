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
