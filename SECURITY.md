# Security

A phone that is paired with Rekku can prompt the coding agents on your Mac and approve their commands. Treat a paired phone as you treat a login to the Mac.

## Report a vulnerability

Do not open a public issue. On the [Security tab](https://github.com/ChristianVilen/rekku/security) of this repository, click **Report a vulnerability**. Only the maintainer sees the report.

Say which commit you used, what an attacker needs, and the steps to repeat the problem. Remove tokens, pairing codes, and chat text from logs before you attach them.

One person maintains Rekku in their free time, so there is no promised response time. Fixes go to the `main` branch only.

## How Rekku limits access

- The server listens on your tailnet, not on the public internet.
- Each request must come from the Tailscale login of the owner.
- Each request must also carry a valid device token. There are two exceptions. A pairing request carries a pairing code. The preview of a dev server uses a cookie, which works for one device and one port.
- A pairing code works one time and expires after 5 minutes.
- The app asks before it pairs with a link from another app or a web page. Check the host name before you tap **Pair**.
- When you remove a device, the server closes its open connections.

If you lose a paired phone, click the Rekku icon in the menu bar of the Mac, and remove the phone under **Paired Devices**. Then remove the phone's Rekku node in the Tailscale admin console.

[The design document](docs/DESIGN.md#connection-and-trust) explains these rules.
