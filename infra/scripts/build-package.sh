#!/usr/bin/env bash
# Builds the deployment zip of one instance: ./cmd/<app> for linux/arm64 as "bootstrap", plus the
# profile of the app (skills/<app>/profile.json) at the path the functions read it from.
#
# Usage: infra/scripts/build-package.sh <app> <profile path as the function sees it> <output dir>
#
# The profile path must lie under /var/task (a Lambda zip is unpacked there). The output directory
# receives voice-bridge.zip. The last two lines printed are TF_VAR_package_path and TF_VAR_package_hash,
# ready to append to $GITHUB_ENV. The build is meant to be reproducible: no cgo, no build paths, no VCS
# stamp, sorted entries, a fixed zip time. This script is a proposal that phase 1 may replace with a Go
# packaging tool, as the sibling project did.
set -euo pipefail

if [ "$#" -ne 3 ]; then
  echo "usage: $0 <app> <profile path in the package> <output dir>" >&2
  exit 2
fi
app="$1"
profile_path="$2"
out_dir="$3"

if ! [[ "$app" =~ ^[a-z][a-z0-9-]{1,23}$ ]]; then
  echo "the app must be a lowercase identifier" >&2
  exit 2
fi
case "$profile_path" in
  /var/task/?*) rel="${profile_path#/var/task/}" ;;
  *)
    echo "the profile path must lie under /var/task" >&2
    exit 2
    ;;
esac
case "$rel" in
  *..*)
    echo "the profile path must not contain .." >&2
    exit 2
    ;;
esac

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
profile_source="${PROFILE_SOURCE:-$root/skills/$app/profile.json}"
if [ ! -d "$root/cmd/$app" ]; then
  echo "cmd/$app does not exist yet: the instance binary comes with phase 1 (use package_source stub until then)" >&2
  exit 1
fi
if [ ! -f "$profile_source" ]; then
  echo "the profile of the app is missing: skills/$app/profile.json" >&2
  exit 1
fi
mkdir -p "$out_dir"
out_dir="$(cd "$out_dir" && pwd)"

stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

(
  cd "$root"
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
    go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "$stage/bootstrap" "./cmd/$app"
)
mkdir -p "$stage/$(dirname "$rel")"
cp "$profile_source" "$stage/$rel"
chmod 755 "$stage/bootstrap"
chmod 644 "$stage/$rel"
find "$stage" -exec touch -h -t 202601010000.00 {} +

rm -f "$out_dir/voice-bridge.zip"
(
  cd "$stage"
  # -X drops extra file attributes, -D drops directory entries; the list is sorted for a stable order.
  { echo bootstrap; echo "$rel"; } | LC_ALL=C sort | zip -qX -D "$out_dir/voice-bridge.zip" -@
)

hash="$(openssl dgst -sha256 -binary "$out_dir/voice-bridge.zip" | openssl base64 -A)"
echo "TF_VAR_package_path=$out_dir/voice-bridge.zip"
echo "TF_VAR_package_hash=$hash"
