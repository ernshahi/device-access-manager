# Architecture (draft 1)

Status: proposal for discussion. Only a first SSH gateway prototype is built.

## Problem

Telecom operators run thousands of radios, switches and routers from many vendors. Access to them is often handled with shared passwords, spreadsheets and email, and is rarely taken away afterwards.

This tool lets a person request access to a device, have it approved, connect without ever seeing a password, and lose the access automatically when the time is up.

## Goals

- Time-limited access: request, approve, connect, expire.
- Engineers never see or handle device passwords.
- Every session is tied to a named person and recorded.
- Works with network equipment, including devices that only accept passwords.
- Grows from about 1,000 devices to 100,000 without a redesign.

## Not in the first version

- Monitoring, alarms or performance data.
- Being a full configuration management system.
- Replacing the company's identity provider.

## Overview

```mermaid
flowchart LR
    E[Engineer] -->|request access| CP[Control plane<br/>API, web UI, CLI]
    A[Approver] -->|approve or deny| CP
    IDP[Company login<br/>OIDC] --> CP
    CP --> DB[(PostgreSQL)]
    CP --> V[Credential store]
    E -->|SSH| GW[Access gateway<br/>one or more per region]
    GW <-->|check grant, get credential, revoke| CP
    GW -->|SSH| D[Network devices]
    GW --> R[(Session recordings)]
    W[Workers<br/>discovery, rotation] --> D
    W <--> CP
    D <-->|TACACS+| T[TACACS+ service]
    T <--> CP
```

## Components

| Component | Job | Phase |
|---|---|---|
| Control plane | API, requests, approvals, policy, audit log | 1 |
| Access gateway | SSH proxy: checks the grant, logs in to the device, records, disconnects on expiry | 1 |
| Credential store | Encrypted device credentials behind an interface, so an external vault can be used | 1 |
| Inventory | Devices, with site, region, vendor, role and owner | 1 (import), 2 (sync) |
| Workers | Password rotation, device discovery | 2 |
| TACACS+ service | Lets devices check logins and commands against live grants | 3 |

The control plane decides and the gateway enforces. Gateways sit close to the devices, so a region can have its own and the control plane never needs a direct route to every device.

## How a session works

1. The engineer signs in with their company account and requests a device (or a group), a role, a duration and a reason or ticket number.
2. Policy decides whether to approve automatically, ask an approver or deny. Nobody can approve their own request.
3. Approval creates a **grant**: person, devices, role, start and end time.
4. The engineer connects with a normal SSH client through the gateway.
5. The gateway checks the grant, fetches the credential and logs in to the device. The credential is never sent to the engineer.
6. The session is recorded.
7. When the grant ends or is revoked, the gateway closes the live session, not only future logins.

## Key design choices

### Two ways to log in to a device

**Managed local account (phase 1).** The gateway uses a stored password or key. This works on almost anything, but the device's own log shows a shared account. Our audit log supplies the real person.

**TACACS+ (phase 3).** The device asks our TACACS+ service whether to allow the login. The gateway presents a one-time credential tied to the grant, so there is no standing password for that session and the device's log can show the real person.

### Command-level control

Filtering what someone types in the SSH stream is not a safe boundary: tab completion, abbreviations, pasted text and nested shells all get around it. Real enforcement belongs on the device:

- Phase 1: read-only and read-write roles map to different device accounts with different privileges.
- Phase 3: TACACS+ authorization. Behaviour differs by vendor. Cisco IOS can ask about each command, while Junos receives its allow and deny rules at login.

Gateway filtering may be added as a warning or guard rail, never described as a security control.

### Password rotation without lockouts

A failed rotation can lock everyone out of a remote site. Rotation therefore:

1. Saves the new password as *pending* before touching the device.
2. Changes it on the device while keeping the current session open.
3. Verifies it with a second, new login.
4. Only then marks it *current*, and keeps the old one until that point.

Changes roll out in small batches and stop automatically when failures pass a limit.

### Vendor drivers

Each vendor driver covers a small interface: log in, detect prompt, change password, verify, read basic facts. Drivers are separate from the core so the community can add equipment easily. First targets: Cisco IOS/IOS-XE and Juniper Junos.

### Emergency access

If this system is down, engineers must still be able to fix the network. Each device keeps one emergency account whose password is stored offline under two-person control. Any use raises an alert where the device's logs allow it, and is followed by rotation.

## Main data

| Record | Holds |
|---|---|
| User, Group | Synced from the identity provider |
| Device | Address, vendor, model, site, region, owner, labels |
| Credential | Device, account, encrypted secret, state (pending, current, retired) |
| Policy | Who may request which devices, in which role, for how long, and who approves |
| Request | Person, target, role, reason, ticket, decision |
| Grant | Person, target, role, start, end, revoked time |
| Session | Grant, gateway, start, end, recording location |
| Audit event | Append-only record of every action |

Policies select devices by label (such as `region=north, role=radio`), not by name. Per-device rules would be unmanageable at 100,000 devices.

## Security

This system holds the keys to the network, so it is a prime target.

- Secrets use envelope encryption, with the master key in a KMS, HSM or external vault.
- Gateways authenticate with mutual TLS and can fetch only the credential for an active grant.
- Device host keys are pinned, and a changed key blocks the connection until reviewed.
- Audit events are hash-chained and can be exported to a SIEM, so tampering is detectable.
- Recordings can contain secrets, so they are encrypted and viewing them is itself audited.
- If the control plane is unreachable, gateways refuse new sessions. Existing ones continue only until their known end time.

## Scale

Device count mostly affects inventory and rotation. Live sessions affect the gateways.

- Control plane is stateless behind a load balancer, with PostgreSQL replicated.
- Gateways scale out per region.
- Rotation work is a queue. Rotating 100,000 devices every 30 days is about 140 an hour, which is modest if spread evenly.
- Recordings go to S3-compatible object storage.

## Proposed technology

| Area | Choice | Why |
|---|---|---|
| Backend and gateway | Go | Good SSH library, handles many connections, ships as a single binary |
| Database | PostgreSQL | Reliable and familiar; can also hold the job queue at first |
| Web UI | React and TypeScript | Large contributor pool |
| Login | OIDC | Works with most company identity providers |
| Install | Docker Compose, later Helm | One command to try it |

## Phases

1. **Demo:** import devices from CSV, request, approve, SSH through the gateway, record, expire. Cisco and Juniper.
2. **Replace the spreadsheet:** discovery, sync from NetBox, password rotation, chat approvals.
3. **Telecom grade:** TACACS+ service, high availability, multiple regions, ServiceNow, NETCONF.

## Open questions

1. (Decided) Phase 1 leaves out password rotation. See [demo features](demo-features.md).
2. Do the first target devices already use TACACS+? If so, how do we coexist with that server?
3. Which radio vendors matter first, and are they reached by SSH directly or through the vendor's management system?
4. Which licence: Apache 2.0 (easiest adoption) or AGPL (discourages closed hosted copies)?
5. What is the project called? `device-access-manager` is a placeholder.
