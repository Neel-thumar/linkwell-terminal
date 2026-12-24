# LinkWell terminal: how phone, hub and computer talk (v1)
> Context note. Follows the Context Notes Protocol: read `AGENTS.md` in the project root before editing this file or the code it describes.

b64 = base64url without padding. All hub paths under `/api/v1`.

## Pairing
1. Computer: `POST /terminal/links` (no auth) -> 201 `{"id","secret","expiresInSeconds":600}`.
2. Computer shows a QR: `https://<hub>/terminal/pair#v=1&l=<id>&s=<b64 32 random bytes>&h=<b64 SHA-256 of the SSH host key blob>&n=<computer name, url-encoded>` plus `&d=<device id>` when it already has a hub device (another phone is added). `s` and `h` never go to the hub.
3. Phone (signed in): without `d`, makes a hub device named `n` and a pairing code with scopes `["terminal:host"]` (existing API). Then `PUT /terminal/links/<id>` (its device token) `{"payload":"<b64>"}` -> 204, once only.
   payload = iv(12) + AES-256-GCM(key = s, no AAD) of JSON `{"code":"<pairing code, absent with d>","device":"<id of the hub device just made, absent with d>","key":"<ecdsa-sha2-nistp256 AAAA...>","phone":"<name>"}`.
4. Computer: `GET /terminal/links/<id>?wait=25` (`Authorization: Bearer <secret>`) -> 200 `{"status":"waiting"}` or `{"status":"ready","payload"}`; 404 = expired. Decrypts, keeps `device` (for `d` later), redeems `code` with the existing `POST /pair` (gets device id and token), stores the phone key.
5. Wake line of this phone, both sides compute it: topic = `lw-` + hex(HMAC-SHA256(s, "linkwell-wake-topic"))[0..40), key = HMAC-SHA256(s, "linkwell-wake-key"), service `https://ntfy.sh`.

## Connecting
- Wake: POST to `<service>/<topic>`: `<ms>.<b64 HMAC-SHA256(key, "linkwell-wake-1:<ms>")>`.
- Computer: WS `GET /terminal/host` (device token with `terminal:host`). Hub sends text `{"type":"open","id":"<stream id>"}` per phone.
- Phone: WS `GET /terminal/connect/<computer device id>` (its device token, same account). Hub waits up to 60 s for the computer, else closes 4404.
- Computer: WS `GET /terminal/stream/<stream id>` within 15 s. Hub passes binary frames both ways, unchanged.
- Inside: SSH. Host key pinned to `h`. User key = the paired key. Env `LINKWELL_SESSION=<id>`, pty, shell. Exec words: `terminals`, `kill <id>`, `rename <id> <name>`.

## Limits and life of the token (as the hub has them, 2026-12-25)
- The computer's token lives 90 days; the computer renews it every 7 with `POST /devices/me/token/refresh` (201 `{"token"}`; the old one works 10 more minutes). 401 means removed: pair again.
- The phone's token needs `channel:publish`. Frames up to 128 KB. 4 phones' lines per account, a monthly byte limit.
- Close codes: 4401 access lost, 4404 computer not reachable, 4409 host line replaced, 4429 too many lines or monthly data used up.
