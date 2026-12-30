#!/bin/bash
# Builds the setup app of one product, with only that product's key, and uploads it to TestFlight.
#   tool/testflight.sh ../../my-product            # build and check
#   tool/testflight.sh ../../my-product --upload   # upload what was built
# Needs Xcode signed in to RMBG BV and an app record with this ID in App Store Connect.
set -euo pipefail
cd "$(dirname "$0")/.."
product=$(cd "$1" && pwd)
archive=build/ios/archive/Runner.xcarchive
app=$archive/Products/Applications/Runner.app
id=$(sed -n 's/^APP_ID = //p' "$product/app.xcconfig")

if [ "${2:-}" != --upload ]; then
  icons=ios/Runner/Assets.xcassets
  trap 'rm -rf ios/Flutter/Product.xcconfig "$icons/ProductIcon.appiconset"' EXIT
  cp "$product/app.xcconfig" ios/Flutter/Product.xcconfig
  if [ -f "$product/icon/icon.png" ]; then
    mkdir -p "$icons/ProductIcon.appiconset"
    cp "$icons/AppIcon.appiconset/Contents.json" "$product/icon/icon.png" "$icons/ProductIcon.appiconset/"
    echo 'APP_ICON = ProductIcon' >> ios/Flutter/Product.xcconfig
  fi
  rm -rf "$archive"
  flutter build ipa --release --no-pub --build-number "$(date -u +%y%m%d%H%M)" \
    --dart-define-from-file="$product/secrets/app.json" --export-method app-store > build/testflight.log 2>&1 || { tail -30 build/testflight.log >&2; exit 1; }
fi

[ -d "$app" ] || { echo "no archive was built" >&2; exit 1; }
[ "$(plutil -extract CFBundleIdentifier raw "$app/Info.plist")" = "$id" ] || { echo "the archive is of another app" >&2; exit 1; }
# the product's own key has to be in it, any other key must not
bin=$app/Frameworks/App.framework/App
grep -qaF "$(cat "$product/secrets/setup-key")" "$bin" || { echo "the product's key is missing" >&2; exit 1; }
for k in ../secrets/setup-key ../../*/secrets/setup-key; do
  [ -s "$k" ] || continue
  cmp -s "$k" "$product/secrets/setup-key" || ! grep -qaF "$(cat "$k")" "$bin" || { echo "holds the key of $k" >&2; exit 1; }
done
echo "$id $(plutil -extract CFBundleShortVersionString raw "$app/Info.plist") ($(plutil -extract CFBundleVersion raw "$app/Info.plist")): only its own key"
[ "${2:-}" = --upload ] || exit 0
rm -rf build/ios/upload
xcodebuild -exportArchive -archivePath "$archive" -exportOptionsPlist ios/ExportOptions-TestFlight.plist -exportPath build/ios/upload -allowProvisioningUpdates
