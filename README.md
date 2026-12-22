# Device Access Manager (working name)

An open-source tool for giving the right person access to the right network device for a limited time, built for telecom equipment from many vendors.

- Request access to a device and have it approved
- Connect over SSH without seeing the password
- Access ends automatically
- Every session is recorded

**Status:** early prototype. The SSH gateway works against an imitation router on one computer. Requests, approvals, the website and real devices come later. Do not use it on a real network yet.

## Try it

You need Go. The built web app is included, so Node is only needed to change it. Start the gateway and two imitation routers:

```bash
go run ./cmd/demo
```

It prints `ssh` commands to run in other terminals. Try `show version`, then `exit`. Access lasts 5 minutes; use `-access 30s` to see it run out.

To see who is connected now, open http://127.0.0.1:8222 and sign in as `olivia`. The password is new each time and is in `demo-data/olivia_password`.

Replay a recorded session:

```bash
go run ./cmd/replay demo-data/recordings/FILE.cast
```

Run the tests:

```bash
go test -race ./...
```

## Change the web app

You need Node 22.12 or newer. With the demo running, start a version that reloads as you edit:

```bash
cd web && npm install && npm run dev
```

Run its tests with `npm test`. When done, run `npm run build`: it puts the finished files in `internal/dashboard/dist`, which Go builds into the program. Keep that folder in version control.

## Roles

| Role | Can do |
|---|---|
| `engineer` | Connect over SSH to devices they have been granted |
| `operator` | Sign in to the dashboard, see who is connected now, end sessions and see past sessions |

A person can have both. To set a dashboard password in your own configuration, run `go run ./cmd/gateway -hash-password` and put the result in `password_hash`.

## Code

| Folder | What it does |
|---|---|
| `internal/gateway` | Checks access, logs in to the device, relays, ends the session on expiry |
| `internal/dashboard` | Serves the web app and its data, and checks sign-in |
| `web` | The web app: React, TypeScript and Mantine |
| `internal/recording` | Writes and replays recordings (asciicast format) |
| `internal/fakedevice` | Imitation Cisco-style router for tests and the demo |
| `cmd/demo`, `cmd/gateway`, `cmd/replay` | The programs you run |

## Current limits

- Access is read from a file at startup, so it cannot be revoked early yet. An operator can end a session, but the engineer can connect again until their access runs out.
- Dashboard passwords are a stopgap until company sign-in (OIDC). There is no HTTPS yet, so the dashboard only works on the same computer.
- Device passwords are kept in plain files that only your account can read. Encryption comes later.
- Session history is kept in a file (`history.jsonl`) that only grows. The page shows the latest 200 sessions. It moves to the database later.
- Only what the device shows is recorded, not hidden typing such as passwords.
- Not tested with real Cisco or Juniper equipment. Older devices may need older SSH algorithms.

## Documents

- [Architecture](docs/architecture.md)
- [First demo features](docs/demo-features.md)
- [Tech stack](tech-stack/README.md)
