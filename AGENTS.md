# Rekku

Rekku is an iPhone and iPad app that shows and prompts the Claude Code and Antigravity (`agy`) agents that run in Chasm on the owner's Mac. A Go server on the Mac talks to Chasm. "The owner" is the person who runs the server. Follow Chasm's behavior and UX where it fits on iPhone and iPad.

## Layout

- `server/`: Go module for the Mac server and the `rekku` CLI.
- `ios/`: `project.yml` for XcodeGen, the Rekku app, the `RekkuWidgets` widget extension (the Live Activity), `Shared/` (code that both targets compile), and the `RekkuProtocol` Swift package.
- `macos/`: `project.yml` for XcodeGen and the `Rekku.app` macOS menu-bar app. `Package.swift` is only for the tests in `Tests/`. It compiles some of the app's files, and the app does not use it.
- `protocol/`: golden fixtures in `fixtures/*.json` shared by the Go and Swift protocol tests.
- `chasm/`: only on the maintainer's Mac. The maintainer's fork of `raine/chasm`, a separate git repository that Rekku's git ignores. Put nothing about Rekku in it, because changes there go upstream as PRs.

## Commands

When a command changes, update this section in the same commit.

The recipes that build an app (`gen`, `install-mac`, `testflight`, `release`) need `config/Local.xcconfig` with your Apple team ID and your two bundle IDs. Copy `config/Local.xcconfig.example`. Git ignores your copy, so each new clone or worktree needs its own. `just test` does not need it.

From the repo root (`justfile`):

- `just fmt`: format Go and Swift sources in place.
- `just test`: build and test Go (`-race -count=1`) + `RekkuProtocol`, test the Mac app's model, and run Go and Swift linters/format checks. CI runs the same checks on Linux, except the tests of the Mac app, so the other parts must also build and pass there. CI does not build the apps.
- `git config core.hooksPath .githooks`: run `just test` before each push from this clone. `git push --no-verify` skips it.
- `just gen`: ensure `TailscaleKit.xcframework` is built and run `xcodegen generate` in `ios/` and `macos/`.
- `just tailscalekit`: clone `libtailscale` at the pinned commit into `ios/Vendor/`, build `TailscaleKit.xcframework`, and copy its privacy manifest into each slice.
- `just install-mac`: incrementally build `Rekku.app` (with the Go `rekku` helper), install it to `/Applications/Rekku.app`, restart `com.christianvilen.rekku.server`, relaunch `Rekku.app`, and wait for server status.
- `just restart-server`: restart the `launchd` `rekku` server without rebuilding and wait for server status.
- `just status`: inspect the running `rekku` server status.
- `just testflight`: bump `CURRENT_PROJECT_VERSION` in `ios/project.yml` (rolling back if archiving fails), regenerate `ios/Rekku.xcodeproj`, archive, and upload a Release build to TestFlight.
- `just testflight-upload`: upload the existing `build/Rekku.xcarchive` to TestFlight without rebuilding or bumping the build number.
- `just release`: run `install-mac` and `testflight`.
- `just chasm-bridge`: get the published Chasm fork into `~/Library/Caches/Rekku/chasm-bridge`, rebase it onto the release of the installed Chasm, build and check the bridge, and install it as `~/Library/Application Support/Rekku/bin/chasm`. It needs Rust and about 7 GB. The check reads from the owner's live Chasm. `REKKU_CHASM_CHANNEL` sets another channel for the check.
- `just chasm-sync`: only for the maintainer of the fork. Rebase the fork's commits in `chasm/` onto the release of the installed Chasm, build and check the bridge, record new examples with `scripts/chasm-examples`, run the tests of `server/internal/chasm`, and install the bridge as `~/Library/Application Support/Rekku/bin/chasm`. It never pushes. It reads from the owner's live Chasm.
- `scripts/chasm-examples`: record the bridge's output in `server/internal/chasm/testdata`, with fake agents and a separate `chasmd` on a throwaway channel. `-only <name>` records only one example. It leaves its temporary directories in `$TMPDIR`.

Go, from `server/`:

- Build: `go build ./...`
- Test: `go test ./...`
- Check format: `gofmt -l .`
- Lint: `go vet ./...` and `go tool staticcheck ./...`
- Run the server: `go run ./cmd/rekku serve` (`-v` shows the tsnet logs, `-debug` shows debug logs, `-log-file <path>` writes the log to a file, where `default` is `~/Library/Logs/Rekku/server.log`, `-chasm-bridge <path>` sets the `chasm` command that runs the bridge, by default `bin/chasm` in the state directory, and `-chasm-channel <name>` sets the Chasm channel, by default `stable`, the owner's live Chasm). In a second terminal: `go run ./cmd/rekku pair`, `devices`, `devices rm <id>`, `status`, `awake [duration|off]`.
- Auto-rebuild the server during development: `go run ./cmd/dev` (forwards flags such as `-v`, `-debug`, and `-chasm-channel <name>` to `rekku serve`, rebuilds into a temp binary on Go file changes, and keeps the running server alive if a rebuild fails).
- A server from `go run` has no push topic. If the APNs key is in the Keychain, set `REKKU_APNS_TOPIC` to the bundle ID of the iOS app. Without it, the server logs a warning and sends no pushes. `just install-mac` builds the topic in.
- To keep a test away from the real state in `~/Library/Application Support/Rekku/`, set `REKKU_STATE_DIR` to another directory.

iOS, from `ios/`:

- Generate the Xcode project: `xcodegen generate`. Run it after each change to `project.yml` and after you add or remove files.
- Build, install, and run the app on the worktree's Chasm device (`chasm device`). Read `chasm skill device` first. From the repo root, build with `chasm device build --project ios/Rekku.xcodeproj --scheme Rekku`, install with `chasm device install`, and launch with `chasm device launch <REKKU_IOS_BUNDLE_ID> -- -demo` (read `REKKU_IOS_BUNDLE_ID` from `config/Local.xcconfig`). Leave the device open with the app on screen when you finish, so the user can try it beside the chat. Use the Xcode MCP tools (server `xcode`, with `ios/Rekku.xcodeproj` open) for `xcodebuild` tests or as a fallback when Chasm devices are not available.
- Run the app without a Mac: the launch argument `-demo` (debug builds only) uses an invented Mac. `ios/Rekku/Debug/DemoServer.swift` lists the other `-demo...` arguments, for example `-demoOutdatedAfter <seconds>`.
- Test the protocol package: `swift test --package-path RekkuProtocol`
- Check format: `swift format lint --strict --recursive .`

macOS, from `macos/`:

- Generate the Xcode project: `xcodegen generate`. Run it after each change to `project.yml` and after you add or remove files.
- Build and run `Rekku.app` with Xcode (`macos/RekkuMac.xcodeproj`). The build phase compiles the `rekku` Go helper into `Contents/Helpers/rekku`.
- Test the model: `swift test --package-path .`
- Check format: `swift format lint --strict --recursive .`

## Rules

- Go is for the server only. All UI is Swift, including the menu-bar app.
- Do not add a dependency without the maintainer's approval. The approved ones are `tailscale.com/tsnet`, `github.com/coder/websocket`, `rsc.io/qr`, and `github.com/tailscale/libtailscale` (`TailscaleKit`) at the pinned commit in `justfile`.
- No cgo in the server. The iOS app links libtailscale, which is built with cgo.
- Swift uses Swift 6 language mode and strict concurrency. The minimum is iOS 26, and macOS 26 for the menu-bar app.
- Never edit a `.xcodeproj` file. Change `ios/project.yml` or `macos/project.yml` and run `xcodegen generate`.
- Keep all TailscaleKit code inside `ios/Rekku/Tailnet/`.
- The widget extension links only `RekkuProtocol`. Never link TailscaleKit into it.
- App and widget theme colors live in `ios/Shared/Theme.swift` (do not use system colors there). Dynamic colors from Chasm (such as profile hex colors) are allowed where Chasm provides them.
- The phone never sees Chasm's JSON. The server sends the phone only Rekku protocol messages.
- Protocol wire rules: camelCase JSON with a `type` discriminator; omit absent optional fields (no `null`); ignore unknown fields and unknown message/enum values; Unix timestamps in seconds; action messages carry a client-generated ULID `action` ID so retries are idempotent; HTTP requests require the owner's Tailscale login plus a Bearer device token (except `POST /v1/pair` and dev-server previews which use a per-port `rekku_preview` cookie).
- Keep all code that knows Chasm's JSON inside `server/internal/chasm`.
- Decode Chasm's JSON tolerantly. Ignore unknown fields, allow missing fields, and skip and log a row that the server cannot read.
- An action's payload must come only from the phone's message, because Chasm rejects a repeated action ID with a different payload. `answer`, `queued`, `continueChat`, and a prompt or draft with attachments also need live state, so `internal/chasm` remembers their payloads for a retry.
- Never run a test or an experiment on the owner's live Chasm (channel `stable`). Use a throwaway channel and a temporary `HOME`, as `scripts/chasm-examples` does. Unset all `CHASM_*` variables first, because inside Chasm they point at the live channel.
- Never save output of the owner's real chats. The files in `server/internal/chasm/testdata` come only from fake agents.

## Swift work

- Before you write SwiftUI, read the `swiftui-specialist` skill. For APIs new in iOS 27, read `swiftui-whats-new-27`. For iPad layout, read `app-resizability`.
- Check each iOS UI change on the worktree's Chasm device (`chasm skill device`). Always start the app with `-demo`, because a simulator can hold a real pairing. Use `device-interaction` only as a fallback when Chasm devices are not available.
- Write Swift tests with Swift Testing. The `modernize-tests` skill has the rules.

## Tests

- Write the failing test first (TDD) for `server/internal/chasm` (the translation of Chasm's data and the bridge client), and for the protocol encoding in Go and Swift.
- To change the protocol, update the fixtures in `protocol/fixtures/` first. Go and Swift tests both decode and re-encode them.
- Do not add tests for UI, WebSocket code, or the APNs client's connection, signing, and retries unless the maintainer asks. The content and size limits of a push, and the push rules in `server/internal/push`, have tests. Keep them passing when you change them.

## Secrets

Never commit the APNs `.p8` key, tsnet state, or device tokens. The APNs key is in the macOS Keychain. The tsnet state is in `~/Library/Application Support/Rekku/`.
