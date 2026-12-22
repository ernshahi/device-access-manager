# Tech stack

Status: Go and its SSH library are in use. So are React, TypeScript, Vite and Mantine for the web app. The rest is proposed and should be rechecked when it is first needed.

## First demo

| Area | Choice | Why |
|---|---|---|
| Backend and gateway language | Go | Handles many connections well, ships as a single binary |
| SSH | `golang.org/x/crypto/ssh` | Can act as both SSH server (engineer side) and client (device side) |
| API | REST with an OpenAPI description | Easy to call from any language; clients can be generated |
| Gateway to control plane | gRPC with mutual TLS | Typed, streaming (for instant revocation), both sides prove who they are |
| Database | PostgreSQL, with `pgx` and `sqlc` | Reliable; plain SQL checked at build time |
| Database migrations | `goose` | Simple, SQL files |
| Background jobs | River (runs on PostgreSQL) | No extra queue server to install |
| Sign-in | OIDC with `go-oidc` | Works with most company identity providers |
| Local test sign-in | Dex | Small OIDC provider for the demo |
| Credential encryption | Envelope encryption, AES-256-GCM | Master key stays outside the database |
| Session recording | asciicast format, on local disk | Small text files that can be replayed in a browser |
| Web UI | React, TypeScript, Vite | Large contributor pool |
| Web UI components | Mantine, Tabler icons | Ready-made tables, forms, dialogs and dark mode |
| Web UI delivery | Built files embedded in the Go program | One program to install, no Node server |
| Recording playback | asciinema-player | Plays the recordings in the web UI |
| CLI | Go with Cobra | Shares code with the backend |
| Install | Docker Compose | One command to try it |

## Development and testing

| Area | Choice | Why |
|---|---|---|
| Unit and integration tests | Go `testing`, Testcontainers | Tests run against a real PostgreSQL |
| Web UI component tests | Vitest, Testing Library | Quick tests of each screen |
| Web UI browser tests | Playwright (later) | Tests the request and approval flow in a browser |
| Fake devices | Small SSH server written in Go | Imitates Cisco and Juniper prompts, so anyone can run the tests |
| Network lab | containerlab | Runs virtual network devices. Cisco and Juniper images must be obtained from the vendors |
| CI | GitHub Actions | Common for open-source projects |
| Security checks | `govulncheck`, `gosec`, Dependabot | Finds known problems in code and dependencies |

## Later

| Area | Choice | For |
|---|---|---|
| Recording storage | Any S3-compatible object storage | More than one gateway |
| External vault | OpenBao or HashiCorp Vault | Companies that already run a vault. OpenBao is open source; Vault uses the Business Source License |
| Master key | Cloud KMS or HSM (PKCS#11) | Production security |
| Deployment | Kubernetes with Helm | High availability and multiple regions |
| Monitoring | OpenTelemetry, Prometheus | Running at scale |
| Inventory sync | NetBox API | Replacing the spreadsheet |
| Structured command output | TextFSM with ntc-templates | JSON results in the command API |
| TACACS+ | To be decided: build in Go or integrate an existing server | Logins and command control on the device |

## Main alternative considered

**Python for the gateway.** It has the best network automation libraries (Netmiko, NAPALM, Nornir) and is familiar to network engineers. Go is preferred for the gateway because it holds many long-lived connections and is easier to ship. Python can still be used for a client library that calls the command API.
