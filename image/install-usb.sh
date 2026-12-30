#!/bin/bash
# Writes a system image permanently to a gateway on USB-C. Replaces its whole system, keys included.
#   image/install-usb.sh image/out/NAME.img.zst SERIAL
# SERIAL is the unit's 16-digit serial number, so that the wrong gateway cannot be overwritten.
# Needs zstd, adb, and rkdeveloptool in PATH or in $RKDEVELOPTOOL. Make a backup of the unit first.
set -euo pipefail
image=$1 serial=$2
rk=${RKDEVELOPTOOL:-rkdeveloptool} adb=${ADB:-adb}
start=0x7A000 size=5637144576   # the rootfs partition
want=$(cut -c1-64 "${image%.img.zst}.sha256")
image=$(cd "$(dirname "$image")" && pwd)/$(basename "$image")
work=$(mktemp -d); trap 'rm -r "$work"' EXIT
cd "$work"   # rkdeveloptool leaves a log folder where it runs

zstd -dq "$image" -o system.img
[ "$(stat -f %z system.img 2>/dev/null || stat -c %s system.img)" = $size ] || { echo "the image does not fit the partition" >&2; exit 1; }
[ "$(shasum -a 256 < system.img | cut -c1-64)" = "$want" ] || { echo "the image is damaged" >&2; exit 1; }

have=$("$adb" shell cat /proc/cmdline </dev/null | tr ' ' '\n' | sed -n 's/^androidboot.serialno=//p' | tr -d '\r')
[ "$have" = "$serial" ] || { echo "the connected gateway is ${have:-not found}, not $serial" >&2; exit 1; }
"$adb" shell 'sync; systemctl reboot --reboot-argument=loader' </dev/null || true
n=0; until "$rk" ld 2>/dev/null | grep -q Loader; do n=$((n+1)); [ $n -lt 60 ] || { echo "no gateway in flash mode" >&2; exit 1; }; sleep 1; done
[ "$("$rk" ld | grep -c DevNo)" = 1 ] || { echo "connect only one gateway" >&2; exit 1; }
"$rk" ppt > parts
grep -Eq '0007A000 +rootfs' parts && grep -Eq '00AFA000 +userdata' parts || { echo "unexpected partitions; nothing was written" >&2; cat parts >&2; "$rk" rd; exit 1; }

echo "writing the system to $serial, do not unplug"
"$rk" wl $start system.img | tr '\r' '\n' | tail -1
"$rk" rd
echo "done; the gateway restarts"
