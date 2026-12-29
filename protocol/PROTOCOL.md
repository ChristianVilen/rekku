# Rekku protocol

This document describes protocol version 2, which the Rekku app and the `rekku` server use. Version 2 shows the agents of Chasm. Version 1 showed tmux panes, and no server or app supports both. `fixtures/` holds one example of each message. The Go tests and the Swift tests decode each fixture and encode it again, and the result must equal the fixture.

To change the protocol, change this document and the fixtures first. Then change the Go code and the Swift code until both test suites pass.

This protocol does not copy Chasm's own protocol, which changes often. Only the server knows Chasm's messages.

## Transport

The server listens on HTTPS at `https://rekku.<tailnet>.ts.net`, inside the tailnet only.

Each request must pass two checks:

1. The Tailscale login of the caller, from `WhoIs`, is the login of the owner. The owner is the user who added the `rekku` device to the tailnet.
2. The request has the header `Authorization: Bearer <device token>`, and the token belongs to a paired device. `POST /v1/pair` is the one request that has no token.

If check 1 fails, the server answers `403`. If check 2 fails, the server answers `401`.

| Request | Use |
|---|---|
| `POST /v1/pair` | Trade a one-time code for a device token. |
| `GET /v1/ws` | Open the WebSocket. |
| `POST /v1/images` | Upload an image for a [`prompt`](#prompt). |
| `GET /v1/images/<image>` | Get an image of a chat. |

The server also opens other ports for [previews](#previews). They have a check of their own instead of check 2.

## Pairing

`rekku pair` prints a QR code that holds this URL:

```
rekku://pair?host=rekku.example.ts.net&code=K7QM2XWD
```

The code has 8 characters from the set `ABCDEFGHJKMNPQRSTVWXYZ23456789`. The server accepts a code one time, and only for 5 minutes after `rekku pair` made it.

The phone sends `POST /v1/pair` with the header `Content-Type: application/json` and a JSON body (`fixtures/pair_request.json`):

| Field | Type | Meaning |
|---|---|---|
| `code` | string | The code from the QR code. |
| `deviceName` | string | A name for the device list, for example `Christian's iPhone`. |

The server answers `200` with a JSON body (`fixtures/pair_response.json`):

| Field | Type | Meaning |
|---|---|---|
| `deviceId` | string | The ID that `rekku devices` shows. |
| `token` | string | The device token. The server keeps only a SHA-256 hash of the token, so the phone gets the token one time. |

If the code is wrong, used, or too old, the server answers `403` with an error body (`fixtures/pair_error.json`) that has the fields `code` and `message` of the [`error`](#error) message. The value of `code` is `pair_code_invalid`.

If the media type in `Content-Type` is not `application/json`, the server answers `415` with the same error body and the code `bad_message`. It does not check the code, so such a request does not count as a wrong code. Parameters such as `charset` are allowed. A web page can send other types to any server without permission, and could otherwise use up the wrong codes that the server allows.

If the server cannot read the request body, it answers `400` with the same error body and the code `bad_message`. If the server cannot save the new device, it answers `500` with plain text.

## Images

An image object describes one image (`fixtures/image.json`):

| Field | Type | Meaning |
|---|---|---|
| `image` | string | The image ID: the SHA-256 of the file in lowercase hexadecimal. |
| `type` | string | The media type: `image/jpeg`, `image/png`, `image/gif`, or `image/webp`. |
| `width` | integer | The width in pixels. |
| `height` | integer | The height in pixels. |
| `bytes` | integer | The size of the file. |

To send an image, the phone first uploads it with `POST /v1/images`. The body is the file, and the header `Content-Type` is `image/jpeg` or `image/png`. The phone makes the image smaller first: the longer side has at most 1568 pixels, and the file has at most 1,200,000 bytes. The server takes a file of at most 3,750,000 bytes, which is Chasm's limit for one image. But Chasm also refuses a prompt with more than about 12.5 MB of images, and with the lower limit 10 images always fit. The phone also removes the metadata, for example the place where the owner took the photo.

The server puts the file in Chasm's store on the Mac and answers `200` with the image object. The phone sends this object without a change in `images` of `prompt`. An upload of the same file again is safe and gives the same answer. Chasm deletes an image that no prompt uses after some time.

`GET /v1/images/<image>` answers with the file and its media type. The content of an image ID never changes, so the phone can keep the file.

If a request fails, the body is an error body, as for [pairing](#pairing):

| Status | Code | When |
|---|---|---|
| `400` | `bad_message` | The file is not an image of the type in `Content-Type`, or the image ID is not valid. |
| `404` | `unknown_image` | Chasm's store does not have the image. |
| `413` | `bad_message` | The file or the image is too large. |
| `500` | `server_error` | The server could not read or save the file. |

## Previews

A preview shows the web page of a dev server on the Mac, for example Vite on `localhost:5173`. `previews` in [`agents`](#agents) lists the dev servers of an agent. The phone sends [`openPreview`](#openpreview) and gets a URL and a token in [`preview`](#preview).

The URL is `https://rekku.<tailnet>.ts.net:<port>/`, with the same port number as the dev server. The server opens this port on the tailnet only and passes each request on to `localhost:<port>`, WebSockets too. The page is therefore at the root path, as on the Mac.

A page cannot send the header `Authorization` for its images, scripts, and WebSockets. For this reason, a preview uses a cookie:

1. Before the first load, the phone puts the token into the cookie store of the web view, with the name `rekku_preview`, the host of the URL, the path `/`, and the attributes `Secure` and `HttpOnly`.
2. Each request must come from the owner, as in [Transport](#transport), and must have this cookie. The token must belong to this port and to a device that is still paired. If not, the server answers `403`.
3. The server removes the cookie before it passes the request on, so the dev server never gets it.

The token belongs to one device and one port. While the port is open, `openPreview` from the same device gives the same token. The server closes the port when it had no request and no open connection for 10 minutes. It forgets the tokens then, and also when it restarts.

While a preview is on the screen, the phone sends `openPreview` again after each new `welcome`, and puts the new token into the same cookie store. The page can then connect again by itself.

If the dev server does not answer, the server answers `502` with a small page that loads the real page again as soon as the dev server is back.

A page can reach only its own dev server. A page that calls another port with a fixed address such as `http://localhost:3001` does not work on the phone.

## WebSocket messages

A device can have more than one WebSocket. An iPad that shows two chats has two, because a connection has at most one open chat. After a network change, the old one can also stay open on the server until its ping fails. The server does not close it for a new one. Each text frame holds one JSON message. A receiver ignores binary frames.

- Each message is a JSON object with a string field `type`.
- Field names use camelCase.
- A field that is optional and has no value is absent. The value `null` is not used.
- A receiver ignores fields that it does not know. A receiver ignores a message with a `type` that it does not know.
- An agent ID, an item ID, a request ID, and a turn ID are strings that the server chooses. The phone does not read a meaning from them.
- Times are Unix time in seconds.

Each message from the phone, apart from `hello`, has an integer field `id`. The phone chooses the value, and each `id` is used one time on a connection. The server answers each of these messages with one [`ok`](#ok) or one [`error`](#error) that has the same number in the field `re`. Each of them can fail with `bad_message`.

### Actions

A message that makes an agent do something also has a string field `action`. These messages are `prompt`, `queued`, `approve`, `deny`, `answer`, `interrupt`, `markSeen`, `snooze`, `wake`, `archive`, `unarchive`, `rename`, `setModel`, `setEffort`, `setMode`, `stopTask`, `newAgent`, and `setup`.

`action` is a new ULID that the phone makes at the time of the tap. Chasm runs each action one time. If the connection closes before the answer arrives, the phone sends the message again on the next connection with a new `id`, the same `action`, and the same content. Chasm then runs the action if it did not run before, and gives the result that it stored if it did.

The phone sends an action again for at most 60 seconds after the tap. After that, it shows the action as not sent and lets the owner decide.

The server runs the actions of a connection at the same time and does not keep their order. The phone therefore keeps the prompts of one agent in order: it sends the next prompt only after it has the answer to the one before, or after it gave up on that one. `setModel`, `setEffort`, and `setMode` are in the same order, so that a prompt runs with the settings that the owner chose before it. If one of these three was still on its way when the owner sent the prompt, and it then fails, the phone does not send the prompt. Otherwise the agent could, for example, still run in the mode `bypass`.

## Connection sequence

1. The phone opens `GET /v1/ws` with its device token.
2. The phone sends [`hello`](#hello).
3. The server sends [`welcome`](#welcome), then [`chasm`](#chasm), then [`agents`](#agents), [`projects`](#projects), and [`setups`](#setups), then [`usage`](#usage) and [`awake`](#awake). Until the server has the first data from Chasm, it leaves out `agents`, `projects`, `setups`, and `usage`. It sends them when Chasm connects.
4. The server sends each of these messages again when its content changes. Each message holds the full content.
5. The phone sends [`openChat`](#openchat) to follow one agent. One connection has at most one open chat.

If the protocol version in `hello` is not a version that the server supports, the server sends `error` with the code `protocol_version` and closes the WebSocket.

A connection does not survive a network change. The phone opens a new WebSocket and starts the sequence again.

## Messages from the phone

### `hello`

The first message on a connection. It has no `id`.

| Field | Type | Meaning |
|---|---|---|
| `protocol` | integer | The protocol version, `2`. |
| `app` | string | The version of the app, for logs. |

### `openChat`

Follow the chat of one agent. If another chat is open on this connection, the server closes that chat first.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `agent` | string | The agent ID. |
| `count` | integer | How many of the newest items the phone wants first, from 1 to 200. |

The server answers `ok`. Then it sends [`chat`](#chat), [`chatState`](#chatstate), [`settings`](#settings), and [`commands`](#commands), and after that each change. If the server cannot follow the chat after its `ok`, it sends an `error` without `re`.

Errors: `bad_message` when `count` is not from 1 to 200, `unknown_agent`, `chasm_unavailable`.

### `closeChat`

Stop following the open chat.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |

### `loadOlder`

Ask for the items before the oldest item that the phone has. The server answers `ok` and then sends [`chatOlder`](#chatolder).

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |

Errors: `no_open_chat`, `chasm_unavailable`.

### `openItem`

Ask for the full content of one item of the open chat, for example when the owner taps a tool call. The server sends [`itemDetail`](#itemdetail) and then `ok`.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `item` | string | The item ID. |

Errors: `no_open_chat`, `unknown_item`, `chasm_unavailable`.

### `prompt`

Send a prompt to an agent. The chat does not have to be open.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `text` | string | The text. It can have more than one line, and it has at most 256 KiB in UTF-8. It must not be blank, except when the prompt has `images`. |
| `mode` | string | `steer` puts the prompt into the running turn. `queue` waits for the turn to end. |
| `images` | array, optional | From 1 to 10 [image objects](#images), in the order in which the agent gets them. |

When no turn runs, both modes start a turn. `ok` means that Chasm has the prompt, not that the agent has read it. Until the agent takes the prompt, it is in `queued` of [`chatState`](#chatstate).

A prompt never answers an open request. The phone sends `answer` or `deny` for that, because only the phone knows what its button said when the owner tapped it.

Errors: `bad_message`, `unknown_agent`, and the [action errors](#error).

### `queued`

Change a prompt that the agent has not taken yet.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `prompt` | string | The `prompt` of the entry in `queued` of [`chatState`](#chatstate). |
| `do` | string | `sendNow` puts a queued prompt into the running turn. `remove` deletes a queued prompt. `resend` sends a prompt with the state `unsure` or `failed` again. `discard` deletes such a prompt. |

Errors: `unknown_agent`, and the [action errors](#error).

### `approve`

Allow the tool call that an agent waits on.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `request` | string | The request ID. |
| `always` | boolean, optional | `true` to allow calls like this one from now on. Only for a request that has the field `always`. |

Errors: `unknown_agent`, and the [action errors](#error).

### `deny`

Refuse a request of any kind.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `request` | string | The request ID. |
| `reason` | string, optional | A text for the agent. Only for a request that has `takesReason`. |

Errors: `unknown_agent`, and the [action errors](#error).

### `answer`

Answer the questions of a request.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `request` | string | The request ID. |
| `answers` | array | One object for each question, in the order of the questions. |

Each answer object:

| Field | Type | Meaning |
|---|---|---|
| `labels` | array | The labels of the options that the owner chose. The array can be empty. |
| `text` | string, optional | An answer in the owner's own words. Only for a question that has `ownAnswer`. |

Errors: `unknown_agent`, and the [action errors](#error).

### `interrupt`

Stop the running turn of an agent.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `turn` | string | The `turn` of [`chatState`](#chatstate). If another turn runs by now, nothing stops and the server answers `outdated`. |

Errors: `unknown_agent`, and the [action errors](#error).

### `markSeen`

Tell Chasm that the owner has read an agent's reply. The phone sends this when the end of the chat is on the screen, the app is active, and `unread` of [`chatState`](#chatstate) is `true`.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `turn` | string | The `lastTurn` of [`chatState`](#chatstate). A later turn stays unread. |

Errors: `unknown_agent`, and the [action errors](#error).

### `snooze`

Set an agent aside for a time. A snoozed agent is not `waiting` or `done`, and it sends no push. Chasm ends the snooze at `until`, or earlier when the agent needs the owner for a new urgent reason. A new `snooze` replaces the old one.

On the Mac, the owner can also snooze an agent until they wake it. A new reason or a prompt does not end that snooze. This message cannot start it.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `until` | integer, optional | The time when the snooze ends. Absent to snooze the agent until it needs the owner. If the time is in the past, the server answers `outdated`. |

Errors: `unknown_agent`, and the [action errors](#error).

### `wake`

End the snooze of an agent. The server answers `ok` also when the agent is not snoozed.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |

Errors: `unknown_agent`, and the [action errors](#error).

### `archive`

Archive an agent. Chasm stops its process, and the agent leaves [`agents`](#agents). Its chat and its worktree stay on the Mac. An agent that never got a prompt and has no draft is deleted instead, and `unarchive` cannot bring it back. The server answers `rejected` while a turn runs, while a request is open, or while a prompt is on its way to the agent.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |

Errors: `unknown_agent`, and the [action errors](#error).

### `unarchive`

Undo one `archive`. The agent comes back to [`agents`](#agents). If the owner restored the agent or archived it again in the meantime, the server answers `outdated`.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID of this message. |
| `agent` | string | The agent ID. The agent is not in `agents` now, but the server still knows it. |
| `archive` | string | The `action` of the `archive` message to undo. |

Errors: `unknown_agent` when Chasm does not have the agent any more, and the [action errors](#error). The server answers `chasm_unavailable` while Chasm still stops the agent. The phone can then send the same `action` again.

### `rename`

Give an agent's chat a title. It replaces the title that the agent gave.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `title` | string | The new title, at most 200 Unicode code points. An empty or blank `title` removes the owner's title, and the agent's title comes back. |

Errors: `unknown_agent`, and the [action errors](#error).

### `setModel`

Choose the model of an agent, from its next turn on. A turn that runs keeps its model.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `model` | string | The `model` of an entry in `models` of [`settings`](#settings). |

Errors: `bad_message`, `unknown_agent`, and the [action errors](#error).

### `setEffort`

Choose the reasoning effort of an agent, from its next turn on.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `effort` | string | One of the `efforts` of the model that the next turn uses. |

Errors: `bad_message`, `unknown_agent`, and the [action errors](#error).

### `setMode`

Choose the permission mode of an agent. Claude Code takes it at once, also during a turn. Antigravity takes it from its next turn, and restarts for a change to or from `bypass`.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `mode` | string | The `mode` of an entry in `modes` of [`settings`](#settings). |

Errors: `bad_message`, `unknown_agent`, and the [action errors](#error).

### `stopTask`

Stop one background command or one subagent. The turn of the agent goes on. A stopped task cannot continue.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `agent` | string | The agent ID. |
| `task` | string | The `task` of an entry in `tasks` of [`chatState`](#chatstate). If the task does not run any more, the server answers `outdated`. |

Errors: `bad_message`, `unknown_agent`, and the [action errors](#error).

### `loadModels`

Ask for the models that a new agent can start with. The server sends [`models`](#models) and then `ok`. The first answer for a project can take up to 20 seconds, because Chasm asks the agent's program. The phone waits longer than that.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `project` | string | The project ID from [`projects`](#projects). |
| `kind` | string | `claude` or `agy`. |

Errors: `bad_message`, `unknown_project`, `chasm_unavailable`, and `server_error` when Chasm cannot get the models.

### `newAgent`

Start a new agent.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `project` | string | The project ID from [`projects`](#projects). |
| `kind` | string | `claude` or `agy`. |
| `place` | string | `worktree` makes a new worktree for the agent. `main` starts the agent in the project's main checkout, or in its folder when the project has no git repository. |
| `text` | string, optional | The first prompt, with the limits of `text` in [`prompt`](#prompt). Only for `worktree`. |
| `images` | array, optional | The images of the first prompt, as in [`prompt`](#prompt). Only for `worktree`. |
| `model` | string, optional | The `model` of an entry in [`models`](#models). Absent for the agent's own default. Only for `worktree`. |
| `effort` | string, optional | One of the `efforts` of `model`, or of the model with `default` when `model` is absent. Absent for the agent's own default. Only for `worktree`. |

For `worktree`, the message must have `text` that is not blank, or `images`. Chasm names the branch from the text, which can take a few seconds. Then it makes the worktree as the project's `.chasm.yaml` says. `ok` means that this setup has started. If Chasm refuses the `model` or the `effort`, this can also show as a setup that stopped. [`setups`](#setups) shows it until it ends. The agent is in [`agents`](#agents) as soon as the worktree has its files, and gets the prompt when the setup ends.

For `main`, the message has no `text`, `images`, `model`, or `effort`. `ok` means that Chasm has made the agent. When the agent is in `agents`, the phone sends [`setModel`](#setmodel) and [`setEffort`](#seteffort) if the owner chose them, and then the first prompt with [`prompt`](#prompt). If one of the two settings fails, the phone does not send the prompt and shows it as not sent. In this way each message is one action in Chasm, and a prompt that fails is shown in the chat of the new agent.

The phone finds the new agent by `startedBy` in `agents`, which is the `action` of this message.

Errors: `bad_message`, `unknown_project`, and the [action errors](#error).

### `setup`

Change the [setup](#setups) of a new worktree.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `action` | string | The [action](#actions) ID. |
| `setup` | string | The `setup` of the entry in [`setups`](#setups). |
| `attempt` | string | The `attempt` of the entry. If another attempt runs by now, the server answers `outdated`. |
| `do` | string | `retry` runs the step that stopped again. `skip` leaves out the step that stopped and runs the rest. Only for a setup with `canSkip`. `stop` stops a setup that runs. `dismiss` forgets a setup that stopped, and its prompt. Only for a setup without an `agent`. |

For `retry` and `skip`, `ok` means that the new attempt has started. If `stop` comes before the worktree has its files, Chasm removes the worktree again.

Errors: `bad_message`, and the [action errors](#error).

### `openPreview`

Open a dev server of an agent for a web view. The server sends [`preview`](#preview) and then `ok`. See [Previews](#previews).

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `agent` | string | The agent ID. |
| `port` | integer | The `port` of an entry in `previews` of the agent. |

If the port is open already, the server answers also when the dev server is not in `previews` any more. A dev server that restarts leaves the list for a short time.

Just after the server starts, it does not know the dev servers yet and answers `chasm_unavailable`. The phone then waits a few seconds and sends `openPreview` again.

Errors: `unknown_agent`, `unknown_preview`, `chasm_unavailable`, and `server_error` when the server cannot open the port.

### `loadChanges`

Ask for the files that changed in the worktree of an agent. The server sends [`changes`](#changes) and then `ok`. The chat does not have to be open.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `agent` | string | The agent ID. |
| `scope` | string | `branch` for everything since the base of the worktree: its commits and all uncommitted changes, new files too. In the main checkout, Chasm chooses the base. `uncommitted` for everything since the last commit. `turn` for one turn of the agent: from its prompt to the next one, or to now for the latest turn. A turn has all changes from that time, also those that the owner or another agent made. |
| `turn` | string, optional | Only for the scope `turn`: the `turn` of an entry in `turns` of [`changes`](#changes). |

Errors: `bad_message`, `unknown_agent`, `chasm_unavailable`, and `server_error` when Chasm cannot read the changes.

### `loadDiff`

Ask for the diff of one file. The server sends [`diff`](#diff) and then `ok`.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `agent` | string | The agent ID. |
| `scope` | string | As in [`loadChanges`](#loadchanges). |
| `turn` | string, optional | As in [`loadChanges`](#loadchanges). |
| `path` | string | The `path` of an entry in `files` of [`changes`](#changes). |
| `oldPath` | string, optional | The `oldPath` of the same entry. |

Errors: the same as for [`loadChanges`](#loadchanges).

### `setAwake`

Set or cancel the server's manual keep-awake timer.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `seconds` | integer | How long to keep the Mac awake from now, in seconds, at most 86400 (24 hours). `0` cancels the manual timer. |

The server answers `ok` and sends [`awake`](#awake) to each connected phone.

Errors: `bad_message`.

### `pushConfig`

Register the device's APNs token and notification preferences. The phone sends this after `welcome` and whenever the token or preferences change.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `token` | string, optional | The APNs device token in hexadecimal, at most 256 characters. The server stores it in lowercase. Absent if push notifications are not registered. |
| `sandbox` | boolean, optional | `true` when the app uses the APNs sandbox environment (debug builds). Absent or `false` for production. |
| `notifyAlways` | boolean | `true` to send pushes even while the owner is active at the Mac. `false` sends them only when the owner is away. |
| `notifyDone` | boolean | `true` to send pushes when an agent finishes, in addition to `needs you` pushes. An iPhone that shows the Live Activity panel does not get them, because the panel shows the change. |

Errors: `bad_message`, `server_error`.

### `appState`

Tell the server if the app is active on the screen. The phone sends this after `welcome`, each time the app becomes active, and each time the app leaves the screen.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `active` | boolean | `true` while the app is active on the screen. `false` after the app leaves the screen, also during the grace period in the background. |

The server keeps the last value for each device and answers `ok`. While the value is `true`, the server sends no pushes to that device, because the app shows the events itself. The other devices get no "done" pushes in this time, and their "needs you" pushes wait for at most about 5 minutes. When the last WebSocket of the device closes, the server forgets the value. If the value was still `true` at that time, the server sends the device the pushes that it held back, for agents that are still in the same state.

Errors: `bad_message`.

### `liveActivityConfig`

Register the device for the Live Activity panel. The phone sends this after `welcome` and whenever a field changes. An iPad does not send it.

| Field | Type | Meaning |
|---|---|---|
| `id` | integer | The request number. |
| `token` | string, optional | The ActivityKit push-to-start token in hexadecimal, at most 256 characters. The server stores it in lowercase. Absent if iOS gave the app no token. |
| `sandbox` | boolean, optional | `true` when the app uses the APNs sandbox environment (debug builds). Absent or `false` for production. |
| `enabled` | boolean | `true` when iOS lets the app show Live Activities. |

The server keeps the values for each device and answers `ok`. It starts a panel only on a device that has a token and has `enabled` set to `true`. The content of the panel is a [panel state](#panel-state).

Errors: `bad_message`, `server_error`.

## Panel state

The panel state is the content of the Live Activity panel. It does not go through the WebSocket. The server sends it to APNs as the `content-state` of an ActivityKit push, and iOS gives it to the app's widget extension. It has no `type` field. The widget extension cannot decode a panel state that lacks a required field, and the panel then keeps its old content.

| Field | Type | Meaning |
|---|---|---|
| `waiting` | integer | The number of agents with the status `waiting`. |
| `working` | integer | The number of agents with the status `working`. |
| `done` | integer | The number of agents with the status `done`. |
| `rows` | array | At most 3 row objects, in the order that the panel shows them. The array can be empty. |
| `more` | integer | The number of agents that have no row. |

Each row object:

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. A tap on the row opens this chat. |
| `project` | string | The project name. |
| `branch` | string | The git branch. If the agent has no branch, the worktree name. |
| `status` | string | `working`, `waiting`, or `done`. |
| `since` | integer, optional | The time when the agent got this status. |

A row has no agent title, because the lock screen is visible to other persons.

An agent with the status `idle` is not in the panel state. It has no row, and the counts and `more` do not include it.

## Messages from the server

### `welcome`

The answer to `hello`.

| Field | Type | Meaning |
|---|---|---|
| `protocol` | integer | The protocol version that the server uses on this connection. |
| `server` | string | The version of the server. |
| `hostname` | string | The name of the Mac, for the title in the app. |

### `chasm`

The server's connection to Chasm.

| Field | Type | Meaning |
|---|---|---|
| `state` | string | `connected`; `connecting` while the server tries to reach Chasm; `outdated` when Chasm speaks another version than the installed bridge. |
| `message` | string, optional | A sentence for the owner, for example "Chasm was updated, run `just chasm-bridge`". |

While the state is not `connected`, the phone keeps the agents and the chat on the screen, shows that they can be old, and turns off the buttons that send an action.

### `agents`

The full list of agents. It has the Claude Code and Antigravity agents of Chasm. It leaves out archived agents, side chats, automation runs, and agents of other kinds.

| Field | Type | Meaning |
|---|---|---|
| `agents` | array | One object for each agent. The array can be empty. |

Each agent object:

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. |
| `project` | string | The project name. |
| `projectId` | string, optional | The project ID, as `project` in [`projects`](#projects). The app groups agents by this field, because two projects can have the same name. When it is absent, the app groups by the name. |
| `worktree` | string | The name of the worktree's directory. |
| `branch` | string, optional | The git branch. |
| `status` | string | `waiting`, `working`, `done`, or `idle`. See the table below. |
| `reason` | string, optional | Why the agent is `waiting`. See the table below. |
| `since` | integer, optional | The time when the agent got this status. For an `idle` agent, the time of its last activity, as in Chasm's sidebar. Absent when the agent did nothing yet. |
| `title` | string, optional | The title of the chat. |
| `kind` | string | `claude` or `agy`. |
| `model` | string, optional | The model. |
| `uncommitted` | boolean, optional | `true` when the worktree has changes that are not committed. |
| `commits` | integer, optional | The number of commits that the branch has and its base branch does not have. Absent when it is 0. |
| `main` | boolean, optional | `true` when the worktree is the project's main checkout. |
| `added` | integer, optional | The number of lines that the worktree adds, compared with its base. Absent when it is 0. |
| `deleted` | integer, optional | The number of lines that the worktree deletes, compared with its base. Absent when it is 0. |
| `subagents` | array, optional | The subagents that work now, in the order in which they started. Absent when there are none. |
| `snoozed` | boolean, optional | `true` when the owner snoozed the agent. The app shows it in a group of its own. |
| `snoozedUntil` | integer, optional | The time when the snooze ends. Absent when the agent is not snoozed, or when the snooze has no end time: then it ends when the agent needs the owner, unless `snoozedUntilWoken` is `true`. |
| `snoozedUntilWoken` | boolean, optional | `true` when the snooze ends only when the owner wakes the agent. |
| `previews` | array, optional | The dev servers that show a web page: those that the agent started, and all others in its worktree. Sorted by `port`. Absent when there are none. A new one can take 15 seconds to appear. |
| `startedBy` | string, optional | The `action` of the [`newAgent`](#newagent) message that started the agent. The server forgets it when it restarts. |

Each preview object:

| Field | Type | Meaning |
|---|---|---|
| `port` | integer | The port on the Mac. |
| `command` | string, optional | The command that runs, for example `npm run dev`, at most 200 Unicode code points. |

Agents with the same `projectId` and `worktree` share one worktree, and have the same `branch`, `uncommitted`, `commits`, `main`, `added`, and `deleted`.

The order of the array is the order on the screen. Agents of one project are next to each other, and so are agents of one worktree.

- First come the projects with an agent that is `waiting`, `working`, or `done`, in the order of Chasm's sidebar on the Mac.
- Then come the other projects, with the latest activity first. The start of a new agent counts as activity. Projects with the same time keep the order of the sidebar.
- The worktrees of a project and the agents of a worktree have the order of the sidebar.

Snoozed agents do not change the place of their project.

Each subagent object:

| Field | Type | Meaning |
|---|---|---|
| `title` | string | What the subagent does, in a few words. |
| `since` | integer, optional | The time when the subagent started. |
| `approval` | boolean, optional | `true` when a tool call of the subagent waits for approval. |

The first row that fits gives the status:

| Status | When |
|---|---|
| `waiting` | The agent needs the owner. `reason` says why. |
| `working` | A turn runs. |
| `done` | The last turn ended and the owner has not read the reply. |
| `idle` | Everything else. |

| Reason | Meaning |
|---|---|
| `approval` | A tool call waits for approval. |
| `question` | The agent asked a question. |
| `turnFailed` | The last turn ended with an error. |
| `runLost` | The agent's process ended during its work, or it did not start. |
| `rateLimited` | The provider refuses requests until its limit resets. |
| `signedOut` | The agent needs a new sign-in on the Mac. |
| `setupStopped` | The setup of the agent's new worktree stopped. The agent gets its prompts only after a `retry` or a `skip` in [`setup`](#setup). |
| `other` | Something else that the owner must handle on the Mac. The app shows an unknown reason in the same way. |

### `projects`

The projects in which the owner can start an agent: those that Chasm's sidebar lists, in its order, and then the other projects that have an agent in [`agents`](#agents).

| Field | Type | Meaning |
|---|---|---|
| `projects` | array | One object for each project. The array can be empty. |

Each project object:

| Field | Type | Meaning |
|---|---|---|
| `project` | string | The project ID. |
| `name` | string | The project name, as in `project` of an agent object. Two projects can have the same name. |
| `kind` | string, optional | The kind of the last agent that the owner started in the project, `claude` or `agy`. Absent when there is none, or when it is of another kind. |
| `worktrees` | boolean, optional | `true` when the project is a git repository. Without it, `newAgent` takes only the `place` `main`. |

### `setups`

The setups of new worktrees that run or stopped, also those that the owner started on the Mac. It leaves out the setups for agents that are not in [`agents`](#agents) because of their kind. A setup leaves the list when it is done, and also when Chasm removes the worktree again, for example after a `stop`. In that case, no agent with its ID in `startedBy` appears.

| Field | Type | Meaning |
|---|---|---|
| `setups` | array | One object for each setup, the oldest first. The array can be empty. |

Each setup object:

| Field | Type | Meaning |
|---|---|---|
| `setup` | string | The setup ID. For a setup from [`newAgent`](#newagent), it is the `action` of that message. |
| `attempt` | string | The ID of the current or last attempt. |
| `project` | string | The project name. |
| `branch` | string, optional | The git branch. |
| `agent` | string, optional | The agent ID. Absent until Chasm has made the agent, or when the setup is only for a worktree. |
| `state` | string | `running`; `stopping` after a `stop`, until the step ends; `stopped` when a step failed or the owner stopped it. The app shows an unknown state as `running`. |
| `step` | string, optional | What the setup does now, or the step at which it stopped, for example `npm install`. At most 200 Unicode code points. |
| `message` | string, optional | Why the setup stopped. At most 1000 Unicode code points. |
| `output` | string, optional | For a `stopped` setup, the last lines that the attempt wrote, at most 4 KiB. Lines of the steps before can be in it. |
| `canSkip` | boolean, optional | `true` when the setup can go on without the step at which it stopped. |
| `since` | integer, optional | The time when the current or last attempt started. |

### `chat`

The newest items of the open chat. The phone replaces all items that it has for this agent. The server sends `chat` again when the old items are not valid any more, for example after a new connection to Chasm or after the owner rewound the chat on the Mac.

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. |
| `items` | array | The items, oldest first. |
| `older` | boolean | `true` when the chat has items before these. |

Each item object:

| Field | Type | Meaning |
|---|---|---|
| `id` | string | The item ID. |
| `pos` | integer | The place in the chat. The phone sorts items by `pos`. The numbers have gaps. |
| `at` | integer | The time of the item. |
| `kind` | string | See the table below. The app shows an item of an unknown kind as a `notice`. |
| `state` | string | `running`, `complete`, `failed`, or `interrupted`. |
| `text` | string | The text to show. For a `tool`, one line that says what the call does, for example `Edited ws.go`. |
| `cut` | boolean, optional | `true` when `text` is only the start of a longer text. The server sends at most 32 KiB of it. `openItem` gives the whole text. |
| `detail` | boolean, optional | `true` when a tap can open more content with `openItem`. |
| `from` | string, optional | For a `prompt` that the owner did not write: who sent it, for example the title of another agent. |
| `images` | array, optional | For a `prompt`, its [image objects](#images). `text` does not name them. |

| Kind | Meaning |
|---|---|
| `prompt` | A prompt. |
| `reply` | Text from the agent, in Markdown. |
| `reasoning` | The agent's reasoning. The app shows one line that opens with a tap. |
| `tool` | A tool call. |
| `subagent` | A subagent that the agent started, or its report. |
| `plan` | A plan, in Markdown. |
| `todos` | The agent's task list, in Markdown. |
| `notice` | A short message from Chasm, for example that the context was compacted. |

The items of a subagent's own chat are not in the chat. Open requests are not items. They are in `chatState`.

### `chatOlder`

The answer to `loadOlder`.

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. |
| `items` | array | Items from before the oldest item that the phone has, oldest first. The array can be empty. |
| `older` | boolean | `true` when the chat has items before these. |

### `chatUpdate`

Items of the open chat are new, changed, or gone.

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. |
| `items` | array | Whole items. Each one replaces the item with the same `id`, or is new. The array can be empty. |
| `removed` | array, optional | The IDs of items that are gone. |

### `chatText`

More text for one item, while the agent writes.

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. |
| `item` | string | The item ID. |
| `offset` | integer | The length of the item's `text` before this text, in UTF-8 bytes. |
| `text` | string | The text to add. |

If `offset` does not match the text that the phone has, the phone sends `openChat` again. The server can join several pieces of text into one message, and sends at most 10 of these messages in one second.

### `itemDetail`

The answer to `openItem`.

| Field | Type | Meaning |
|---|---|---|
| `re` | integer | The `id` of the request. |
| `item` | string | The item ID. |
| `sections` | array | The content, in the order to show it. |
| `cut` | boolean, optional | `true` when a part is left out, because the content is larger than 256 KiB, or because Chasm itself cut a text of the input or the prompt of a subagent at 64 KiB. |

Each section object:

| Field | Type | Meaning |
|---|---|---|
| `title` | string, optional | For example `Command` or `Output`. |
| `format` | string | `markdown`, `code`, or `diff`. The app shows an unknown format as `code`. |
| `text` | string | The text. |
| `cut` | boolean, optional | `true` when `text` is only the start of a longer text. Only a section of a request has it. The owner can see the whole text only on the Mac. |

### `chatState`

What the open chat waits for. The server sends the full state each time a part of it changes.

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. |
| `turn` | string, optional | The ID of the running turn. Absent when no turn runs. |
| `turnSince` | integer, optional | The time when the running turn started. |
| `lastTurn` | string, optional | The ID of the newest turn, running or not. |
| `unread` | boolean, optional | `true` when the owner has not read the last reply. |
| `requests` | array | The open requests, oldest first. The array can be empty. |
| `queued` | array | The prompts that the agent has not taken yet, in the order in which they go out. The array can be empty. |
| `tasks` | array, optional | The background commands and the subagents that run now, in the order in which they started. Absent when there are none. |

Each task object:

| Field | Type | Meaning |
|---|---|---|
| `task` | string | The task ID, for [`stopTask`](#stoptask). |
| `kind` | string | `command`, `subagent`, or `other`. The app shows an unknown kind as `other`. |
| `title` | string | What the task does, on one line, at most 200 Unicode code points. |
| `since` | integer, optional | The time when the task started. |
| `canStop` | boolean, optional | `true` when `stopTask` works for this task. Antigravity cannot stop one task. |

Each request object:

| Field | Type | Meaning |
|---|---|---|
| `request` | string | The request ID. |
| `kind` | string | `approval`, `question`, or `unsupported`. The app shows an unknown kind as `unsupported`. The owner can only deny an `unsupported` request or interrupt the turn. |
| `title` | string | One line, for example `Run a command` or the name of the tool. |
| `sections` | array, optional | For an `approval`, what the tool call does, as in [`itemDetail`](#itemdetail). When the first section does not show each field that is set, a second section `Also set` has one line `name: value` for each other field. A long value ends with ` …`. All sections together have at most 32 KiB. |
| `always` | string, optional | For an `approval`, what the owner allows with `always`, for example `git push *`. It can have a second line with a warning. Absent when Chasm offers no such choice. |
| `takesReason` | boolean, optional | `true` when the agent gets the `reason` of `deny`. |
| `questions` | array, optional | For a `question`, the question objects. |

Each question object:

| Field | Type | Meaning |
|---|---|---|
| `question` | string | The question. |
| `header` | string, optional | A short title. |
| `options` | array | Objects with the string `label` and the optional string `description`. The array can be empty. |
| `multiple` | boolean, optional | `true` when the owner can choose more than one option. |
| `ownAnswer` | boolean, optional | `true` when the owner can answer in their own words. |

Each queued object:

| Field | Type | Meaning |
|---|---|---|
| `prompt` | string | The `action` of the `prompt` message that sent it. A prompt from the Mac has such an ID too. |
| `text` | string | The text of the prompt, only to show it. At most the first 4 KiB, and then ` …`. It can be empty when the prompt has `images`. |
| `images` | array, optional | The [image objects](#images) of the prompt. |
| `mode` | string | `steer` or `queue`. |
| `state` | string | `queued`; `sending`; `unsure` when Chasm cannot tell if the agent got the prompt; `failed` when the agent did not get it. |

### `settings`

The model, the effort, and the mode of the open chat's agent, and what the owner can choose. The server sends this message after `openChat` and again when a part of it changes.

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. |
| `model` | object | A setting object. Its values are the `model` of an entry in `models`, or the agent's own name for a model that is not in `models`. |
| `effort` | object | A setting object. |
| `mode` | object | A setting object. Its values are the `mode` of an entry in `modes`, or the agent's own name for another mode. |
| `models` | array | The [model objects](#models). The array can be empty, for example until the agent has listed its models. The owner can then not choose a model or an effort. |
| `modes` | array | One object for each mode. |

Each setting object:

| Field | Type | Meaning |
|---|---|---|
| `now` | string, optional | The value that the agent uses now, or starts with. Absent when Chasm does not know it. |
| `next` | string, optional | The value that the owner chose and that the agent does not use yet. Absent when there is none. |
| `when` | string, optional | When the agent takes `next`: `nextTurn`; `soon` when the agent changes to it now; `turnEnd` when the agent restarts after the running turn. Only with `next`. The app shows an unknown value as `nextTurn`. |

The efforts that the owner can choose are the `efforts` of the model in `next`, else in `now`, else of the model with `default`. If the model in `next` or `now` is not in `models`, the owner cannot choose an effort.

A `settings` message with a new choice can come before or after the `ok` of its action. The phone therefore shows the choice itself for a few seconds after the `ok`.

Each mode object:

| Field | Type | Meaning |
|---|---|---|
| `mode` | string | `default`: the agent asks before it runs commands and makes edits, as its own settings say. `acceptEdits`: it makes edits without asking. `plan`: it changes nothing until the owner approves its plan. `auto`: Claude reviews the tool calls and can ask the owner. `bypass`: it runs everything without asking. |
| `off` | string, optional | A short text that says why the owner cannot choose this mode now. |

### `models`

The answer to `loadModels`.

| Field | Type | Meaning |
|---|---|---|
| `re` | integer | The `id` of the request. |
| `models` | array | One object for each model, in the order of the agent. The array can be empty. |

Each model object:

| Field | Type | Meaning |
|---|---|---|
| `model` | string | The model, for `setModel` and `newAgent`. |
| `name` | string | The name to show, for example `Opus 5.6`. |
| `description` | string, optional | What the model is for, on one line. |
| `efforts` | array, optional | The efforts of the model, the lowest first, for example `low` and `high`. Absent when it has none. |
| `defaultEffort` | string, optional | The effort that the model uses when the owner chooses none. Absent when Chasm does not know it. |
| `default` | boolean, optional | `true` for the model that a new agent uses when the owner chooses none. |

### `commands`

The slash commands and skills of the open chat's agent. The server sends this message after `openChat` and again when the list changes.

| Field | Type | Meaning |
|---|---|---|
| `agent` | string | The agent ID. |
| `commands` | array | One object for each command. The array can be empty. |

Each command object:

| Field | Type | Meaning |
|---|---|---|
| `name` | string | The name after `/`, for example `frontend-pr` or `compact`. |
| `description` | string, optional | One line about its use. |
| `arguments` | string, optional | What its arguments are, for example `<file>`. |

### `preview`

The answer to `openPreview`.

| Field | Type | Meaning |
|---|---|---|
| `re` | integer | The `id` of the request. |
| `url` | string | The address of the page, for example `https://rekku.example.ts.net:5173/`. |
| `token` | string | The value of the cookie `rekku_preview`. Like the device token, it is secret. |

### `changes`

The answer to `loadChanges`.

| Field | Type | Meaning |
|---|---|---|
| `re` | integer | The `id` of the request. |
| `files` | array | One object for each changed file, sorted by `path`, at most 1000. The array can be empty. |
| `more` | integer, optional | The number of changed files that are not in `files`. Absent when it is 0. |
| `message` | string, optional | Why there is nothing to compare, for example because the agent does not work in a git repository. `files` is then empty. |
| `turns` | array, optional | The turns of the agent that `loadChanges` can show, the latest first, at most 50. Absent when there are none. |

Each file object:

| Field | Type | Meaning |
|---|---|---|
| `path` | string | The path in the worktree. For a deleted file, the path that it had. |
| `oldPath` | string, optional | The path before a rename or a copy. |
| `change` | string | `added`, `modified`, `deleted`, `renamed`, `copied`, or `type` when the kind of the file changed, for example from a file to a link. The app shows an unknown value as `modified`. |
| `added` | integer, optional | The number of added lines. Absent when it is 0, and for a binary file. |
| `deleted` | integer, optional | The number of deleted lines. Absent when it is 0, and for a binary file. |
| `binary` | boolean, optional | `true` for a binary file. |

Each turn object:

| Field | Type | Meaning |
|---|---|---|
| `turn` | string | The turn, for `loadChanges` and `loadDiff`. It is not a turn ID of [`chatState`](#chatstate). |
| `title` | string | The start of the prompt, at most 200 Unicode code points. |
| `at` | integer | The time of the prompt. |

### `diff`

The answer to `loadDiff`.

| Field | Type | Meaning |
|---|---|---|
| `re` | integer | The `id` of the request. |
| `state` | string | `text` when `text` has the diff; `binary`; `tooLarge` when the diff is too large for Chasm; `unchanged` when the content is the same, for example after a rename. The app shows an unknown state as `tooLarge`. |
| `text` | string, optional | The diff: for each changed part, a line `@@ -1,2 +1,3 @@` and then its lines, each with `+`, `-`, or a space before it. At most 256 KiB. |
| `cut` | boolean, optional | `true` when `text` is only the start of the diff. |

### `usage`

How much of the owner's plans is used, as Chasm's status bar shows it. The numbers come from the agents, so they change only while an agent works. The message has no account names and no email addresses.

| Field | Type | Meaning |
|---|---|---|
| `plans` | array | One object for each kind of agent that reported its usage. The array can be empty. |

Each plan object:

| Field | Type | Meaning |
|---|---|---|
| `kind` | string | `claude` or `agy`, as in an agent object. |
| `at` | integer | The time of the report. |
| `windows` | array | One object for each limit of the plan. The server leaves out a limit that ended before it sent the message. |

Each window object:

| Field | Type | Meaning |
|---|---|---|
| `span` | string | How long the limit lasts: `fiveHours` or `sevenDays`. The app leaves out a window with an unknown value. |
| `used` | integer | The used part in percent. It can be more than 100. |
| `ends` | integer | The time when the limit starts again from 0. When the agent did not report it, it is `at` plus the length of the span. The app hides the window after this time. |
| `group` | string, optional | The models that the limit is for, for example `Gemini Models`. Absent when it is for all models. |

### `awake`

The keep-awake state of the Mac.

| Field | Type | Meaning |
|---|---|---|
| `active` | boolean | `true` while the server is keeping the Mac awake, because a manual timer runs. Agents that work do not keep the Mac awake. |
| `activeAgents` | integer | The number of agents that are `working` or `waiting`. |
| `manualUntil` | integer, optional | Unix time in seconds when the manual keep-awake timer expires. Absent when no manual timer is active. |

### `ok`

The request worked.

| Field | Type | Meaning |
|---|---|---|
| `re` | integer | The `id` of the request. |

### `error`

A request failed, or the connection has a problem.

| Field | Type | Meaning |
|---|---|---|
| `re` | integer, optional | The `id` of the request. Absent when the error does not belong to one request. |
| `code` | string | The error code, from the tables below. The app shows an unknown code with its message. |
| `message` | string | A sentence for the owner, in English. |

| Code | Meaning |
|---|---|
| `protocol_version` | The server does not support the protocol version of the phone. |
| `bad_message` | The server could not decode a message, or a field has a value that is not allowed. |
| `pair_code_invalid` | The pairing code is wrong, used, or too old. |
| `unknown_agent` | The agent does not exist, or the owner archived it. |
| `unknown_project` | The project does not exist. |
| `unknown_item` | The item does not exist. |
| `unknown_image` | Chasm's store does not have the image. Only `GET /v1/images/<image>` answers with it. |
| `unknown_preview` | The agent has no dev server on this port, or the server cannot show this port, which is the case for `443`. |
| `no_open_chat` | The message needs an open chat, and the connection has none. |
| `server_error` | The server itself failed, for example because it could not save a file. |

An action can also fail with these codes:

| Code | Meaning |
|---|---|
| `chasm_unavailable` | The server has no connection to Chasm, or Chasm does not take actions now. The phone can send the same `action` again. |
| `outdated` | The request, the turn, or the queued prompt is not open any more, for example because the owner answered on the Mac. The phone drops the action. |
| `rejected` | Chasm refused the action for another reason, which `message` gives. The owner can try again, with a new `action`. |
