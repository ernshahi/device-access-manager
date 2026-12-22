# People, teams and devices

People, teams, devices and device passwords are kept in PostgreSQL. Administrators manage them in the web app.

## Start for the first time

1. Make an encryption key for the device passwords:

   ```bash
   go run ./cmd/gateway -new-key encryption_key
   ```

2. Name it in the configuration file: `"encryption_key": { "file": "encryption_key" }`. It can also be in HashiCorp Vault or OpenBao ([how](encryption-key.md)).
3. List `users`, `teams` and `devices` in the file. Give at least one person the role `admin`. Each device names a `password_file`, which only you can read (`chmod 600`).
4. Start the gateway. It copies them into the database, because the database has none yet.
5. Delete the password files, and take `users`, `teams` and `devices` out of the configuration file. The gateway does not need them any more.

If nobody is an administrator, give someone the role from the command line:

```bash
go run ./cmd/gateway -config gateway.json -make-admin NAME
```

## The database

The address of the database, with its password, belongs in a file called `.env` next to the configuration file:

```bash
cp .env.example .env
```

Set `DATABASE_URL` in it, and run `chmod 600 .env`. The gateway refuses a file that other accounts can read. A value in the environment goes before the one in `.env`, and both go before `database_url` in the configuration file. `.gitignore` keeps `.env` out of Git. Keep the encryption key somewhere else, so that one lost file does not give away both.

If PostgreSQL runs on another computer, the address must contain `sslmode=verify-full`. Otherwise the gateway does not start, because password hashes would cross the network unprotected. Only one gateway can use a database at a time.

The demo runs a small PostgreSQL of its own, with its data in `demo-data/database`. To use another server, set `DEMO_DATABASE_URL` in `.env` to the address of an empty database. It is separate from `DATABASE_URL`, so that the demo never puts its imitation devices into a real installation.

## People and teams

Administrators have four pages: **People**, **Teams**, **Manage devices** and **Changes**. Changes take effect at once.

- A new person gets a first password, which is shown once and works for 3 days. When they sign in with it, they must choose their own. People with a company account do not need one.
- People are turned off, never deleted, so the history still makes sense. They are signed out, their sessions are closed, and their access and waiting requests are removed. If they are turned on again, they have their roles, teams and password, but no access.
- Engineers with access can press **Connect** on **My access** and work in the browser. This needs no SSH key. If they sign out, their password is reset or their sign-in runs out after 8 hours, the session is closed.
- Engineers can add, replace or remove their own SSH key: **My SSH key** in the account menu, which also shows the two commands to make a key and copy it. They type their password again, because a key keeps working after they sign out. Administrators can still set it on **People**.
- If someone's SSH key is replaced, sessions with the old key are closed. If their company account is replaced, they are signed out of the web app.
- If two administrators change the same person or team, the second one is told to look again, so that nobody's change is undone by accident.
- Administrators cannot change their own roles, teams or company account, or turn themselves off. Another administrator has to.
- **Changes** shows who did what, with the value before and after. The database refuses to edit or delete entries, but someone who owns the database could get around that.

## Team admins

An administrator can make a member of a team its admin: **Teams**, **Members**, **Make team admin**. Team admins see only **Teams** and **Manage devices**, next to the pages of their other roles.

| | Team admin | Administrator |
|---|---|---|
| Add, change, import and turn off devices | Their team's | All |
| Move a device to another team | No | Yes |
| Put people in a team, or take them out | Their team | All |
| Do that in a team that covers all devices | No | Yes |
| Choose team admins | No | Yes |
| Add people, and set roles, passwords and company accounts | No | Yes |

- Being a team admin does not let someone decide on requests. Give them the role `approver` too if they should. Nobody can decide on their own request.
- In an imported file, new devices without an owner get the team of the team admin, if they manage only one.
- In the configuration file, `admins` lists them next to a team's `members`.

## Devices

On **Manage devices**, administrators add and change devices one at a time, or import many from a CSV file.

- The gateway needs each device's host key, to be sure that it talks to the right one. `ssh-keyscan -t ed25519 192.0.2.1` prints it; older devices may need `-t rsa`. Compare it with what the device itself shows, because the network could answer in its place.
- Changing the address, account or host key needs the device password again. Otherwise an administrator could have the kept password sent to a computer of their own.
- Administrators cannot give an existing device to a team they are in. Another administrator has to.
- Devices are turned off, never deleted. Their sessions are closed, and access and waiting requests are removed.

### CSV file

The first line names the columns, in any order:

```
name,address,username,password,host_key,vendor,site,owner
router1,192.0.2.1,gateway,the-password,ssh-ed25519 AAAA...,Cisco,north,North network
```

- New devices need the first five columns. `owner` is the name of a team.
- For devices that are already there, a column that is left out stays as it is. A file with only `name` and `owner` changes the owners. An empty password keeps the current one, but any other empty value empties the field.
- Devices that are not in the file stay as they are.
- The page checks the file and shows what would change before anything happens. If one line is wrong, nothing is imported.
- A file can have 20,000 devices and about 9 MB. Save it as UTF-8. Delete it afterwards, because the passwords in it are readable.
- **Changes** shows an import as one entry. Search for a device to see what an import did to it.

### From the configuration file

This replaces the whole list, and works without the web app.

1. Edit `devices` in the configuration file. Leave out `password_file` for devices that keep their password.
2. Import them:

   ```bash
   go run ./cmd/gateway -config gateway.json -import
   ```

The gateway notices within about a second and does not need a restart. **A device missing from the list is turned off**, so always import the full list. If something in the file is wrong, nothing changes.

A file without `users` leaves people and teams as they are, and one without `devices` leaves the devices. If someone has changed them in the web app since the last import from the file, the import is refused, because it would undo that. `-force` does it anyway.

## Device passwords

- They are encrypted with AES-256-GCM. The key is in a file or a vault, so a copy of the database does not give the passwords away.
- Each one is tied to the device's name, address, account and host key. If someone changes these in the database, the gateway does not log in.
- Anyone who has both the key and the database can read them. Keep a copy of the key, but not together with the database backups.
- Without the key, the passwords are lost and must be entered or imported again.
- There is no command to replace the key yet.
