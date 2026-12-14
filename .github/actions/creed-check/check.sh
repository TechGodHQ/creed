#!/usr/bin/env bash
set -euo pipefail

bin="${CREED_CHECK_BIN:-creed}"

if [[ -n "${CREED_TARGET:-}" ]]; then
  exec "${bin}" check "--target=${CREED_TARGET}"
fi

exec "${bin}" check
