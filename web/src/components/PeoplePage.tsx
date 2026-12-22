import { ActionIcon, Alert, Badge, Button, Checkbox, Code, CopyButton, Group, Loader, Menu, Modal, MultiSelect, Paper, Stack, Table, Text, Textarea, TextInput } from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { IconAlertTriangle, IconDots, IconKey, IconSearch, IconUserOff, IconUserPlus } from "@tabler/icons-react";
import { useCallback, useState, type FormEvent } from "react";
import { addPerson, changePerson, findPeople, getTeams, resetPassword, turnOff, turnOn, type Me, type Person, type Role } from "../api";
import { when } from "../format";
import { useAction, usePoll } from "../hooks";
import { Confirm } from "./Confirm";
import { Empty } from "./Empty";
import { PageTitle } from "./PageTitle";

const roles: { value: Role; label: string; what: string }[] = [
  { value: "engineer", label: "Engineer", what: "asks for access and connects to devices" },
  { value: "approver", label: "Approver", what: "decides on requests for their teams' devices" },
  { value: "operator", label: "Operator", what: "sees who is connected, ends sessions and plays recordings" },
  { value: "admin", label: "Admin", what: "manages people, teams and devices" },
];

/** For administrators: everyone who may use the system. */
export function PeoplePage({ me }: { me: Me }) {
  const [text, setText] = useState("");
  const [find] = useDebouncedValue(text, 200);
  const get = useCallback(() => findPeople(find), [find]);
  const { data, failing, refresh } = usePoll(get, 5000);
  const [editing, setEditing] = useState<Person | "new" | null>(null);
  const [asking, setAsking] = useState<{ person: Person; what: "off" | "password" } | null>(null);
  const [given, setGiven] = useState<{ name: string; password: string } | null>(null);
  const act = useAction();

  async function off(name: string) {
    setAsking(null);
    await act(() => turnOff(name), `${name} is turned off.`);
    refresh();
  }

  async function reset(name: string) {
    setAsking(null);
    let password = "";
    const worked = await act(async () => {
      password = await resetPassword(name);
    }, `${name} has a new password.`);
    if (worked) setGiven({ name, password });
    refresh();
  }

  async function on(name: string) {
    await act(() => turnOn(name), `${name} is turned on.`);
    refresh();
  }

  return (
    <Stack gap="lg">
      <Group justify="space-between">
        <PageTitle failing={failing}>People</PageTitle>
        <Button leftSection={<IconUserPlus size={18} />} onClick={() => setEditing("new")}>
          Add person
        </Button>
      </Group>
      <TextInput
        aria-label="Find a person"
        placeholder="Find by name, role or team"
        leftSection={<IconSearch size={16} />}
        value={text}
        onChange={(e) => setText(e.currentTarget.value)}
      />
      {!data && !failing && <Loader aria-label="Loading" />}
      {data && !data.items.length && <Empty>Nobody matches.</Empty>}
      {data && data.items.length > 0 && (
        <Paper withBorder style={{ overflow: "hidden" }}>
          <Table.ScrollContainer minWidth={0}>
            <Table verticalSpacing="sm" horizontalSpacing="md" className="live">
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>Name</Table.Th>
                  <Table.Th>Roles</Table.Th>
                  <Table.Th>Teams</Table.Th>
                  <Table.Th>Signs in with</Table.Th>
                  <Table.Th aria-label="Actions" />
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {data.items.map((p) => (
                  <Table.Tr key={p.name}>
                    <Table.Td>
                      <Text fw={600} c={p.turned_off ? "dimmed" : undefined}>
                        {p.name}
                      </Text>
                    </Table.Td>
                    <Table.Td>
                      {p.turned_off ? (
                        <Badge variant="light" color="gray" tt="none">
                          Turned off
                        </Badge>
                      ) : (
                        <Group gap={4} wrap="nowrap">
                          {p.roles.map((r) => (
                            <Badge key={r} variant="light" tt="capitalize">
                              {r}
                            </Badge>
                          ))}
                          {!p.roles.length && <Text c="orange">No role</Text>}
                        </Group>
                      )}
                    </Table.Td>
                    <Table.Td>{p.teams.join(", ") || <Text c="dimmed">None</Text>}</Table.Td>
                    <Table.Td>
                      <SignsInWith person={p} />
                    </Table.Td>
                    <Table.Td>
                      <Group gap="xs" wrap="nowrap" justify="flex-end">
                        {p.turned_off ? (
                          <Button size="xs" variant="default" aria-label={`Turn on ${p.name}`} onClick={() => on(p.name)}>
                            Turn on
                          </Button>
                        ) : (
                          <>
                            <Button size="xs" variant="default" aria-label={`Change ${p.name}`} onClick={() => setEditing(p)}>
                              Change
                            </Button>
                            {p.name !== me.user && (
                              <Menu position="bottom-end">
                                <Menu.Target>
                                  <ActionIcon variant="default" size={30} aria-label={`More for ${p.name}`}>
                                    <IconDots size={16} />
                                  </ActionIcon>
                                </Menu.Target>
                                <Menu.Dropdown>
                                  <Menu.Item leftSection={<IconKey size={16} />} onClick={() => setAsking({ person: p, what: "password" })}>
                                    New password
                                  </Menu.Item>
                                  <Menu.Item leftSection={<IconUserOff size={16} />} color="red" onClick={() => setAsking({ person: p, what: "off" })}>
                                    Turn off
                                  </Menu.Item>
                                </Menu.Dropdown>
                              </Menu>
                            )}
                          </>
                        )}
                      </Group>
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          </Table.ScrollContainer>
        </Paper>
      )}
      {data && data.total > data.items.length && (
        <Text c="dimmed">
          Showing {data.items.length} of {data.total} people. Search to find the others.
        </Text>
      )}

      {editing && (
        <PersonForm
          person={editing === "new" ? null : editing}
          own={editing !== "new" && editing.name === me.user}
          onClose={() => setEditing(null)}
          onDone={(name, password) => {
            setEditing(null);
            if (password) setGiven({ name, password });
            refresh();
          }}
        />
      )}
      {asking?.what === "off" && (
        <Confirm title={`Turn off ${asking.person.name}?`} confirm="Turn off" onConfirm={() => off(asking.person.name)} onCancel={() => setAsking(null)}>
          <Text>
            They are signed out, their sessions are closed within seconds, and their access and waiting requests are removed. Their history stays, and you can turn them
            on again.
          </Text>
        </Confirm>
      )}
      {asking?.what === "password" && (
        <Confirm
          title={`Give ${asking.person.name} a new password?`}
          confirm="Make new password"
          onConfirm={() => reset(asking.person.name)}
          onCancel={() => setAsking(null)}
        >
          <Text>Their current password stops working, and they are signed out of the web app.</Text>
        </Confirm>
      )}
      {given && <GivenPassword {...given} onClose={() => setGiven(null)} />}
    </Stack>
  );
}

function SignsInWith({ person: p }: { person: Person }) {
  const ways = [p.has_password && "Password", p.company_id && "Company account", p.authorized_key && "SSH key"].filter(Boolean);
  return (
    <>
      {ways.join(", ") || <Text c="orange">Nothing yet</Text>}
      {p.password_expires && !p.turned_off && (
        <Text size="sm" c="orange">
          {Date.parse(p.password_expires) > Date.now() ? `First password, until ${when(p.password_expires)}` : "First password has expired"}
        </Text>
      )}
    </>
  );
}

interface FormProps {
  person: Person | null; // null adds someone
  own: boolean;
  onClose: () => void;
  onDone: (name: string, password: string) => void;
}

function PersonForm({ person, own, onClose, onDone }: FormProps) {
  const { data: teams } = usePoll(getTeams, 60_000);
  const [name, setName] = useState(person?.name ?? "");
  const [chosen, setChosen] = useState<Role[]>(person?.roles ?? []);
  const [inTeams, setInTeams] = useState(person?.teams ?? []);
  const [key, setKey] = useState(person?.authorized_key ?? "");
  const [company, setCompany] = useState(person?.company_id ?? "");
  const [withPassword, setWithPassword] = useState(true);
  const [busy, setBusy] = useState(false);
  const act = useAction();

  async function submit(e: FormEvent) {
    e.preventDefault();
    const details = { roles: chosen, teams: inTeams, authorized_key: key, company_id: company };
    let password = "";
    setBusy(true);
    const worked = await act(
      async () => {
        if (person) {
          const { roles, teams, authorized_key, company_id } = person;
          await changePerson(person.name, { roles, teams, authorized_key, company_id }, details);
        }
        else password = await addPerson({ ...details, name, password: withPassword });
      },
      person ? `${person.name} is changed.` : `${name.trim()} is added.`,
    );
    setBusy(false);
    if (worked) onDone(name.trim(), password);
  }

  return (
    <Modal
      opened
      centered
      size="lg"
      onClose={onClose}
      closeButtonProps={{ "aria-label": "Close" }}
      title={
        <Text fw={600} fz="lg">
          {person ? `Change ${person.name}` : "Add a person"}
        </Text>
      }
    >
      <form onSubmit={submit}>
        <Stack>
          {own && <Alert color="blue">Another administrator has to change your roles, teams and company account.</Alert>}
          {!person && (
            <TextInput
              label="Name"
              description="They sign in with it, and it cannot be changed later. No spaces."
              autoCapitalize="none"
              autoComplete="off"
              data-autofocus
              value={name}
              onChange={(e) => setName(e.currentTarget.value)}
            />
          )}
          <Checkbox.Group label="Roles" value={chosen} onChange={(v) => setChosen(v as Role[])}>
            <Stack gap="xs" mt="xs">
              {roles.map((r) => (
                <Checkbox key={r.value} value={r.value} disabled={own} label={r.label} description={r.what} />
              ))}
            </Stack>
          </Checkbox.Group>
          <MultiSelect
            label="Teams"
            placeholder={inTeams.length ? undefined : "Choose teams"}
            disabled={own}
            searchable
            nothingFoundMessage="No team has this name"
            data={[...new Set([...(teams?.items ?? []).map((t) => t.name), ...inTeams])]}
            value={inTeams}
            onChange={setInTeams}
          />
          {chosen.includes("approver") && !inTeams.length && (
            <Text c="orange" size="sm">
              An approver without a team cannot decide on any request.
            </Text>
          )}
          <Textarea
            label="SSH public key"
            description="Engineers need it to connect to devices. It is the content of a file that ends in .pub."
            autosize
            minRows={2}
            maxRows={5}
            value={key}
            onChange={(e) => setKey(e.currentTarget.value)}
          />
          <TextInput
            label="Company account (optional)"
            description="Their identifier at the company sign-in"
            disabled={own}
            autoComplete="off"
            value={company}
            onChange={(e) => setCompany(e.currentTarget.value)}
          />
          {!person && (
            <Checkbox
              label="Make a first password"
              description="Not needed if they sign in with a company account"
              checked={withPassword}
              onChange={(e) => setWithPassword(e.currentTarget.checked)}
            />
          )}
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" loading={busy} disabled={!name.trim()}>
              {person ? "Save" : "Add person"}
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}

function GivenPassword({ name, password, onClose }: { name: string; password: string; onClose: () => void }) {
  return (
    <Modal
      opened
      centered
      onClose={onClose}
      closeOnClickOutside={false}
      withCloseButton={false}
      title={
        <Text fw={600} fz="lg">
          First password for {name}
        </Text>
      }
    >
      <Stack>
        <Alert color="orange" icon={<IconAlertTriangle />}>
          This is shown only once. Give it to {name} in a safe way.
        </Alert>
        <Group wrap="nowrap">
          <Code fz="md" p="sm" flex={1} className="long">
            {password}
          </Code>
          <CopyButton value={password}>
            {({ copied, copy }) => (
              <Button variant="default" onClick={copy}>
                {copied ? "Copied" : "Copy"}
              </Button>
            )}
          </CopyButton>
        </Group>
        <Text>It works for 3 days. When they sign in, they must choose their own.</Text>
        <Group justify="flex-end">
          <Button onClick={onClose}>Done</Button>
        </Group>
      </Stack>
    </Modal>
  );
}
