#!/bin/bash
# Builds the Android setup app of one product, with only that product's key: build/android/ID.apk
#   tool/android.sh ../../my-product
# Signed with this Mac's debug key: for our own phones, not for the Play Store.
set -euo pipefail
cd "$(dirname "$0")/.."
product=$(cd "$1" && pwd)
id=$(sed -n 's/^APP_ID = //p' "$product/app.xcconfig") name=$(sed -n 's/^APP_NAME = //p' "$product/app.xcconfig")
icon=android/app/src/main/res/drawable-nodpi
trap 'rm -rf "$icon"' EXIT
mkdir -p "$icon" build/android; cp "$product/icon/icon.png" "$icon/product_icon.png"
flutter build apk --release --target-platform android-arm64 --build-number "$(( $(date +%s) / 60 ))" \
  --dart-define-from-file="$product/secrets/app.json" \
  -P productId="$id" -P productName="$name" -P productIcon=@drawable/product_icon > build/android.log 2>&1 || { tail -30 build/android.log >&2; exit 1; }
apk=build/android/$id.apk; cp build/app/outputs/flutter-apk/app-release.apk "$apk"
# the product's own key has to be in it, any other key must not
t=$(mktemp -d); trap 'rm -rf "$icon" "$t"' EXIT
unzip -q "$apk" 'lib/*/libapp.so' -d "$t"
has() { grep -rqaF "$(cat "$1")" "$t"; }
has "$product/secrets/setup-key" || { echo "the product's key is missing" >&2; exit 1; }
for k in ../secrets/setup-key ../../*/secrets/setup-key; do
  [ -s "$k" ] || continue
  cmp -s "$k" "$product/secrets/setup-key" || ! has "$k" || { echo "holds the key of $k" >&2; exit 1; }
done
echo "$apk: $name, only its own key"
