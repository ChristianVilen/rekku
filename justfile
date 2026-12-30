set shell := ["bash", "-euo", "pipefail", "-c"]

mac_app := "/Applications/Rekku.app"
launch_label := "com.christianvilen.rekku.server"
# Not in /tmp, where another user of the Mac could change an app before it is installed.
build_dir := justfile_directory() / "build"
libtailscale_commit := "6e39932dde8ba75d13a79281cb0792d78e74e79f"

# List available recipes
default:
    @just --list

# Regenerate Xcode projects for iOS and macOS
gen: check-signing tailscalekit
    cd ios && xcodegen generate
    cd macos && xcodegen generate

[private]
check-signing:
    #!/usr/bin/env bash
    set -euo pipefail
    file="config/Local.xcconfig"
    if [ ! -f "$file" ]; then
        echo "$file is missing. Copy config/Local.xcconfig.example to $file and set your own values." >&2
        exit 1
    fi
    example="config/Local.xcconfig.example"
    # A value that starts with "/" is a comment, so the setting is empty. Xcode uses the last value.
    value() { sed -nE "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*([^[:space:]\/]+).*/\1/p" "$2" | tail -n 1; }
    for name in REKKU_TEAM_ID REKKU_IOS_BUNDLE_ID REKKU_MAC_BUNDLE_ID; do
        own="$(value "$name" "$file")"
        if [ -z "$own" ]; then
            echo "$name is not set in $file. See $example." >&2
            exit 1
        fi
        if [ "$own" = "$(value "$name" "$example")" ]; then
            echo "$name in $file still has the value of the example. Set your own value." >&2
            exit 1
        fi
    done

# Build TailscaleKit.xcframework at the pinned libtailscale commit and inject its privacy manifest
tailscalekit:
    #!/usr/bin/env bash
    set -euo pipefail
    stamp="ios/Vendor/.tailscalekit-commit"
    out="ios/Vendor/TailscaleKit.xcframework"
    if [ ! -d "$out" ] || [ ! -f "$stamp" ] || [ "$(cat "$stamp")" != "{{libtailscale_commit}}" ]; then
        src="ios/Vendor/libtailscale"
        rm -rf "$src" "$out"
        mkdir -p "$src"
        git -C "$src" init
        git -C "$src" remote add origin https://github.com/tailscale/libtailscale.git
        git -C "$src" fetch --depth 1 origin "{{libtailscale_commit}}"
        git -C "$src" checkout --detach FETCH_HEAD
        (cd "$src/swift" && make ios-fat)
        ditto "$src/swift/build/Build/Products/Release-iphonefat/TailscaleKit.xcframework" "$out"
        printf '%s\n' "{{libtailscale_commit}}" > "$stamp"
        rm -rf "$src"
    fi
    for fw in "$out"/*/TailscaleKit.framework; do
        cmp -s ios/TailscaleKit/PrivacyInfo.xcprivacy "$fw/PrivacyInfo.xcprivacy" \
            || cp ios/TailscaleKit/PrivacyInfo.xcprivacy "$fw/PrivacyInfo.xcprivacy"
    done

# Format Go and Swift sources in place
fmt:
    cd server && gofmt -w .
    swift format format --in-place --recursive ios macos

# Run Go and Swift tests and format/lint checks
test:
    cd server && go build ./...
    cd server && go test -race -count=1 ./...
    cd server && go vet ./...
    cd server && go tool staticcheck ./...
    @unformatted=$(cd server && gofmt -l .); if [ -n "$unformatted" ]; then echo "gofmt needed: $unformatted"; exit 1; fi
    swift test --package-path ios/RekkuProtocol
    swift test --package-path macos
    swift format lint --strict --recursive ios macos

# Build Rekku.app (with the Go server helper), install to /Applications, and restart both
install-mac: check-signing
    cd macos && xcodegen generate
    xcodebuild -project macos/RekkuMac.xcodeproj -scheme Rekku -configuration Release \
        -derivedDataPath "{{build_dir}}/mac" -allowProvisioningUpdates -quiet build
    # The old app stays in place until the copy is complete.
    rm -rf "{{mac_app}}.new"
    ditto "{{build_dir}}/mac/Build/Products/Release/Rekku.app" "{{mac_app}}.new"
    pkill -f "^{{mac_app}}/Contents/MacOS/Rekku" || true # not the app in a simulator, which has the same name
    rm -rf "{{mac_app}}"
    mv "{{mac_app}}.new" "{{mac_app}}"
    @if launchctl print "gui/$(id -u)/{{launch_label}}" >/dev/null 2>&1; then \
        launchctl kickstart -k "gui/$(id -u)/{{launch_label}}"; \
        open "{{mac_app}}"; \
        just wait-server; \
    else \
        open "{{mac_app}}"; \
        echo "Installed {{mac_app}}. To start the server, click the Rekku icon in the menu bar, then click Start."; \
    fi

# Restart the launchd rekku server without rebuilding
restart-server:
    launchctl kickstart -k "gui/$(id -u)/{{launch_label}}"
    @just wait-server

[private]
wait-server:
    #!/usr/bin/env bash
    set -euo pipefail
    for _ in $(seq 1 20); do
        if out="$("{{mac_app}}/Contents/Helpers/rekku" status 2>/dev/null)" && ! grep -q '^state: *starting' <<<"$out"; then
            echo "$out"
            exit 0
        fi
        sleep 0.25
    done
    "{{mac_app}}/Contents/Helpers/rekku" status

# Show the running rekku server status
status:
    @if [ -x "{{mac_app}}/Contents/Helpers/rekku" ]; then \
        "{{mac_app}}/Contents/Helpers/rekku" status; \
    else \
        cd server && go run ./cmd/rekku status; \
    fi

# Bump iOS build number, archive Release, and upload to TestFlight
testflight: check-signing tailscalekit
    #!/usr/bin/env bash
    set -euo pipefail
    setting='^([[:space:]]*CURRENT_PROJECT_VERSION:[[:space:]]*")'
    old="$(sed -nE "s/$setting([0-9]+)\".*/\2/p" ios/project.yml)"
    if ! [[ "$old" =~ ^[0-9]+$ ]]; then
        echo "ios/project.yml must have one line with CURRENT_PROJECT_VERSION and a number." >&2
        exit 1
    fi
    new=$((old + 1))
    # Changes only this line, so that another edit of the file during the build stays.
    replace_version() { sed -i '' -E "s/$setting$1\"/\1$2\"/" ios/project.yml; }
    trap 'replace_version "$new" "$old"' EXIT
    # Without these, bash goes on after a Control-C that xcodebuild handles itself.
    trap 'exit 130' INT
    trap 'exit 143' TERM
    replace_version "$old" "$new"
    echo "Bumped iOS CURRENT_PROJECT_VERSION to $new"
    (cd ios && xcodegen generate)
    rm -rf "{{build_dir}}/Rekku.xcarchive" "{{build_dir}}/Rekku-export"
    xcodebuild -project ios/Rekku.xcodeproj -scheme Rekku -configuration Release \
        -destination 'generic/platform=iOS' -archivePath "{{build_dir}}/Rekku.xcarchive" \
        -allowProvisioningUpdates -quiet archive
    trap - EXIT INT TERM
    just testflight-upload

# Upload build/Rekku.xcarchive to TestFlight without rebuilding or bumping the build number
testflight-upload:
    #!/usr/bin/env bash
    set -euo pipefail
    if [ ! -d "{{build_dir}}/Rekku.xcarchive" ]; then
        echo "Archive not found at {{build_dir}}/Rekku.xcarchive; run 'just testflight' first." >&2
        exit 1
    fi
    rm -rf "{{build_dir}}/Rekku-export"
    xcodebuild -exportArchive -archivePath "{{build_dir}}/Rekku.xcarchive" \
        -exportOptionsPlist ios/ExportOptions-TestFlight.plist \
        -exportPath "{{build_dir}}/Rekku-export" -allowProvisioningUpdates

# Install the Mac app and server, and upload a new iOS build to TestFlight
release: install-mac testflight

# Get, build, and install the bridge for the installed Chasm
chasm-bridge:
    scripts/chasm-bridge

# For the fork's maintainer: rebase chasm/ onto the installed version, record examples, and install the bridge
chasm-sync:
    scripts/chasm-sync
