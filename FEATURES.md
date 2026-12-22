# Features

What is built, what is partly built and what is planned. This list is the current one: update it whenever a feature is added or changed.

Last updated: 2026-12-22. Everything built so far has been tried only on one computer, with imitation routers and an imitation company login.

## Built

### Access requests

- Engineers ask for a device, for up to 8 hours, with a reason. They can cancel while it waits.
- Approvers approve, or deny with a note. A request that nobody answers lapses after 24 hours.
- Nobody can decide on their own request.
- Access ends by itself, and can be removed early. Either way, a live session is closed.

### Device ownership

- Each device belongs to a team, and only that team's approvers decide on access to it.
- A backup team can cover every device, for when the owners are away. The page tells its approvers, and the log records it.
- Engineers see which team decides on their request.

### Connecting to devices

- Engineers connect in the browser, with a terminal on the page. They need no SSH key or program for it. The session ends when they close it, sign out or lose access.
- Or they connect with a normal SSH client and their own key. They never see the device password.
- Engineers add, replace or remove their own SSH key on the web page, after typing their password again. The window shows two commands, one to make a key and one to copy it, for Mac, Windows and Linux. Without a password, they must have signed in less than 10 minutes ago. It is recorded, and sessions with the old key are closed.
- Without current access, a recording or the database, there is no session.
- A device whose identity (host key) has changed is refused.
- Ways around the recording, such as port forwarding, direct commands and sessions without a terminal, are refused.

### Recording and playback

- Every session is recorded, under the person's name.
- Operators play finished sessions in the browser, with pause, seek and full screen. The log records who watched.
- A command-line program replays recordings too.

### Seeing what is going on

- **Connected:** who is on which device, for how long and with how much time left, with totals. Operators can end one session, and remove the access with it.
- **Devices:** search by name, site, vendor or owner, and see how many people have access or are connected.
- **Device pop-up:** details, owner, approvers, who has access, access history, live and latest sessions.
- **Person pop-up:** roles, access, access history, live and latest sessions.
- **Access history, per device and per person:** who gave access, to whom, when, for how long and how many times.
- **Past sessions:** the latest 200, with when, how long and why each one ended.

### Signing in and roles

- Roles: engineer, approver, operator and admin. A person can have several, and sees only the pages for their roles.
- Company sign-in through OpenID Connect ([setup](docs/company-sign-in.md)).
- Password sign-in, with a pause after repeated wrong passwords. Passwords are stored only as bcrypt hashes.
- Anyone with a password can change it. A first password works for 3 days, and only to choose an own one.
- People stay signed in to the web app when the gateway restarts, for up to 8 hours in all.
- User menu with name, roles, light or dark theme, password change and sign-out.

### Managing people and teams

- **People:** administrators add people, set their roles, teams, SSH key and company account, give them a new password, and turn them off or on.
- **Turning someone off** signs them out, closes their sessions, and removes their access and waiting requests. The history is kept.
- **Replacing a lost SSH key** closes the sessions that used it.
- **Teams:** add, rename and remove teams, and choose which cover all devices.
- **Team admins:** each team can have its own. They add, change, import and turn off their team's devices, and choose who is in the team. They cannot touch other teams, people's roles or passwords, choose team admins, or change who is in a team that covers all devices.
- **Changes:** who changed what and when, with the value before and after, and a search by name. Entries cannot be edited or deleted through the app.
- Administrators cannot change their own roles or teams, or turn themselves off. Another administrator has to.

### Managing devices

- **Manage devices:** administrators add, change, find, and turn devices off or on. Changes take effect at once.
- **CSV import:** up to 20,000 devices per file. The file is checked first, with the problems listed by line, and then all of it is imported or nothing.
- Passwords can be set but never seen. Changing a device's address, account or host key needs the password again, so that nobody can have it sent to another computer.
- Administrators cannot give an existing device to their own team. Another administrator has to.
- **Turning a device off** closes its sessions and removes the access and waiting requests. The history is kept.

### Running it

- People, teams, devices, requests, access and sessions are kept in PostgreSQL and survive a restart.
- The database address and its password come from the environment or a `.env` file, which stays out of Git ([how](docs/people-and-devices.md#the-database)).
- People, teams and devices can be imported from the configuration file, without a restart ([how](docs/people-and-devices.md)).
- Device passwords are encrypted in the database. The key is in a separate file, or in HashiCorp Vault or OpenBao ([how](docs/encryption-key.md)).
- A demo runs everything on one computer with one command, and keeps its people and passwords between runs.

## Partly built

| Feature | Works | Missing |
|---|---|---|
| Company sign-in | Tested with an imitation company | A real provider; roles from company groups |
| Audit log | Requests, decisions, removals, sessions and changes of people, teams and devices are in the database; sign-ins and watched recordings are in the program's log | One page to search it all; protection against tampering |
| Device passwords | Encrypted in the database | Replacing the encryption key |
| Key in a vault | Tested with an imitation Vault | A try with a real Vault and OpenBao; keeping the gateway key and company secret there too |
| Vendors | Imitation Cisco router | Real Cisco and Juniper devices |

## Next, for the first demo

- Read-only or read-write access
- HTTPS, so that other computers can use the web app
- Simple install with Docker Compose

## Before release

- Two-factor sign-in for people who use a password here. It matters more now that the web sign-in is enough to connect to a device (company accounts have their company's own)

## Later

- Command API for scripts, with service accounts ([details](docs/demo-features.md#command-api))
- Watching a session live
- Searching and filtering past sessions
- Totals by region or vendor
- Password rotation
- Device discovery and NetBox sync
- Approvals in Slack or Teams
- TACACS+ and control of single commands
- More than one gateway, high availability and multiple regions
- ServiceNow and NETCONF
