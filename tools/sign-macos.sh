#!/bin/sh
set -eu
app="${1:?usage: sign-macos.sh /Applications/InkBridge.app}"
identity="${MACOS_SIGN_IDENTITY:?MACOS_SIGN_IDENTITY is required}"
keychain="${MACOS_KEYCHAIN:?MACOS_KEYCHAIN is required}"
security find-identity -v -p codesigning "$keychain" | grep -F "$identity" >/dev/null
codesign --force --deep --options runtime --timestamp --sign "$identity" "$app"
codesign --verify --deep --strict --verbose=2 "$app"
echo "signed: $app"
