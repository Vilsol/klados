#!/usr/bin/env bash
# The oldest glibc that has every function which a binary takes from it.
set -euo pipefail
readelf -W --version-info "$1" | grep -o 'GLIBC_[0-9.]*' | sort -Vu | tail -n 1 | cut -d_ -f2
