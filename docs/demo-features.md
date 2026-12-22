# First demo: features

This is the original plan. For what is built now, see [FEATURES.md](../FEATURES.md).

## Roles

- **Engineer:** connects to devices they have been granted. Built.
- **Operator:** sees who is connected now and can end sessions. Built.
- **Approver:** accepts or denies requests. Comes with the approval step.

## Included

1. **Device list:** import devices from a CSV file, with vendor, site, region and owner.
2. **Sign-in:** people use their company account (OIDC).
3. **Access request:** choose a device, a role (read-only or read-write), a duration and a reason.
4. **Approval:** an approver accepts or denies. Nobody can approve their own request.
5. **SSH through the gateway:** connect with a normal SSH client, without seeing the device password.
6. **Session recording:** every session is recorded and tied to a named person.
7. **Automatic expiry:** access ends on time and any live session is closed. It can also be revoked early.
8. **Audit log:** who requested, approved and connected, and when.
9. **Vendors:** Cisco IOS/IOS-XE and Juniper Junos.
10. **Simple install:** Docker Compose.

## Left for later

- Password rotation
- Device discovery and NetBox sync
- Approvals in Slack or Teams
- TACACS+ and per-command control
- High availability and multiple regions
- ServiceNow and NETCONF
- Command API (details below)
- Live sessions dashboard (partly built, details below)

### Command API

Developers and scripts call an API with a device and a command, and get the output back. No SSH connection, website or device password on their side. It runs on the same gateway as the SSH sessions, which stay for interactive work such as live troubleshooting.

- Run a command on one device, later on a group of devices
- Return plain text output, later structured data (such as JSON) for common commands
- Same access rules as SSH: a valid, unexpired grant is required
- Safeguards: short-lived tokens, allowed commands per role, rate limits, and every call in the audit log

#### Service accounts for automated jobs

People sign in as themselves; automated jobs use service accounts.

- Each job has its own service account, with a named person as its owner
- It is approved once, for specific devices and commands, with an expiry date. Runs before that date need no further approval
- After the expiry date it stops working until someone approves it again
- If the owner leaves or loses access, the service account is disabled
- The audit log shows whether a person or a service account ran each command

### Live sessions dashboard

Operators see who is connected to which devices right now. This is most useful during an outage or a security incident.

- List of live sessions: person, device, site, how long connected and time left. **Built**
- Totals: sessions, people and devices in use. **Built.** By region or vendor: later
- Button to end a session immediately. **Built.** The engineer can connect again while their access lasts; blocking that needs early revoking
- History of disconnected sessions: when each ended, how long it lasted and why. Kept across restarts. **Built** (latest 200). Search, filters and opening the recording: later
- Watch a session live, for example during a risky change
- Only operators can see the dashboard and end sessions, and the log names the operator who ended one. **Built.** Watching will be limited and logged too
