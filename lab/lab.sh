#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris
#
# Drives the lab: Debian machines on a libvirt network, described by the
# OpenTofu configuration of this folder.
#
#   lab.sh up        create the missing machines, start them, wait for SSH
#   lab.sh down      stop the machines, keep their disks
#   lab.sh status    show the machines, their address and their SSH access
#   lab.sh plan      show what the configuration of config/ changes on the machines
#   lab.sh apply     make these changes, without asking
#   lab.sh remove    remove what this configuration manages, without asking
#   lab.sh destroy   delete the machines, their disks and the network
#
# LAB_CONFIG names another configuration of this folder, such as cluster.
#
# The state, the SSH keys and the known hosts are kept in LAB_DIR, outside the
# checkout; the Debian image in LAB_CACHE.

set -euo pipefail

LIBVIRT_URI=${LIBVIRT_URI:-qemu:///system}
LAB_DIR=${LAB_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/tofa-lab}
LAB_CONFIG=${LAB_CONFIG:-config}
LAB_CACHE=${LAB_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/tofa-lab}

# Pinned Debian 13 cloud image, checked before it is used.
declare -A IMAGE_URLS=(
  [arch]=https://geo.mirror.pkgbuild.com/images/v20261215.640028/Arch-Linux-x86_64-cloudimg-20261215.640028.qcow2
  [centos]=https://cloud.centos.org/centos/10-stream/x86_64/images/CentOS-Stream-GenericCloud-x86_64-10-20260728.1.x86_64.qcow2
  [debian]=https://cloud.debian.org/images/cloud/trixie/20261217-2695/debian-13-genericcloud-amd64-20261217-2695.qcow2
)
declare -A IMAGE_SUMS=(
  [arch]=sha256:3de1de012f79d1a1f7b06be245563f37074f02502361016419e3dcb35e64cb29
  [centos]=sha256:c98bf5b4ebad99dda83a07d184102ee9f16aa051c9ffb7eb4cc2347b2e1b1e8b
  [debian]=sha512:95353a3ba8480eb3560ccbb6cff82738d9d0fb066cc30fff9ce8d6978468f8cb82d5b935b8f150d3f481f33dba62be6b2236e7a79111e33569762269867a2e42
)

STATE=$LAB_DIR/terraform.tfstate
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

die() {
  echo "lab: $*" >&2
  exit 1
}

require() {
  local tool
  for tool in "$@"; do
    command -v "$tool" >/dev/null || die "$tool is required"
  done
}

on_libvirt() { virsh --connect "$LIBVIRT_URI" "$@"; }

# image_paths prints the path of the image of each distribution, as JSON.
image_paths() {
  local name
  for name in "${!IMAGE_URLS[@]}"; do
    jq -n --arg name "$name" --arg path "$LAB_CACHE/${IMAGE_URLS[$name]##*/}" '{($name): $path}'
  done | jq -s add
}

run_tofu() {
  local host_key images
  images=$(image_paths)
  host_key=$(jq -n --rawfile private "$LAB_DIR/host_ed25519" --rawfile public "$LAB_DIR/host_ed25519.pub" \
    '{private: $private, public: $public}')
  tofu -chdir="$here" init -input=false -reconfigure -backend-config="path=$STATE" >/dev/null
  TF_VAR_libvirt_uri=$LIBVIRT_URI \
    TF_VAR_images=$images \
    TF_VAR_ssh_public_key=$(cat "$LAB_DIR/id_ed25519.pub") \
    TF_VAR_ssh_host_key=$host_key \
    tofu -chdir="$here" "$1" -input=false -auto-approve
}

# One "name domain address" line per machine of the state.
machines() {
  [ -s "$STATE" ] || return 0
  jq -r '.outputs.machines.value // {} | to_entries[] | "\(.key) \(.value.domain) \(.value.address)"' "$STATE"
}

state_of() { on_libvirt domstate "$1" 2>/dev/null | head -n 1 || true; }

# Runs a command on the machine at an address.
on_machine() {
  local address=$1
  shift
  ssh -F "$LAB_DIR/ssh_config" -o BatchMode=yes -o ConnectTimeout=2 "$address" "$@"
}

# One "name address bastion" line per machine, whose bastion can be missing.
routes() { jq -r '.outputs.machines.value // {} | to_entries[] | "\(.key) \(.value.address) \(.value.bastion // "")"' "$STATE"; }

# Writes the SSH configuration of the machines, by name and by address.
write_ssh_config() {
  local name address bastion
  {
    while read -r name address bastion; do
      printf 'Host %s %s\n  HostName %s\n' "$name" "$address" "$address"
      [ -z "$bastion" ] || printf '  ProxyJump %s\n' "$bastion"
      echo
    done < <(routes)
    printf 'Host *\n  User lab\n  IdentityFile "%s"\n  IdentitiesOnly yes\n' "$LAB_DIR/id_ed25519"
    printf '  StrictHostKeyChecking yes\n  UserKnownHostsFile "%s"\n' "$LAB_DIR/known_hosts"
  } >"$LAB_DIR/ssh_config"
}

answers() { on_machine "$1" true </dev/null 2>/dev/null; }

create_key() {
  [ -f "$LAB_DIR/$1" ] || ssh-keygen -q -t ed25519 -N "" -C tofa-lab -f "$LAB_DIR/$1"
}

fetch_image() {
  local url=${IMAGE_URLS[$1]} sum=${IMAGE_SUMS[$1]}
  local file=$LAB_CACHE/${url##*/}
  [ ! -f "$file" ] || return 0
  echo "lab: downloading ${url##*/}"
  mkdir -p "$LAB_CACHE"
  curl --fail --location --silent --show-error --output "$file.part" "$url"
  echo "${sum#*:}  $file.part" | "${sum%%:*}sum" --check --quiet --strict \
    || die "the checksum of ${url##*/} does not match"
  mv "$file.part" "$file"
}

up() {
  require curl jq sha256sum sha512sum ssh ssh-keygen tofu virsh
  mkdir -p "$LAB_DIR"
  chmod 0700 "$LAB_DIR"
  create_key id_ed25519
  create_key host_ed25519
  local image
  for image in "${!IMAGE_URLS[@]}"; do fetch_image "$image"; done

  # The network does not start with the host.
  if on_libvirt net-list --inactive --name | grep -x tofa-lab >/dev/null; then
    on_libvirt net-start tofa-lab >/dev/null
  fi
  run_tofu apply

  # The first start of Arch waits for the time, then makes the keys of pacman.
  local name domain address deadline=$((SECONDS + 300))
  while read -r name domain address; do
    echo "$address $(cat "$LAB_DIR/host_ed25519.pub")"
  done < <(machines) >"$LAB_DIR/known_hosts"
  write_ssh_config
  while read -r name domain address; do
    [ "$(state_of "$domain")" = "running" ] || on_libvirt start "$domain" >/dev/null
  done < <(machines)
  while read -r name domain address; do
    until answers "$address"; do
      [ "$SECONDS" -lt "$deadline" ] || die "$name ($address) does not answer over SSH"
      sleep 1
    done
  done < <(machines)
  status
}

down() {
  require jq ssh virsh
  local name domain address deadline=$((SECONDS + 60))
  while read -r name domain address; do
    [ "$(state_of "$domain")" != "running" ] || on_libvirt shutdown "$domain" >/dev/null
  done < <(machines)
  while read -r name domain address; do
    while [ "$(state_of "$domain")" = "running" ]; do
      [ "$SECONDS" -lt "$deadline" ] || die "$name does not stop"
      sleep 1
    done
  done < <(machines)
  status
}

status() {
  require jq ssh virsh
  if [ -z "$(machines)" ]; then
    echo "lab: not created"
    return
  fi
  write_ssh_config
  local name domain address state access
  printf '%-10s %-12s %-15s %s\n' MACHINE STATE ADDRESS SSH
  while read -r name domain address; do
    state=$(state_of "$domain")
    access=no
    if [ "$state" = "running" ] && answers "$address"; then access=yes; fi
    printf '%-10s %-12s %-15s %s\n' "$name" "${state:-missing}" "$address" "$access"
  done < <(machines)
}

# Runs tofa on this computer, with the configuration of LAB_CONFIG. It
# reaches the machines over SSH.
run_tofa() {
  local bin=$here/../bin command=$1
  shift
  [ -x "$bin/tofa" ] || die "bin/tofa is missing: run make build"
  [ -n "$(machines)" ] || die "the lab is not created: run make lab-up"
  write_ssh_config
  [ -f "$LAB_DIR/token" ] || (umask 077 && head -c 32 /dev/urandom | sha256sum | cut -c 1-64 >"$LAB_DIR/token")
  TOFA_VAR_token=$(cat "$LAB_DIR/token") \
    "$bin/tofa" -chdir="$here/$LAB_CONFIG" "$command" -ssh-config="$LAB_DIR/ssh_config" "$@"
}

plan() { run_tofa plan; }

apply() { run_tofa apply -auto-approve; }

remove() { run_tofa destroy -auto-approve; }

destroy() {
  require jq tofu
  if [ -s "$STATE" ]; then
    run_tofu destroy
    rm -f "$LAB_DIR/known_hosts" "$LAB_DIR/ssh_config"
  else
    echo "lab: not created"
  fi
}

case "${1:-}" in
  up | down | status | plan | apply | remove | destroy) "$1" ;;
  *) die "usage: lab.sh up|down|status|plan|apply|remove|destroy" ;;
esac
