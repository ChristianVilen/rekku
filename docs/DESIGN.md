# Rekku design

Rekku is an iPhone and iPad app for one person and their own Mac. It shows the Claude Code and Antigravity agents that run in Chasm on that Mac, and it lets the person answer and prompt them. It is not built for the App Store.

In this document, "the owner" is the person who runs the Rekku server. The maintainer of this repository was the first owner, so many decisions say what "the owner" chose.

This document records the design decisions since 2026-12-09 and the reason for each one. Read it before you change the design. If a decision changes, update this file in the same commit.

The first version of Rekku showed agents in tmux and workmux. Chasm replaced them on 2026-12-22, before Rekku became open source. See "Move from tmux to Chasm".

## The Mac runs a server and the phone is a client

```
iPhone or iPad                          Mac
+---------------------+   HTTPS and     +------------------------------------+
| Rekku app (Swift)   |   WebSocket     | rekku server (Go)                  |
|  SwiftUI            | --------------> |  tailnet device rekku.<tailnet>    |
|  TailscaleKit       |   on the        |  runs chasm ctl bridge, which      |
|                     |   tailnet       |  talks to chasmd                   |
|                     | <-------------- |  runs caffeinate (keep awake)      |
+---------------------+   APNs push     |  sends APNs pushes                 |
                                        |                                    |
                                        | Rekku.app menu bar (Swift, M7)     |
                                        |  talks to the server on a socket   |
                                        +------------------------------------+
```

The Chasm app does not take part. It is one client of `chasmd`, and the bridge is another.

## Scope

- One owner and one Mac. Each owner builds the app with their own Apple Developer account, because APNs accepts a push only from a key of the team that signed the app. Ready-made apps for everyone would need a push relay.
- The main use is to check and reply. See which agents need you, answer a prompt, approve a step, or type a short command. Long editing sessions are not a goal.
- One SwiftUI app for iPhone and iPad. The minimum is iOS 26.
- One host. A new pairing replaces the Mac before it and deletes its token from the phone.

## Connection and trust

- The server embeds Tailscale with `tsnet` and joins the tailnet as its own device, `rekku.<tailnet>.ts.net`. The Mac needs no `sshd` and no SSH keys, and nothing listens outside the tailnet.
- The server gets a real HTTPS certificate with `tsnet` `ListenTLS`, because iOS requires HTTPS. MagicDNS and HTTPS certificates must be on in the tailnet.
- The phone embeds a user-space Tailscale node with `TailscaleKit` (`tailscale/libtailscale`), instead of relying on the Tailscale iOS app. This keeps the phone free of a system VPN, and Tailscale runs only while Rekku runs. One embedded node serves all hosts, so all hosts must belong to the same tailnet. The node is non-ephemeral (`rekku-iphone` or `rekku-ipad`) and keeps its state in Application Support, excluded from backup with file protection `completeUntilFirstUserAuthentication` so the node key cannot move to another device through a backup. Both pairing and the WebSocket always go through the embedded node's SOCKS5 proxy, with no fallback to the system route.
- Each request must pass two checks. The caller's Tailscale login, from `WhoIs`, must be the owner's login. The request must also carry a valid device token. A pairing request carries a pairing code instead, and the preview of a dev server carries a cookie for one device and one port.
- To pair, click the Rekku icon in the menu bar of the Mac, then **Pair New Device…**. The QR code holds the server address and a one-time code. `rekku pair` prints the same kind of code in a terminal. The phone trades the code for a device token, keeps the token in the Keychain (this device only, after first unlock), and sends its APNs token.
- Any web page or app can open a `rekku://pair` link, so the app asks before it pairs with a link from outside. Otherwise a hostile link could move the phone to another server, which would then get the owner's prompts. The question shows the whole host name, and a second link does not replace an open question. It is a card in its own window and not a system alert, because an alert hides the end of a long host name when the text is large. The progress, with **Cancel**, and a failure show in the same window, so they are visible also above an open sheet. A code that the owner scans or pastes in the app needs no question.
- `rekku devices` lists the paired devices and removes one. When a device is removed, the server also closes the open WebSocket of that device.
- The owner is the user who added the `rekku` device to the tailnet, so the server has no setting for the owner's login.
- The server keeps only a SHA-256 hash of each device token, in `devices.json` (mode 0600). A pairing code works one time, for 5 minutes, and 5 wrong codes in a row void all pending codes.
- The CLI talks to the server over the Unix socket `rekku.sock` in the state directory, with one JSON line for each request and each reply.

We rejected SSH to macOS Remote Login. Notifications and keep-awake need a program on the Mac in any case. With that program, `sshd` stays closed and there are no keys to manage.

## Phone app

"Phone screens" in "Move from tmux to Chasm" has the look and the rules of each screen. This section has the rest.

- On iPhone, the flow is the agent list, then one chat in full screen. A swipe sideways across the compose box goes to another agent of the same project. When another agent starts to wait while a chat is open, a notice at the top opens it with a tap.
- On iPad, the sidebar can be hidden (`⌘\`) and has a draggable divider. One or two chats fill the rest. A second chat has its own WebSocket, because one connection has only one open chat. A hardware keyboard sends Command-1 to Command-9 to change agents, Command-Return to send, and Option-Return to queue.
- The iPad app has one window. All windows would share one connection, and that connection follows one chat. Split View and window resizing work with the one window.
- The app sends all actions over the first WebSocket, because the second one closes with its chat. An action goes on after the owner leaves the chat. If the Mac does not answer within 60 seconds, a card shows the action as not sent, with its text. The card has **Try again**, but not for **Allow** or for **Deny** without a reason. The request card offers those again, and a second button could send an old **Allow** against a new **Deny**.
- Input:
  - Voice dictation as the primary way to prompt, using Apple's `SpeechAnalyzer` with `DictationTranscriber`. Speech stays on the device. It knows the project, worktree, and branch names. iOS downloads the speech model when it is not there yet, and the box shows the progress. After **Stop** or a release, the app waits up to 1.5 s for the last words before it sends. If a request opens in that time, the text stays in the box. Only one chat dictates at a time. When the compose box is empty, the main button is a mic button. A tap starts hands-free dictation. The owner can also hold it to talk: slide up to lock, slide left to cancel, release to send.
  - A compose box. The keyboard never capitalizes the first letter, because commands and short replies are lowercase. A short pull up on the box opens the quick prompts, and a longer pull opens the skills. The app keeps an unsent draft for each agent while it runs.
  - Quick prompts, which the owner edits in Settings. A tap sends one, and a long press puts it into the compose box. Before them, the bar shows up to two suggestions that fit the state of the agent. For an agent that is not Claude Code, the bar hides prompts that start with `/`.
  - Skills and slash commands, from the `/` button or a `/` in the compose box. They come from Chasm. Dictation knows their names.
  - Images go with a prompt. See "More of Chasm on the phone". Other files cannot be uploaded.
- After a tap on a request button or on **Send**, the app sends what the button said when the owner tapped it. A card that is new, changed, or moved ignores taps for half a second. Without this, a fast second tap on **Allow** could approve the next command before the owner reads it.
- Text that streams in redraws only its own row. The app accepts WebSocket messages up to 4 MiB, because the default of 1 MiB is too small for a long chat.
- When the app enters the background while connected, it holds the socket open for a 15-second grace period (backed by a UIKit background task) before disconnecting, so quick app switches return with no reconnect. Returning to the foreground probes an open socket with a fast ping (1.5 s) and reconnects immediately if it dropped, or connects fresh if the grace period expired. When `NWPathMonitor` reports an interface change while already online, the app probes a live socket and leaves an in-flight connect alone instead of forcing a second reconnect. Reconnect chrome (the toolbar indicator, reconnecting pill, and floating list error pill) waits 500 ms before appearing so fast reconnects stay visually quiet. No connection survives a network change.

## Notifications and keep-awake

The owner decided these push rules on 2026-12-17. The per-device rules and the fixes from the code review are M8.

- The server sends a "needs you" push through APNs when an agent that it already knows changes to `waiting`, also from `idle` or `done`, because the sign-in of an idle agent can expire. The text says why the agent waits. Only this push makes a sound. A tap on a push opens that agent.
- A "done" event makes no sound. On an iPhone that shows the Live Activity, it only updates the panel. Other devices get a push with `interruption-level: "passive"`. The owner can turn off "done" pushes with **Notify when done**.
- Each device has its own settings for pushes. A device gets no push while the owner uses the Mac. The owner uses the Mac when the owner's macOS session is not locked and the last keyboard or mouse input (`HIDIdleTime` from `ioreg`) is less than 5 minutes old. **Send when at Mac** skips this check for that device.
- If a device gets no "needs you" push only because the owner uses the Mac, the server checks again every 30 s while the agent stays `waiting`. When the owner is away, the server sends the push to each device that did not get this event yet. A device never gets the same event two times. One check of the Mac counts for all waiting agents. A "done" push does not come later, because it is quiet and not worth a late notice.
- Go's timers and the monotonic clock stop while the Mac sleeps. So the server counts cooldowns, the panel times, pairing codes, and the end of keep-awake in wall time. The panel scheduler checks at least every 30 s and keep-awake at least every minute, so both notice soon after the wake that a time has passed. If the wall clock goes back, a cooldown ends, and keep-awake still ends after its full time.
- The lock check reads `CGSSessionScreenIsLocked` in the `IOConsoleUsers` entry whose `kCGSSessionUserIDKey` is the server's own user ID. Another user's session does not count. The top-level `IOConsoleLocked` is no help: on 2026-12-17 it stayed `No` while the screen was locked.
- A device also gets no push while Rekku is active on its screen, because the app shows the event itself. The app tells the server with `appState` each time it becomes active and each time it leaves the screen. The 15-second grace period after the app leaves the screen does not count as active.
- While Rekku is active on the screen of one device, the other devices stay quiet, also with **Send when at Mac**. The owner decided this on 2026-12-26, because the iPhone made a sound for each event that the owner already saw on the iPad. The server only delays a "needs you" push. It checks every 30 s, and sends the push when no other device is active and the agent still waits. After 5 minutes it sends the push also while the other device is active. The 5 minutes start again when Rekku becomes active on a device, because the owner can go from the Mac to the iPad while an agent waits. Without this limit, an iPad that is left open would silence the iPhone. The server does not know if the owner saw the event before the iPad left the screen, so the iPhone can get a push for an event that the owner saw but did not answer. A "done" push does not come later.
- A socket can die while the app is on the screen, and the server finds out only after its ping fails, up to 50 s later. If the last socket of a device closes while the server still counts the device as active, the server sends the device the pushes that it held back, for agents that are still in the same state.
- Not built yet: a device that the owner paused gets no push until the pause ends. See "Live Activity".
- The server sends a push only after the agent stays in the new state for 5 s (`waiting`) or 8 s (`done`). A short change of state sends nothing.
- After a push, the same agent sends the same kind of push again only after a cooldown: 60 s for `waiting` and 3 min for `done`. The server keeps a separate cooldown for each kind. A prompt, an answer, or another action from Rekku to that agent ends its cooldown. The cooldown starts when APNs accepts the push, also for a push that the server held back.
- If a push fails because of the network or a busy APNs, the server tries again every 30 s for about 10 minutes, while the agent has the same status. Without this, a push right after the Mac wakes up could get lost.
- Just before the server sends a push, it checks again which devices show Rekku on the screen. A device where Rekku became active while the server prepared the push gets no push now; the server holds the push back for it.
- The server does not lose a push because the state changed while it prepared the push. It checks the agent's state again just before it sends, and it handles a new state as a new change.
- APNs replaces an older push from the same agent (`apns-collapse-id`) and groups pushes by project (`thread-id`). If two paired records have the same APNs token, the device gets each push one time. A push less than 30 s after a push with sound to the same device makes no sound. A "needs you" push without sound still has `interruption-level: "active"`, so it lights up the screen. Only a "done" push is `passive`.
- Keep-awake is manual only (`caffeinate -i -w <server pid>`), controlled from the Mac menu bar, the phone's "Keep awake 2 h" button, or `rekku awake <duration>` (`rekku awake off` cancels it). Running agents do not keep the Mac awake automatically.
- A closed lid still puts the Mac to sleep. No app can safely change that.
- Rekku owns its own `caffeinate -i -w <server pid>` so that keep-awake does not depend on another app. On each keep-awake change, the server writes `awake.json` atomically in the state directory (with `pid`, `active`, `activeAgents`, and optional `manualUntil`) and exposes `awakeStatus`, `awake`, and `awakeOff` on `rekku.sock`, so that another menu-bar app can show Rekku's keep-awake state and cancel Rekku's manual timer.

## Live Activity

The owner decided the Live Activity on 2026-12-17. It is M9. The panel, its layout and taps, the push-to-start token, the broadcast channel, and the server rules that start, update, and end the panel are built. The **Live Activity** switch and **Pause** are not built yet.

- On iPhone, Rekku shows one Live Activity for all agents, on the lock screen and in the Dynamic Island. It is a status panel. It never makes a sound, because the server cannot know if the owner swiped it away. The "needs you" push makes the sound.
- The panel runs while at least one agent is `working` or `waiting`, also while the owner is at the Mac. It ends 10 minutes after all agents are `done` or idle. A panel that starts and ends each time the owner leaves the Mac would use a push-to-start each time.
- The server starts the panel with an ActivityKit push to the device's push-to-start token. The app cannot do this itself, because it can start a Live Activity only while it is in the foreground. APNs requires an alert in a start push, so each start shows a banner with the counts. The banner has no sound.
- The server updates the panel through an APNs broadcast channel. The start push names the channel in `input-push-channel`, and each update goes to the channel with the `apns-channel-id` header. The app takes no part in updates. The server creates one channel for each APNs environment, with "most recent message stored", and keeps the channel ID in `panel.json` in the state directory. An update goes only to a channel that has a panel.
- An update with `apns-priority: 5` does not count against the hourly update budget, but a locked phone shows it late. On 2026-12-17, with build 13, a priority 5 update did not change the panel on the locked phone, and a priority 10 update changed it in a few seconds. The app was not opened after the start.
- So the server sends each real change with priority 10: a count or a row is different from the last content that it sent. It waits 3 seconds after a change and sends one update for all changes in that time, because Apple limits priority 10 updates for each hour. The quiet update every 10 minutes uses priority 5. The app sets `NSSupportsLiveActivitiesFrequentUpdates`, which gives a higher limit.
- If a push fails, the server tries again after 1 minute. If APNs does not know the channel, the server makes a new channel and starts the panel again on the devices of that channel.
- A channel cannot end the panel of one device. When the owner removes a device with `rekku devices rm`, the server ends all panels on the channel of that device and starts the panel again on the devices that remain. Those devices show one new start banner. Without this, the removed phone would keep the panel and its updates for up to 8 hours.
- The server also keeps in `panel.json` which devices have a running panel and when it started. After a server restart it continues that panel and does not send a second start, because a second start makes a second panel. The server does not end the panel when it stops.
- `panel.json` also has the last push-to-start token of each device with a panel. A phone that is paired again gets a new device ID but keeps its token. The running panel then moves to the new device ID, and the server sends no second start.
- When a device reports that it cannot show Live Activities, iOS has already removed its panel, so the server removes the device from the running panel. When the device can show them again, the server starts the panel on it.
- When a device registers while a panel runs, the server starts the panel on that device only.
- A Live Activity runs for at most 8 hours. The server ends the panel after about 7 h 50 min and starts a new one.
- The lock screen shows a header with the counts, for example "2 need you · 3 working · 1 done", and up to 3 rows. Waiting agents come first, then working agents, then done agents. Each row shows the project and branch, the status, and the time in that status. When more agents exist, the last line says "+2 more". The system cuts off a lock-screen panel that is taller than 160 points.
- The panel shows no agent titles. Anybody who picks up the phone can read the lock screen, the panel stays there all day, and a title can contain private details.
- A tap on a row opens that agent's chat (SwiftUI `Link`). A tap on another part of the panel opens the agent that has waited longest, or the list when no agent waits. The links use the `rekku` URL scheme: `rekku://agent?id=a1` for the agent `a1`, and `rekku://agents` for the list. `PanelLink` in `RekkuProtocol` builds and reads them for both targets.
- The lock-screen text stops growing at the Dynamic Type size X Large, and the expanded Dynamic Island at Large. Larger text would go over the 160 points or under the round corners. The expanded view has no "+2 more" line, because it has no room for it.
- The panel uses the status colors of the app, from `ios/Shared/Theme.swift`.
- In the Dynamic Island, the compact view shows the Rekku mark and the waiting count on the left, and the working count on the right. The waiting count uses the waiting color, the same yellow as in the app, when it is more than 0. The minimal view shows the waiting count, or a small working dot when no agent waits. The expanded view shows the lock-screen rows.
- Each update sets `stale-date` to 15 minutes later. While the panel runs, the server sends a quiet update every 10 minutes. If the Mac sleeps or the server stops, the panel turns grey and shows "No contact with the Mac".
- When the app connects, it sends the iOS permission (`areActivitiesEnabled`) and its push-to-start token. The server starts no panel for a device that cannot show one.
- Not built yet: Settings has a **Live Activity** switch, on by default, and the app sends it with the permission.
- Not built yet: the panel has a **Pause** button. It ends the panel and stops pushes on that phone. Other devices continue. The pause ends the next time the owner opens Rekku.
- Until M10, the **Pause** button opens Rekku. The app sends the pause and shows "Paused" with a **Resume** button. This one open does not end the pause. If M10 shows that the app can reach the Mac from the background in a few seconds, the button works without opening the app.
- The app ID needs the "Broadcast" capability at developer.apple.com. Xcode cannot turn it on.
- Buttons that answer an agent from the lock screen, such as `yes` or the options of a dialog, also wait for M10.

## Mac side

- Go is for the backend only. All UI is Swift.
- In v1, one Go binary, `rekku`, is both the server and the CLI. launchd runs the server. The CLI has `pair`, `devices`, `status`, and `awake`.
- In M7, `Rekku.app` is a SwiftUI menu-bar app. It carries the Go binary in `Contents/Helpers/rekku` and registers it as a launch agent with `SMAppService`. It shows the QR code, the paired devices, and the keep-awake state, and it talks to the server over a Unix socket. The server keeps running when the app quits.
- The server answers `status` on the socket before it joins the tailnet. So the menu can say that the server starts, or show **Sign in to Tailscale** when the server needs a new sign-in. When the launch agent is on but the server does not answer, the menu shows **Not Responding** and **Show Log**.
- launchd keeps the settings that a launch agent had when it was registered, and a restart does not change them. So `Rekku.app` saves a copy of the launch agent's plist when it registers the server. When the app starts, it registers the server again if the server is on and the plist in the app is different. The app does not read the settings from `launchctl print`, because Apple can change the format of that output.
- The launch agent writes its log to `~/Library/Logs/Rekku/server.log` (mode 0600). At a start, the server moves a log over 5 MB to `server.log.1`. The server removes the APNs URL, which has the device token, and quoted text of the bridge from errors before it logs them.

## Tech stack

| Part | Choice |
|---|---|
| Server language | Go 1.27 (1.27.4 or newer, which `tailscale.com` needs), no cgo |
| Tailscale (server) | `tailscale.com/tsnet` |
| Tailscale (iOS) | `TailscaleKit` (`github.com/tailscale/libtailscale`, pinned commit `6e39932dde8ba75d13a79281cb0792d78e74e79f`, built with cgo) |
| WebSocket | `github.com/coder/websocket` |
| QR code in the terminal | `rsc.io/qr` |
| APNs | Own client with `net/http` (HTTP/2) and `crypto/ecdsa` for the ES256 JWT |
| Live Activity | ActivityKit and WidgetKit in a widget extension. The same Go APNs client sends push-to-start and channel updates. |
| Logs | `log/slog` |
| Server secrets | APNs `.p8` key in the Keychain, read with `security`. tsnet state in `~/Library/Application Support/Rekku/`, mode 0700. |
| Go tools | `gofmt`, `go vet`, and `staticcheck` through `go tool` |
| iOS UI | SwiftUI, `@Observable`, `NavigationSplitView` |
| iOS WebSocket | `URLSessionWebSocketTask` |
| QR scan | VisionKit `DataScannerViewController` |
| iOS secrets | Keychain, `kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly` |
| Reconnect triggers | `scenePhase` and `NWPathMonitor` |
| Swift | Swift 6 language mode, strict concurrency, `swift format` |
| Project | XcodeGen. The `.xcodeproj` is generated and not committed. |

The only outside dependencies are `tsnet`, `coder/websocket`, `rsc.io/qr`, and `libtailscale` (`TailscaleKit`). Discuss a new dependency before you add it.

## Protocol

- One WebSocket for each open chat, so an iPad with two chats has two. JSON text frames carry all messages.
- The server does not close an older WebSocket of the same device, because it cannot tell a second chat from a dead connection. A dead one goes away when its ping fails.
- The first message is `hello`, and it carries the protocol version.
- `protocol/PROTOCOL.md` describes the messages. `protocol/fixtures/*.json` holds golden example messages. Go and Swift tests both decode these files and encode them again, so a change on one side breaks the other side's tests.

## Tests

- Use TDD for `server/internal/chasm` (the translation of Chasm's data and the bridge client), and for the protocol encoding in Go and Swift.
- Go tests use the `testing` package. Swift tests use Swift Testing.
- The UI, the WebSocket code, and the APNs client have no tests.
- The Mac app has tests only for when it registers the server again (`macos/Tests/`), at the owner's request. They use a fake launch agent.
- The push rules in `server/internal/push` have tests, at the owner's request: the notifier's timing (`notifier_test.go`) and the panel rules (`panelscheduler_test.go`, `panelrecord_test.go`, `panel_test.go`), both with the fake clock in `fakeclock_test.go`, and the lock parser (`idle_test.go`). They send nothing to APNs and run no `ioreg`.

## Agent tooling

- Do all Swift work through the Xcode MCP tools (the `xcode` server).
- Read the Xcode skills `swiftui-specialist`, `swiftui-whats-new-27`, `app-resizability`, `device-interaction`, and `modernize-tests` before the matching work.

## Repo layout

```
rekku/
  server/     Go module: cmd/rekku, internal/{chasm, protocol, api, control, push, power, pair}
  ios/        project.yml, the Rekku app, and the RekkuProtocol Swift package
  macos/      project.yml and the Rekku.app menu-bar app
  protocol/   PROTOCOL.md and fixtures/*.json
  docs/       DESIGN.md
  AGENTS.md   rules and commands for agents
```

## Test the risky parts first (M0)

M0 tested the parts that could stop the project before anything was built on them. Two of the three tests were about the terminal view and tmux, and they went away with the move to Chasm.

The test that still matters: the phone opens `wss://rekku.<tailnet>.ts.net` on a tsnet server and gets the owner's identity from `WhoIs`. It passed on 2026-12-09. The real server replaced the test program, so we deleted it.

On 2026-12-14 the iOS app replaced the Tailscale iOS app with an embedded `TailscaleKit` node; see "Connection and trust".

## Milestones

M0 to M6 built the tmux version. The move to Chasm (C1 to C5) replaced most of it. Pairing, pushes, keep-awake, and the iPad layout stay.

| Milestone | Result |
|---|---|
| M7 | `Rekku.app` menu-bar app. |
| M8 | Push fixes from the code review, per-device push rules, and the app's report when it becomes active or leaves the screen. |
| M9 | Live Activity: widget extension, push-to-start, broadcast channel, and **Pause**. |
| M10 | Measure how fast the Tailscale node starts when iOS launches the app in the background. The result decides the lock-screen answer buttons and **Pause** without opening the app. |

## Move from tmux to Chasm

The owner now runs agents in [Chasm](https://github.com/raine/chasm) instead of Ghostty, tmux, and workmux. A Chasm agent is a structured chat and has no terminal screen, so the tmux design had nothing to show. The owner decided this move on 2026-12-22. The tmux code is deleted.

```
iPhone --- Rekku protocol, tailnet --- rekku server (Go) --- stdin and stdout --- chasm ctl bridge --- chasmd
```

### First version

- The phone shows Claude Code and Antigravity (`agy`) agents. The server drops agents of other kinds.
- The phone has the agent list, a live chat, typed and dictated prompts, approvals, questions, interrupt, pushes, and the Live Activity.
- Pairing, the embedded Tailscale node, dictation, keep-awake, and `Rekku.app` stay.
- The next features are in "More of Chasm on the phone". Shell terminals stay on the Mac. To run a command from the phone, ask an agent to run it.

### The bridge

- `chasm ctl bridge` is a new command in the maintainer's [Chasm fork](https://github.com/ChristianVilen/chasm). The maintainer's clone is in `chasm/`, and Rekku's git ignores it.
- One bridge process carries all subscriptions, actions, and fetches as JSON lines. Today each `chasm ctl watch` follows one topic, and each `chasm ctl act` starts a process.
- The bridge uses `chasm-client`, which already connects to `chasmd` again and subscribes again after a restart.
- The bridge knows nothing about Rekku, so that upstream can accept it. We proposed it in [raine/chasm#11](https://github.com/raine/chasm/issues/11) on 2026-12-23. Upstream has not decided, and recommends the fork until then. We send a PR only if upstream agrees.
- The Go server does not speak the `chasmd` protocol itself. `chasm_protocol::PROTOCOL` went from 75 to 127 between 2026-12-12 and 2026-12-20, and `chasmd` refuses a client with another version.
- The JSON in the bridge still has the shapes of `chasm-protocol`, which can change. Only one Go package, `server/internal/chasm`, reads it. The package ignores unknown fields and turns the data into the Rekku protocol.
- The phone chooses the action ID of each prompt and each answer. Chasm runs an action ID only one time, so a retry after a lost connection cannot send a prompt twice.

### Steer or queue

The phone follows the rules of Chasm's own composer (`send` in `crates/chasm-app/src/chat/composer.rs`, `next_turn` in `crates/chasm-daemon/src/scheduler.rs`).

- While a turn runs, **Send** steers. The prompt goes into the running turn. A long press on **Send** offers **Queue**, which waits for the turn to end. On the Mac these are Enter and Option-Enter.
- When no turn runs, a prompt starts a turn.
- `chasmd` can hold a steering prompt, for example while a manual `/compact` runs or while the worktree setup is not finished. The phone then shows the prompt as queued.
- A queued prompt has **Send now**, which makes it a steering prompt, and a button that removes it.
- On the server, a prompt never answers a request. Only the phone knows what its button said at the time of the tap, so the phone sends `answer` or `deny` instead of `prompt` in the next two cases.
- When the agent waits on a question, the typed text answers the question in the owner's words.
- When Claude Code waits on an approval, the typed text denies the tool call, and the text is the reason. The phone changes the label of **Send** to **Deny with reason**, because the owner could otherwise deny a call by accident.
- `agy` takes no prompt while one of its requests is open.

### Chat

- The chat shows prompts and replies in full. Each tool call is one line that opens with a tap. Reasoning is behind a similar line.
- The chat list is not a lazy stack. A lazy stack estimates the height of the rows that are not on the screen, and a wrong estimate left the chat empty when a request appeared. Because a plain stack is slow with many rows, the chat shows at most 200 items, and **Load older** brings back the rest.
- Approvals and questions are large buttons at the bottom of the screen. They come from Chasm's request data, not from screen text.
- The skill picker uses the slash commands that Chasm lists for the agent.
- Read state goes in both directions. When the owner reads a finished reply on the phone, the server sends `MarkSeen` to Chasm. When the owner reads it on the Mac, the phone stops showing it as done.

### Phone screens

The owner approved these screens on 2026-12-22. They follow the look of Chasm, so that the owner sees the same thing on the phone and on the Mac.

- The agent list has the levels of Chasm's sidebar: project, then branch with the added and deleted lines, then chat, then the subagents that work now. The title of a row is the chat title. A tap on a project folds it.
- The order is the order of Chasm's sidebar. It never follows the status, so a row stays in its place while agents work. A waiting row is yellow and says why the agent waits, for example "Wants approval". Idle agents are grey.
- A line at the top of the list counts the agents that need the owner and the agents that are done. A tap on a count opens the next one of them.
- The chat header shows the chat title, the model and the effort, the status, and the project and branch. When space is short, the project and the branch go away first.
- A wide chat also shows how much of the 5-hour and the 7-day limit of the plan is used. The agent settings show all limits, with the time when each one resets, also on a narrow screen. Chasm reads the numbers from the agents, so they change only while an agent works. From 90 %, as in Chasm, a limit has a warning.
- The app groups agents by the project ID, because two projects can have the same name. It then shows the branches of a folded project as a second line.
- The app always uses the colors of the Catppuccin Frappé theme, which the owner uses in Chasm, also when iOS is in light mode. It does not follow a theme change on the Mac. The status colors and symbols are those of Chasm.
- A swipe to the right on a row opens the chat and starts dictation.
- While a turn runs, a line above the compose box shows the time of the turn and **Stop**. **Stop** is not next to **Send**, so a missed tap does not stop the agent.
- Queued prompts are cards above that line, with **Send now** and **Remove**.
- An approval card shows the exact command or change, then **Allow**, **Always allow** with the rule that it adds, and **Deny**. When the compose box has text, **Send** becomes a wide red **Deny with reason** button.
- If a request has one question with one choice, a tap on an option sends the answer. Otherwise the owner chooses first and then taps **Answer**.
- When the owner holds the mic button to talk, the release sends the text. During an open request, the release keeps the text in the compose box, because it could otherwise deny a call by accident.
- Quick prompts show only when no turn runs and no request is open. Otherwise a tap on `commit` could steer a running agent by accident.
- On iPad, the list is a sidebar, with one or two chats next to it.
- The terminal, the key bar, the shell buttons, and the **+** button for a new worktree are gone.

### More of Chasm on the phone

The owner approved this plan on 2026-12-23. The steps are in the order in which we build them.

1. **Archive, snooze, and rename.** A swipe to the left on a row has **Archive** and **Snooze**. A long press has them too, with **Rename**. After **Archive**, the app offers **Undo** for a few seconds. **Archive** is off while the agent is busy, as in Chasm, and the app never forces it. The snooze times are those of Chasm: in 3 hours, this evening at 19:00, tomorrow at 9:00, and next Monday at 9:00. The app adds "until it needs me". Snoozed agents are in a folded group **Snoozed** at the end of the list, as in Chasm.
2. **Images in a prompt.** The app makes the image smaller and uploads it over HTTPS. The server writes the file into Chasm's attachment store, a folder that Chasm's own app and `chasmd` share, and `Send` names it. The bridge does not change. Only `server/internal/chasm` knows the folder. The app shows the images of a prompt in the chat, also those from the Mac.
3. **Preview of a dev server.** Chasm's `Jobs` topic has the ports of an agent's processes and says which ones show a web page. The server passes such a page on over the tailnet, only to the owner. The app opens it in a web view that goes through its own Tailscale node. The owner only looks at the page and uses it. There are no screenshots or notes for the agent.
   - An experiment on 2026-12-23 showed that a `WKWebView` works over the SOCKS proxy code of Tailscale, with hot reload in Vite 8 and Next.js 16. It ran in the simulator with an invented host name, not on a real tailnet.
   - Each dev server gets its own HTTPS port on the tailnet, with the same number as on the Mac. A path such as `/preview/5173/` on port 443 would break pages that load `/main.js`.
   - The server changes `Host` and `Origin` to the address on the Mac, and `Location` back. Without the new `Host`, Vite refuses the request. Without the new `Origin`, a Next.js page shows but its buttons do nothing. The server must not send `X-Forwarded-Host`, because Next.js then refuses server actions.
   - A cookie names the device, because a page cannot send the device token with its scripts and WebSockets. The cookie works for one port only, so a page cannot use it to open another dev server.
   - The web view never falls back to a direct connection. Another site does not load in the preview. The app offers to open it in Safari.
   - Chasm reads the ports every 15 seconds. It could do this faster with `WatchJobs`, but the bridge does not have that command, and we do not want to change the fork for it.
4. **New agent.** The owner chooses the project and Claude Code or `agy`, and types or speaks the prompt. The agent starts in a new worktree by default, or in the main checkout. Chasm names the branch from the prompt.
   - A new worktree is one action in Chasm, `CreateWorktree`, with the prompt in it. Chasm answers this action only when the setup is done, and a hook such as `npm install` can take minutes. So the server tells the phone `ok` as soon as Chasm shows the setup, and must not start the bridge again while the setup runs.
   - The main checkout needs two actions, `NewSession` and `Send`. The phone sends both, as `newAgent` and `prompt`. If the prompt fails, the text is in a "not sent" card in the new chat.
   - The agent has the action ID of the phone in `startedBy`, so the app knows which chat to open. A setup can end between two lists, so the setup list alone is not enough.
   - If a step of the setup fails, Chasm keeps the worktree and the prompt. The app shows the output with **Try again** and **Skip this step**. The agent then counts as waiting and sends a push.
   - The app opens the new chat by itself, but not if the owner opened another chat in the meantime.
   - The model and the effort of a new agent come with step 7.
5. **Changes.** The changed files and their diffs, for a worktree or for one turn.
   - Chasm compares the files. The server does not run git.
   - The owner chooses what to compare: the whole branch, which is the default, the uncommitted changes, or one of the last turns.
   - The phone gets the list first, and the diff of a file only when the owner opens it, because all diffs of a branch can be many megabytes.
   - The list loads again when the line counts of the worktree change in the agent list, and when the owner pulls it down. Chasm can also report each file change, but the phone does not need that.
   - The owner only reads the changes. There are no comments on lines.
6. **Merge and clean up.** The app shows the commits and the CI first, and then asks. It never skips Chasm's merge checks, and never removes a worktree that has uncommitted work.
7. **Model, effort, and mode** of an agent, and **Stop** for one background task. We build this step before step 6, because step 6 has more risk and gets a release of its own.
   - A tap on the title of the chat opens a sheet with the three settings. A value that the agent does not use yet shows as "Default → Plan", with the time when it takes over.
   - The phone can turn on **Bypass permissions**, but the app asks first. The chat header shows a mark while it is on. `agy` starts in this mode unless Chasm's settings say something else.
   - The running background commands and subagents are in a list above the compose box, each with **Stop**. The app asks first, because a stopped task cannot continue. `agy` cannot stop one task.
   - The sheet **New agent** has the model and the effort. If the owner chooses nothing, the agent uses its own default. The sheet has no mode, because `CreateWorktree` does not take one.
   - The app does not offer Chasm's **Fast** speed, because it costs more.

The owner does not need these on the phone: edit or move a queued prompt, mark as unread, rewind, and fork.

New code in the server and in the protocol gets its tests first. The screens have no tests.

### Pushes

- All rules in "Notifications and keep-awake" stay: the delays, the cooldowns, and the per-device rules.
- The source is a change of an agent's status in the agent list, as before. The server does not use Chasm's `AttentionRaised` events, because an event can get lost with the connection, and the next list always shows the current status. If the status changes back during the delay, the server sends no push.
- While the server has no connection to Chasm, it keeps the last agent list. A lost connection therefore never looks like agents that ended.
- During that time the server sends no quiet update to the Live Activity and does not start a panel. The panel turns grey when its `stale-date` passes, at most 15 minutes later, so old counts do not look new. A panel without active agents still ends. When Chasm is back, the server waits 3 s for the new list and then updates the panel. A panel that is already grey gets this update with priority 10, because a locked phone shows a quiet one late.
- "Needs you" also covers a failed turn, a lost run, a rate limit, and an expired sign-in.

### Run the fork on the Mac

- For development, use a debug build. It takes the channel `dev-chasm` from the name of its directory, so its data and sockets are separate from the installed Chasm.
- To test with the real agents, run the fork's `chasm` with `CHASM_CHANNEL=stable`. The installed app stays in place. This works only while the fork and the installed `chasmd` have the same protocol version. Prompts and approvals then reach real agents.
- To run the whole fork beside the installed app, run `just install --channel rekku` in `chasm/`. The app build needs Apple's Metal Toolchain. The bridge does not need the app build.
- When upstream ships the bridge, use the `chasm` command of the installed app. It always matches its own `chasmd`.

### Keep the fork in step with upstream

Upstream made 629 commits in the week before 2026-12-22, but only eight releases (v0.1.0 to v0.1.7). The bridge must speak the protocol version of the installed Chasm, so the fork follows releases and not upstream's `main`.

- `just chasm-bridge` is the command for everybody. It gets the published fork into its own clone in `~/Library/Caches/Rekku/chasm-bridge`, rebases the fork's commits onto the release of the installed Chasm, builds and checks the bridge, and installs it. We do not publish ready-made bridges, because each Chasm release would need a new one. If the rebase has a conflict, the user must wait until the maintainer updates the fork.
- `just chasm-sync` is for the maintainer. It shares its steps with `just chasm-bridge` through `scripts/chasm-common.sh`, but works in `chasm/` and also records the test examples. It reads the version of the installed Chasm, fetches upstream, and rebases the fork's commits onto that release tag. It then builds the bridge, runs its tests, records new examples with `scripts/chasm-examples`, runs the tests of `server/internal/chasm` on them, checks the bridge against the running Chasm, and installs it as `~/Library/Application Support/Rekku/bin/chasm`. If a step fails, it keeps the last working bridge and reports the failure.
- The rebase rewrites the fork's `main`. The command does not push. The maintainer decides when to force-push to GitHub. Users get only what is published there.
- When the bridge reports another protocol version, the server tells the phone and `Rekku.app`. Both show "Chasm was updated, run `just chasm-bridge`" instead of a plain connection error.
- The tests of `server/internal/chasm` read saved examples of Chasm's JSON. Each sync refreshes the examples from a fake agent, never from the owner's real chats. A renamed field then fails a test on the Mac. The recorder sends the same commands as the server, so a renamed command stops the recording.
- All of this ends when upstream ships the bridge, except for the JSON examples.

### Milestones for the move

| Milestone | Result |
|---|---|
| C1 | `chasm ctl bridge` works in the fork against a fake agent on the dev channel. Then it works read-only against the real agents. `just chasm-sync` works. |
| C2 | The new `PROTOCOL.md`, its fixtures, and `server/internal/chasm`. The server sends the agent list and one chat. |
| C3 | The phone shows the agent list and the live chat. The owner can prompt, steer, queue, approve, answer, and interrupt. |
| C4 | Pushes, the Live Activity, and read state use Chasm. |
| C5 | The tmux, workmux, and dialog code and libghostty-spm are gone. `AGENTS.md` and this file describe only Chasm. |

## Rejected options

- **Fork Remux.** Remux is MIT-licensed and works, but its tmux engine is Zig code in a Ghostty fork that comes as a prebuilt binary from one maintainer. Most of its 75,000 lines of Swift are features Rekku does not need. Read it for ideas.
- **Fork MobileMux.** The repo is deleted.
- **SSH to macOS Remote Login.** See "Connection and trust".
- **Our own Claude Code hooks.** Chasm already reports the status.
- **A Swift server (Hummingbird).** The owner chose Go for the backend.
- **Protobuf.** JSON is readable in logs and needs no code generator.
- **One open Rekku client stops pushes to all devices.** A grace period or a dead socket stopped pushes, and an iPad left open stopped pushes to the iPhone. Now an open client only delays the "needs you" pushes to the other devices, for at most 5 minutes.
- **Alerts on the Live Activity.** The server cannot know if the owner swiped the panel away, so the alert could get lost. The "needs you" push makes the sound.
- **An update token for each Live Activity.** The app would have to send the token to the Mac from the background, over the tailnet. The broadcast channel needs no app.
- **A Live Activity button that stops the Mac server.** After it, the phone cannot reach the Mac, so Rekku could start again only at the Mac.
- **Quit the app from the Pause button.** iOS shows pushes without the app, so quitting stops nothing. Apple's guidelines also say that an app must not quit itself.
