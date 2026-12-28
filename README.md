# Rekku

Rekku is an iPhone and iPad app for the Claude Code and Antigravity agents that run in [Chasm](https://github.com/raine/chasm) on your Mac. You see which agents need you, read their chats, approve commands, and send prompts by voice or keyboard.

<p>
	<img src="docs/images/agents.png" width="250" alt="The agent list. Agents that wait for you are yellow and say why.">
	<img src="docs/images/approval.png" width="250" alt="A chat with a command that waits for approval, and the buttons Allow, Always allow, and Deny.">
	<img src="docs/images/chat.png" width="250" alt="A chat with an agent that works, a queued prompt, and the compose box.">
</p>

Rekku is an unofficial companion. It is not part of Chasm.

**This is early software.** Rekku reads Chasm's internal protocol, so a new Chasm release can break it until the bridge is updated. There are no ready-made apps. You build Rekku with your own Apple Developer account.

## What you can do

- See all agents by project, with the active projects at the top and the ones that wait for you marked in yellow.
- Read a live chat, and allow or deny a command with a tap.
- Dictate a prompt. Speech recognition runs on the phone.
- Send images, start a new agent, and change its model, effort, or mode.
- See how much of your Claude and Antigravity limits is used.
- Read the diffs of an agent, and open its dev server in the app.
- Get a push when an agent needs you and you are not at the Mac.
- Follow all agents on the lock screen and in the Dynamic Island.

## How it works

```
iPhone or iPad --- your tailnet --- rekku server on the Mac --- bridge --- Chasm
```

A Go server on your Mac joins your [Tailscale](https://tailscale.com) network as its own device. The app has Tailscale built in, so the phone needs no VPN app. The server talks to Chasm through `chasm ctl bridge`, a command from [a fork of Chasm](https://github.com/ChristianVilen/chasm).

There is no Rekku cloud service. Pushes go from your Mac to Apple. The text of a push contains the project, the branch or worktree, the title of the chat, and why the agent needs you.

A paired phone can approve commands on your Mac. Read [how Rekku limits access](SECURITY.md) before you install it.

## What you need

- A Mac with macOS 26 or newer, and Chasm.
- An iPhone or iPad with iOS 26 or newer.
- A paid Apple Developer account. A free account cannot sign an app with push notifications.
- A Tailscale network with [MagicDNS](https://tailscale.com/kb/1081/magicdns) and [HTTPS certificates](https://tailscale.com/kb/1153/enabling-https) turned on.
- Xcode, [Go](https://go.dev/dl/) 1.27.4 or newer, [Rust](https://rustup.rs), [just](https://just.systems), and [XcodeGen](https://github.com/yonaskolb/XcodeGen). The maintainer builds with Xcode 27.3.
- About 7 GB of free disk space for the build of the bridge.

## Install Rekku

Run all commands from the root of this repository.

### 1. Prepare Xcode

1. In Xcode, open **Settings > Accounts** and add your Apple account.
2. In **Settings > Components**, install the iOS platform.
3. Select Xcode for command-line builds. Homebrew can select Apple's Command Line Tools, which cannot build an app.

	```sh
	sudo xcode-select -s /Applications/Xcode.app
	```

4. On the iPhone or iPad, turn on **Settings > Privacy & Security > Developer Mode**. If you do not see this setting, connect the device to the Mac while Xcode is open.

### 2. Set your signing values

1. Copy the example file:

	```sh
	cp config/Local.xcconfig.example config/Local.xcconfig
	```

2. In `config/Local.xcconfig`, set your Apple team ID and two bundle IDs of your own.

### 3. Install the bridge to Chasm

Open Chasm, then run:

```sh
just chasm-bridge
```

If the script does not find Chasm, set the environment variable `CHASM_INSTALLED` to the path of your `chasm` command. The first build takes several minutes. At the end, the command prints `Installed the bridge for Chasm`, with your version.

### 4. Sign the server in to Tailscale

The first start must be in Terminal, because the server prints a sign-in link there.

1. Start the server:

	```sh
	(cd server && go run ./cmd/rekku serve)
	```

2. Open the link that the server prints, and sign in with your own Tailscale account. That account becomes the owner. The server refuses all other accounts.
3. Wait for a log line that contains `serving`. Then press Control-C to stop the server.

Tailscale sign-ins expire. If you do not want to sign the server in again after some months, [turn off key expiry](https://tailscale.com/kb/1028/key-expiry) for the device `rekku` in the Tailscale admin console.

### 5. Install the Mac app

1. Build and install the app:

	```sh
	just install-mac
	```

2. In the menu bar, click the Rekku icon, then click **Start**. If macOS asks for approval, turn on Rekku in **Login Items & Extensions**.

The server now starts when you log in. It keeps running when you quit the menu-bar app.

### 6. Install the iOS app

1. Generate the Xcode projects. The first run also builds Tailscale for iOS.

	```sh
	just gen
	```

2. Open `ios/Rekku.xcodeproj` in Xcode.
3. Select your iPhone or iPad, then run the scheme **Rekku**.

### 7. Pair the phone

1. On the Mac, click the Rekku icon in the menu bar, then click **Pair New Device…**.
2. In the app, tap **Scan QR code** and scan the code.
3. Sign in to the same Tailscale account when the app asks.

A code works one time and expires after 5 minutes. The sign-in to Tailscale must also fit in this time. If the first try fails, try again: the server gets its HTTPS certificate at the first connection, which can take longer than the app waits.

## Turn on push notifications

Rekku works without pushes. To get them, give the server a push key of your Apple team.

1. In your [Apple Developer account](https://developer.apple.com/account/resources/authkeys/list), create a key with **Apple Push Notifications service (APNs)** turned on for both environments. Download the `.p8` file. Apple lets you download it only once.
2. For the lock-screen panel, open the identifier of your iOS bundle ID in the same account, and turn on the **Broadcast** capability for push notifications.
3. Save the key in the Keychain of the Mac. Replace the team ID, the key ID, and the path with your own:

	```sh
	security add-generic-password -U -s com.christianvilen.rekku.apns \
		-a "ABCDE12345:KEY1234567" -w "$(cat ~/Downloads/AuthKey_KEY1234567.p8)"
	```

	Do not change the name after `-s`. The server looks for exactly that name. If you saved another key before, first delete it with `security delete-generic-password -s com.christianvilen.rekku.apns`. Otherwise the server can find the old key.
4. Restart the server:

	```sh
	just restart-server
	```

5. Store the `.p8` file in a safe place outside this repository, or delete it.

## Update Rekku

1. Get the new version with `git pull`.
2. Install the Mac app and restart the server with `just install-mac`.
3. Run `just gen`, then run the scheme **Rekku** from Xcode again.

## If the phone cannot reach the Mac

The Tailscale sign-in of the server can expire.

1. On the Mac, click the Rekku icon in the menu bar. Click **Stop**, then **Start**.
2. If the menu shows **Sign in to Tailscale**, click it and sign in with the same Tailscale account as before.
3. If the menu shows **Not Responding**, click **Show Log**. The log is in `~/Library/Logs/Rekku/server.log`. A server that you start in Terminal writes its log to the terminal instead.

## After a Chasm update

When Chasm has a new version, the app shows "Chasm was updated, run `just chasm-bridge`". Run that command again. If it says that the fork does not support your Chasm version yet, look for [an open issue](https://github.com/ChristianVilen/rekku/issues) or open one.

## Limits

- One Mac and one owner. Other people in your tailnet cannot use your server.
- Rekku shows only Claude Code and Antigravity agents.
- A Mac that sleeps cannot answer. Rekku can keep it awake for some hours, but not with a closed lid.

## Development

`just test` runs the Go and Swift tests and the format checks. It needs no signing values.

To try the app without a Mac server, run it in the simulator with the launch argument `-demo`. It then shows invented agents.

| Path | Content |
|---|---|
| `server/` | The Go server and the `rekku` command |
| `ios/` | The iPhone and iPad app, the widget, and the Swift protocol package |
| `macos/` | The menu-bar app |
| `protocol/` | [The messages between the phone and the server](protocol/PROTOCOL.md), with examples that the Go and Swift tests share |
| `docs/DESIGN.md` | [The design decisions](docs/DESIGN.md) and their reasons |
| `docs/MAINTAINING.md` | [TestFlight and Chasm releases](docs/MAINTAINING.md), for the maintainer |
| `AGENTS.md` | [All commands and the rules for the code](AGENTS.md), also for coding agents |

## Contribute

This is a personal project that I maintain in my free time. Bug reports and pull requests are welcome, but I may say no to a feature that I do not want to maintain.

- Before a large change, open an issue so that we can agree on it first.
- Before you open a pull request, run `just test`. To run it before each push, use `git config core.hooksPath .githooks`.
- CI does not build the apps. If you change one, build it on your Mac.
- Remove private chat text, tokens, and pairing codes from logs and screenshots.
- Report a security problem [in private](SECURITY.md), not in an issue.

## License

[MIT](LICENSE)
