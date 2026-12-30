#!/bin/sh
# Builds the root partition image. Needs Docker and Go; same input gives the same image.
#   image/build.sh                      base only
#   image/build.sh -p ../my-product    product image, includes its setup key: do not publish
#   -d key.pub                          development image: SSH with this key, USB debugging
set -eu
cd "$(dirname "$0")/.."
product= devkey=
while getopts p:d: o; do case $o in p) product=$OPTARG;; d) devkey=$OPTARG;; *) exit 2;; esac; done
vendor=${VENDOR:-backups/2026-12-30-original/rootfs-files.tar.zst}
[ "$(shasum -a 256 "$vendor" | cut -d' ' -f1)" = "$(cat image/vendor.sha256)" ] || { echo "$vendor is not the expected vendor system" >&2; exit 1; }
(cd gatewayd && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags='-s -w' -o dist/gatewayd .)
version=$(sed -n 's/.*version *= *"\([0-9.]*\)".*/\1/p' gatewayd/*.go | head -1)

umask 077; mkdir -p image/out; in=$(mktemp -d "$PWD/image/out/in.XXXXXX")
trap 'rm -r "${in:?}"' EXIT
name=base
COPYFILE_DISABLE=1 tar --no-xattrs -C device/rootfs -cf "$in/overlay.tar" .
cp gatewayd/dist/gatewayd image/customize.sh "$in/"
if [ -n "$product" ]; then
  [ "$(cat "$product/base.version")" = "$version" ] || { echo "$product needs base $(cat "$product/base.version"), this is $version" >&2; exit 1; }
  name=$(basename "$(cd "$product" && pwd)" | sed 's/^gateway-//')
  cp "$product/product.json" "$product/secrets/setup-key" "$in/"
fi
# A product can bring its own programs: image/payload.sh writes rootfs.tar, debs.tar and/or customize.sh
if [ -n "$product" ] && [ -x "$product/image/payload.sh" ]; then mkdir "$in/payload"; "$product/image/payload.sh" "$in/payload"; fi
[ -z "$devkey" ] || { cp "$devkey" "$in/dev.pub"; name=$name-dev; }
rm -f "image/out/gateway-$name-$version".*
docker build -q --platform linux/arm64 -t gateway-image-tools image/tools >/dev/null
docker run --rm --platform linux/arm64 --network none \
  -v "$PWD/$vendor:/vendor.tar.zst:ro" -v "$in:/in:ro" -v "$PWD/image/out:/out" \
  -e NAME="gateway-$name-$version" -e VERSION="$version" gateway-image-tools sh /in/customize.sh
