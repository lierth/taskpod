#!/bin/zsh
set -euo pipefail

usage="$(df -h / | awk 'NR==2 {print $5 " used (" $4 " free)"}')"
echo "Root disk: ${usage}"
