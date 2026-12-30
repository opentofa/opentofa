%{ if length(repository.public_keys) > 0 ~}
# Public keys: nothing here is secret. They are not in stringData, where a key
# that is taken out would stay in the cluster, and be trusted.
apiVersion: v1
kind: Secret
metadata:
  name: cluster-signers
  namespace: flux-system
data:
%{ for index, key in repository.public_keys ~}
  key${index + 1}.asc: ${base64encode("${trimspace(key)}\n")}
%{ endfor ~}
---
%{ endif ~}
apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata:
  name: cluster
  namespace: flux-system
spec:
  interval: 1m
  url: ${jsonencode(repository.url)}
  ref:
%{ if repository.tag != null ~}
    tag: ${jsonencode(repository.tag)}
%{ else ~}
    branch: ${jsonencode(repository.branch)}
%{ endif ~}
%{ if length(repository.public_keys) > 0 ~}
  verify:
    mode: HEAD
    secretRef:
      name: cluster-signers
%{ endif ~}
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: cluster
  namespace: flux-system
spec:
  interval: 10m
  sourceRef:
    kind: GitRepository
    name: cluster
  path: ${jsonencode("./${repository.path}")}
  prune: true
