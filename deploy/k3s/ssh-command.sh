#!/usr/bin/env bash
set -euo pipefail
[[ ${SSH_ORIGINAL_COMMAND:-} == release ]]
case $(id -un) in
  release-conference) environment=production ;;
  release-conference-beta) environment=beta ;;
  *) exit 1 ;;
esac
exec sudo -n /opt/platform/apps/conference/release.sh "$environment"
