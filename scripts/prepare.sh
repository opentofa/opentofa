#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 Chris <goabonga@pm.me>
#
# Installs the pinned OpenTofu into the folder given as argument. The archive
# is checked against the SHA-256 sum below before anything is extracted.
# Nothing is downloaded when that version is already installed.

set -euo pipefail

bin=${1:?usage: prepare.sh FOLDER}

TOFU_VERSION=1.13.13

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) arch=$(uname -m) ;;
esac

case "${os}_${arch}" in
  linux_amd64) sum=a3abfbe70027d0fe860b3c47d8fb4cdc7c306a74cc7ffaf1761cd7a99234088f ;;
  linux_arm64) sum=379df860e3b0961bb78d25762a6ef2b670a461cf40df4da9684221b4d9625a8e ;;
  darwin_amd64) sum=a6af28fad7da89039391e2b5f9b1fc98ea022c974f839f00b12caee41a102530 ;;
  darwin_arm64) sum=adc367bc4250e6654d937750c45c9d07eab312ada42dabbb9c5d52faaa0e1268 ;;
  *)
    echo "prepare: no pinned OpenTofu for ${os}_${arch}" >&2
    exit 1
    ;;
esac

if [ "$("$bin/tofu" version 2>/dev/null | head -n 1)" = "OpenTofu v$TOFU_VERSION" ]; then
  exit 0
fi

sha256() {
  if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d ' ' -f 1
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
archive=tofu_${TOFU_VERSION}_${os}_${arch}.tar.gz

echo "prepare: installing OpenTofu $TOFU_VERSION into $bin"
curl --fail --location --silent --show-error --output "$tmp/$archive" \
  "https://github.com/opentofu/opentofu/releases/download/v$TOFU_VERSION/$archive"
if [ "$(sha256 "$tmp/$archive")" != "$sum" ]; then
  echo "prepare: the checksum of $archive does not match" >&2
  exit 1
fi
tar -xzf "$tmp/$archive" -C "$tmp" tofu
mkdir -p "$bin"
install -m 0755 "$tmp/tofu" "$bin/tofu"
