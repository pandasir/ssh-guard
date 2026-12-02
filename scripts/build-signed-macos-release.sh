#!/usr/bin/env bash
set -euo pipefail
umask 077

for secret in MACOS_DEVELOPER_ID_P12_BASE64 MACOS_DEVELOPER_ID_P12_PASSWORD MACOS_DEVELOPER_ID_PROFILE_BASE64 MYGO_UPDATER_PRIVATE_KEY; do
  if [[ -z "${!secret:-}" ]]; then
    printf 'Missing GitHub Actions secret %s\n' "$secret" >&2
    missing=1
  fi
done
[[ ${missing:-0} == 0 ]] || exit 1

work=$(mktemp -d "${RUNNER_TEMP:-${TMPDIR:-/tmp}}/ssh-guard-signing.XXXXXX")
keychain="$work/signing.keychain-db"
original_keychains=()
while IFS= read -r path; do
  original_keychains+=("$path")
done < <(security list-keychains -d user | sed -E 's/^[[:space:]]*"(.*)"$/\1/')

cleanup() {
  if [[ -f "$work/mygo.original.json" ]]; then
    cp "$work/mygo.original.json" mygo.json
  fi
  if [[ -n "${mountpoint:-}" ]]; then
    hdiutil detach "$mountpoint" >/dev/null 2>&1 || true
  fi
  if [[ -f "$keychain" ]]; then
    security list-keychains -d user -s "${original_keychains[@]}" || true
    security delete-keychain "$keychain" || true
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT

profile="$work/distribution.provisionprofile"
profile_plist="$work/profile.plist"
entitlements="$work/entitlements.plist"
printf '%s' "$MACOS_DEVELOPER_ID_PROFILE_BASE64" | base64 -D > "$profile"
security cms -D -i "$profile" -o "$profile_plist"
plist() { /usr/libexec/PlistBuddy -c "Print $1" "$2"; }
fail() { printf '%s\n' "$1" >&2; exit 1; }

bundle_id=$(jq -er '.identifier' mygo.json)
version=$(jq -er '.version' mygo.json)
slug=$(jq -er '.slug' mygo.json)
team=$(plist ':TeamIdentifier:0' "$profile_plist")
app_id=$(plist ':Entitlements:com.apple.application-identifier' "$profile_plist")
[[ "$team" =~ ^[A-Z0-9]{10}$ && "${app_id%%.*}" =~ ^[A-Z0-9]{10}$ && "${app_id#*.}" == "$bundle_id" ]] ||
  fail "Developer ID provisioning profile App ID does not match $bundle_id."
[[ $(plist ':ProvisionsAllDevices' "$profile_plist" 2>/dev/null) == true ]] ||
  fail 'A Developer ID distribution provisioning profile for macOS is required.'
if [[ $(plist ':Entitlements:com.apple.security.get-task-allow' "$profile_plist" 2>/dev/null) == true ||
      $(plist ':Entitlements:get-task-allow' "$profile_plist" 2>/dev/null) == true ]]; then
  fail 'The provisioning profile grants development debugger access.'
fi
expiration=$(plutil -extract ExpirationDate raw -o - "$profile_plist")
expires_at=$(date -j -u -f '%Y-%m-%dT%H:%M:%SZ' "$expiration" +%s)
(( expires_at > $(date -u +%s) )) || fail 'The Developer ID provisioning profile has expired.'

authorized=false
for ((i=0; ; i++)); do
  if ! group=$(plist ":Entitlements:keychain-access-groups:$i" "$profile_plist" 2>/dev/null); then break; fi
  if [[ "$group" == "$app_id" || "$group" == "${app_id%%.*}.*" ]]; then authorized=true; break; fi
done
[[ "$authorized" == true ]] || fail 'The provisioning profile does not authorize the app Keychain group.'

keychain_password=$(openssl rand -hex 24)
p12="$work/developer-id.p12"
printf '%s' "$MACOS_DEVELOPER_ID_P12_BASE64" | base64 -D > "$p12"
security create-keychain -p "$keychain_password" "$keychain"
security set-keychain-settings -lut 21600 "$keychain"
security unlock-keychain -p "$keychain_password" "$keychain"
security import "$p12" -P "$MACOS_DEVELOPER_ID_P12_PASSWORD" -T /usr/bin/codesign -t agg -f pkcs12 -k "$keychain"
security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$keychain_password" "$keychain" >/dev/null
security list-keychains -d user -s "$keychain" "${original_keychains[@]}"
rm -f -- "$p12"
unset MACOS_DEVELOPER_ID_P12_BASE64 MACOS_DEVELOPER_ID_P12_PASSWORD MACOS_DEVELOPER_ID_PROFILE_BASE64 keychain_password

identities=$(security find-identity -v -p codesigning "$keychain")
identity=''
for ((i=0; ; i++)); do
  if ! cert=$(plutil -extract "DeveloperCertificates.$i" raw -o - "$profile_plist" 2>/dev/null); then break; fi
  fingerprint=$(printf '%s' "$cert" | base64 -D | shasum -a 1 | awk '{print toupper($1)}')
  if awk -v hash="$fingerprint" '$2 == hash && /"Developer ID Application:/ { found=1 } END { exit !found }' <<< "$identities"; then
    identity="$fingerprint"
    break
  fi
done
[[ -n "$identity" ]] || fail 'No valid Developer ID Application identity matches the provisioning profile.'

jq -n --arg app "$app_id" --arg team "$team" \
  '{"com.apple.application-identifier": $app, "com.apple.developer.team-identifier": $team, "keychain-access-groups": [$app]}' |
  plutil -convert xml1 -o "$entitlements" -- -
cp mygo.json "$work/mygo.original.json"
jq --arg profile "$profile" --arg entitlements "$entitlements" \
  '.macos.provisioningProfile = $profile | .macos.entitlements = $entitlements' \
  "$work/mygo.original.json" > mygo.json
CGO_ENABLED=0 go run ./scripts/with-mygo-patch tool mygo build -platform darwin/arm64 -sign "$identity"

stage=dist/mygo/darwin-arm64
dmg="$stage/$slug-$version-arm64.dmg"
archive="$stage/$slug-$version-darwin-arm64.tar.gz"
codesign --verify --verbose=2 -R "=anchor apple generic and certificate leaf = H\"$identity\"" "$dmg"
hdiutil verify "$dmg"
mkdir "$work/archive" "$work/dmg"
tar -xzf "$archive" -C "$work/archive"
hdiutil attach -readonly -nobrowse -mountpoint "$work/dmg" "$dmg" >/dev/null
mountpoint="$work/dmg"

for app in "$stage/SSH-Guard.app" "$work/archive/SSH-Guard.app" "$mountpoint/SSH-Guard.app"; do
  codesign --verify --deep --strict -R "=anchor apple generic and identifier \"$bundle_id\" and certificate leaf = H\"$identity\" and certificate leaf[subject.OU] = \"$team\" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists" "$app"
  codesign -d --entitlements - --xml "$app" > "$work/signed-entitlements.plist"
  [[ $(plist ':com.apple.application-identifier' "$work/signed-entitlements.plist") == "$app_id" ]]
  [[ $(plist ':keychain-access-groups:0' "$work/signed-entitlements.plist") == "$app_id" ]]
  [[ $(plist ':com.apple.security.get-task-allow' "$work/signed-entitlements.plist" 2>/dev/null) != true ]]
  [[ $(plist ':get-task-allow' "$work/signed-entitlements.plist" 2>/dev/null) != true ]]
  cmp "$profile" "$app/Contents/embedded.provisionprofile"
  [[ $(plist ':CFBundleShortVersionString' "$app/Contents/Info.plist") == "$version" ]]
  [[ $(plist ':LSMinimumSystemVersion' "$app/Contents/Info.plist") == 13.0 ]]
  test -f "$app/Contents/Resources/libghostty-vt.dylib"
  go version -m "$app/Contents/MacOS/SSH-Guard" | grep -F 'CGO_ENABLED=0'
done

mkdir -p release-mac
cp "$dmg" release-mac/SSH-Guard-macOS-arm64.dmg
shopt -s nullglob
cp "$archive" "$stage/update-darwin-arm64.json" "$stage"/*.delta release-mac/
go run scripts/verify-release-assets.go mygo.json release-mac "v$version" darwin-arm64
