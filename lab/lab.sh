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
#   lab.sh plan      show what the configuration of config/ changes on each machine
#   lab.sh apply     make these changes, without asking
#   lab.sh destroy   delete the machines, their disks and the network
#
# The state, the SSH keys and the known hosts are kept in LAB_DIR, outside the
# checkout; the Debian image in LAB_CACHE.

set -euo pipefail

LIBVIRT_URI=${LIBVIRT_URI:-qemu:///system}
LAB_DIR=${LAB_DIR:-${XDG_STATE_HOME:-$HOME/.local/state}/tofa-lab}
LAB_CACHE=${LAB_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/tofa-lab}

# Pinned Debian 13 cloud image, checked before it is used.
IMAGE_BUILD=20261217-2695
IMAGE_SHA512=95353a3ba8480eb3560ccbb6cff82738d9d0fb066cc30fff9ce8d6978468f8cb82d5b935b8f150d3f481f33dba62be6b2236e7a79111e33569762269867a2e42
IMAGE=debian-13-genericcloud-amd64-$IMAGE_BUILD.qcow2
IMAGE_URL=https://cloud.debian.org/images/cloud/trixie/$IMAGE_BUILD/$IMAGE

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

run_tofu() {
  local host_key
  host_key=$(jq -n --rawfile private "$LAB_DIR/host_ed25519" --rawfile public "$LAB_DIR/host_ed25519.pub" \
    '{private: $private, public: $public}')
  tofu -chdir="$here" init -input=false -reconfigure -backend-config="path=$STATE" >/dev/null
  TF_VAR_libvirt_uri=$LIBVIRT_URI \
    TF_VAR_image_path=$LAB_CACHE/$IMAGE \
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
  ssh -F /dev/null -i "$LAB_DIR/id_ed25519" -o IdentitiesOnly=yes -o BatchMode=yes \
    -o ConnectTimeout=2 -o StrictHostKeyChecking=yes \
    -o UserKnownHostsFile="$LAB_DIR/known_hosts" "lab@$address" "$@"
}

answers() { on_machine "$1" true </dev/null 2>/dev/null; }

create_key() {
  [ -f "$LAB_DIR/$1" ] || ssh-keygen -q -t ed25519 -N "" -C tofa-lab -f "$LAB_DIR/$1"
}

fetch_image() {
  [ ! -f "$LAB_CACHE/$IMAGE" ] || return 0
  echo "lab: downloading $IMAGE"
  mkdir -p "$LAB_CACHE"
  curl --fail --location --silent --show-error --output "$LAB_CACHE/$IMAGE.part" "$IMAGE_URL"
  echo "$IMAGE_SHA512  $LAB_CACHE/$IMAGE.part" | sha512sum --check --quiet --strict \
    || die "the checksum of $IMAGE does not match"
  mv "$LAB_CACHE/$IMAGE.part" "$LAB_CACHE/$IMAGE"
}

up() {
  require curl jq sha512sum ssh ssh-keygen tofu virsh
  mkdir -p "$LAB_DIR"
  chmod 0700 "$LAB_DIR"
  create_key id_ed25519
  create_key host_ed25519
  fetch_image

  # The network does not start with the host.
  if on_libvirt net-list --inactive --name | grep -x tofa-lab >/dev/null; then
    on_libvirt net-start tofa-lab >/dev/null
  fi
  run_tofu apply

  local name domain address deadline=$((SECONDS + 180))
  while read -r name domain address; do
    echo "$address $(cat "$LAB_DIR/host_ed25519.pub")"
  done < <(machines) >"$LAB_DIR/known_hosts"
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
  local name domain address state access
  printf '%-10s %-12s %-15s %s\n' MACHINE STATE ADDRESS SSH
  while read -r name domain address; do
    state=$(state_of "$domain")
    access=no
    if [ "$state" = "running" ] && answers "$address"; then access=yes; fi
    printf '%-10s %-12s %-15s %s\n' "$name" "${state:-missing}" "$address" "$access"
  done < <(machines)
}

# Copies the command and the configuration to each machine and runs them
# there. The state stays on the machine, in ~/tofa.
run_tofa() {
  require jq ssh tar virsh
  local bin=$here/../bin name domain address
  [ -x "$bin/tofa" ] || die "bin/tofa is missing: run make build"
  [ -n "$(machines)" ] || die "the lab is not created: run make lab-up"
  while read -r name domain address; do
    [ "$(state_of "$domain")" = "running" ] || die "$name is not running: run make lab-up"
    echo "=== $name ($address)"
    # A state left here by a local run must not replace the one of the machine.
    tar -c --exclude=.tofa -C "$bin" tofa -C "$here/config" . \
      | on_machine "$address" "mkdir -p tofa && rm -f tofa/*.hcl && tar -x -C tofa"
    on_machine "$address" sudo tofa/tofa -chdir=tofa "$@" </dev/null
  done < <(machines)
}

plan() { run_tofa plan; }

apply() { run_tofa apply -auto-approve; }

destroy() {
  require jq tofu
  if [ -s "$STATE" ]; then
    run_tofu destroy
    rm -f "$LAB_DIR/known_hosts"
  else
    echo "lab: not created"
  fi
}

case "${1:-}" in
  up | down | status | plan | apply | destroy) "$1" ;;
  *) die "usage: lab.sh up|down|status|plan|apply|destroy" ;;
esac
