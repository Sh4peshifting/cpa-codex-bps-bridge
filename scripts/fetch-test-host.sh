#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 1 ]]; then
  printf 'Usage: %s OUTPUT_DIR\n' "$0" >&2
  exit 2
fi
output=$(mkdir -p "$1" && cd "$1" && pwd)
cd "$output"
cpa='CLIProxyAPI_8.1.14_linux_amd64.tar.gz'
curl --fail --silent --show-error --location --retry 3   "https://github.com/router-for-me/CLIProxyAPI/releases/download/v8.1.14/$cpa" -o "$cpa"
printf '%s  %s\n' '6382a2064ba35678fedb501512f82f553adcaa8c02cafbd57c52cfcdd847d9f6' "$cpa" | sha256sum --check
tar -xzf "$cpa" cli-proxy-api
curl --fail --silent --show-error --location --retry 3   'https://github.com/router-for-me/Cli-Proxy-API-Management-Center/releases/download/v1.29.5/management.html'   -o management.html
printf '%s  %s\n' 'd072c8de222dae4e3d4d0469d91e432e51574ee292e6e128df23f196d39da94a' management.html | sha256sum --check
