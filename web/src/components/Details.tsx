import { Anchor, Avatar, Badge, Button, Group, Loader, Modal, Stack, Table, Text, ThemeIcon, Title } from "@mantine/core";
import { IconRouter } from "@tabler/icons-react";
import { createContext, useCallback, useContext, useState, type ReactNode } from "react";
import { getDetails, removeAccess, type Details as Data, type Given, type Grant } from "../api";
import { between, duration, minutes, statuses, when, whyEnded } from "../format";
import { useAction, usePoll } from "../hooks";
import { Confirm } from "./Confirm";

type Kind = "people" | "devices";
type Open = (kind: Kind, name: string) => void;

const DetailsContext = createContext<Open | null>(null);

/** Lets names inside it open a window with details, if the person may see them. */
export function DetailsProvider({ allowed, children }: { allowed: boolean; children: ReactNode }) {
  const [shown, setShown] = useState<{ kind: Kind; name: string } | null>(null);
  const open = useCallback<Open>((kind, name) => setShown({ kind, name }), []);
  return (
    <DetailsContext.Provider value={allowed ? open : null}>
      {children}
      {shown && <DetailsWindow key={`${shown.kind}/${shown.name}`} {...shown} onClose={() => setShown(null)} />}
    </DetailsContext.Provider>
  );
}

function NameLink({ kind, name }: { kind: Kind; name: string }) {
  const open = useContext(DetailsContext);
  if (!open) return <>{name}</>;
  return (
    <Anchor component="button" type="button" inherit fw={600} aria-haspopup="dialog" onClick={() => open(kind, name)}>
      {name}
    </Anchor>
  );
}

export const PersonLink = ({ name }: { name: string }) => <NameLink kind="people" name={name} />;
export const DeviceLink = ({ name }: { name: string }) => <NameLink kind="devices" name={name} />;

function DetailsWindow({ kind, name, onClose }: { kind: Kind; name: string; onClose: () => void }) {
  const get = useCallback(() => getDetails(kind, name), [kind, name]);
  const { data, failing, refresh } = usePoll(get, 2000);
  const [asking, setAsking] = useState<Grant | null>(null);
  const act = useAction();
  const person = kind === "people";

  async function remove(g: Grant) {
    setAsking(null);
    await act(() => removeAccess(g.user, g.device), `You removed ${g.user}'s access to ${g.device}.`);
    refresh();
  }

  return (
    <Modal
      opened
      centered
      size="xl"
      onClose={onClose}
      closeOnEscape={!asking} // Escape then only closes the question
      closeButtonProps={{ "aria-label": "Close" }}
      title={
        <Group gap="sm">
          {person ? (
            <Avatar name={name} color="indigo" radius="xl" />
          ) : (
            <ThemeIcon variant="light" size={38} radius="xl">
              <IconRouter size={20} />
            </ThemeIcon>
          )}
          <Text fw={600} fz="xl">
            {name}
          </Text>
          {data?.turned_off && (
            <Badge variant="light" color="gray" tt="none">
              Turned off
            </Badge>
          )}
          {data?.roles?.map((role) => (
            <Badge key={role} variant="light" tt="capitalize">
              {role}
            </Badge>
          ))}
        </Group>
      }
    >
      {!data && (failing ? <Text>The details could not be loaded. Trying again…</Text> : <Loader aria-label="Loading" />)}
      {data && <Facts data={data} person={person} onRemove={setAsking} />}
      {asking && (
        <Confirm
          title={`Remove ${asking.user}'s access to ${asking.device}?`}
          confirm="Remove access"
          onConfirm={() => remove(asking)}
          onCancel={() => setAsking(null)}
        >
          <Text>If {asking.user} is connected, they are disconnected within seconds. They need a new approval to connect again.</Text>
        </Confirm>
      )}
    </Modal>
  );
}

function Facts({ data, person, onRemove }: { data: Data; person: boolean; onRemove: (g: Grant) => void }) {
  // On a person's window the other side is the device, and the other way round.
  const other = (v: { user: string; device: string }) => (person ? <DeviceLink name={v.device} /> : <PersonLink name={v.user} />);
  const d = data.device;
  return (
    <Stack gap="lg">
      {d && (
        <Table withRowBorders={false} verticalSpacing={4} horizontalSpacing={0}>
          <Table.Tbody>
            {[
              ["Vendor", d.vendor],
              ["Site", d.site],
              ["Address", d.address],
              ["Owner", d.owner || "No owner"],
            ].map(([label, value]) => (
              <Table.Tr key={label}>
                <Table.Td c="dimmed" w={110}>
                  {label}
                </Table.Td>
                <Table.Td>{value || "–"}</Table.Td>
              </Table.Tr>
            ))}
            {!!data.owners?.length && (
              <Table.Tr>
                <Table.Td c="dimmed">Approvers</Table.Td>
                <Table.Td>
                  <Group gap="sm">
                    {data.owners.map((name) => (
                      <PersonLink key={name} name={name} />
                    ))}
                  </Group>
                </Table.Td>
              </Table.Tr>
            )}
          </Table.Tbody>
        </Table>
      )}
      <Part title="Connected now" none={person ? "Not connected to a device." : "Nobody is connected."}>
        {data.live.map((s) => (
          <Line key={s.id} left={other(s)} middle={`from ${s.from}`} right={`for ${duration(between(s.started, data.now))}`} />
        ))}
      </Part>
      <Part title={person ? "Has access to" : "Who has access"} none={person ? "No access to a device now." : "Nobody has access now."}>
        {data.access.map((g) => (
          <Line
            key={g.id}
            left={other(g)}
            middle={`${g.reason} (approved by ${g.approved_by})`}
            right={`ends in ${duration(between(data.now, g.ends))}`}
            action={
              g.can_remove && (
                <Button size="xs" color="red" variant="light" aria-label={`Remove ${g.user}'s access to ${g.device}`} onClick={() => onRemove(g)}>
                  Remove
                </Button>
              )
            }
          />
        ))}
      </Part>
      <section>
        <Title order={3} size="h5" mb={6}>
          Access history
        </Title>
        {data.given.length ? <GivenTable given={data.given} person={person} /> : <Text c="dimmed">No access has been given yet.</Text>}
      </section>
      <Part title="Latest sessions" none="No sessions yet.">
        {data.past.map((s) => (
          <Line key={s.recording} left={other(s)} middle={whyEnded(s)} right={when(s.ended ?? s.started)} />
        ))}
      </Part>
    </Stack>
  );
}

/** The latest times access was given: by whom, to whom, when, for how long and how often. */
function GivenTable({ given, person }: { given: Given[]; person: boolean }) {
  return (
    <Table.ScrollContainer minWidth={0} mah={320}>
      <Table horizontalSpacing="sm">
        <Table.Thead>
          <Table.Tr>
            <Table.Th>{person ? "Device" : "Given to"}</Table.Th>
            <Table.Th>Given by</Table.Th>
            <Table.Th>When</Table.Th>
            <Table.Th>For</Table.Th>
            <Table.Th title="How often this person was given this device in all">Given</Table.Th>
            <Table.Th>Now</Table.Th>
            <Table.Th>Reason</Table.Th>
          </Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {given.map((g) => (
            <Table.Tr key={g.id}>
              <Table.Td>{person ? <DeviceLink name={g.device} /> : <PersonLink name={g.requester} />}</Table.Td>
              <Table.Td>
                <PersonLink name={g.decided_by ?? ""} />
              </Table.Td>
              <Table.Td className="time">{when(g.at)}</Table.Td>
              <Table.Td>{minutes(g.minutes)}</Table.Td>
              <Table.Td className="time">{g.times === 1 ? "Once" : `${g.times} times`}</Table.Td>
              <Table.Td>
                <Badge variant="light" tt="none" fw={500} color={statuses[g.status].color}>
                  {g.removed_by ? `Removed by ${g.removed_by}` : statuses[g.status].label}
                </Badge>
              </Table.Td>
              <Table.Td className="long">{g.reason}</Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Table.ScrollContainer>
  );
}

function Part({ title, none, children }: { title: string; none: string; children: ReactNode[] }) {
  return (
    <section>
      <Title order={3} size="h5" mb={6}>
        {title}
      </Title>
      {children.length ? <Stack gap={6}>{children}</Stack> : <Text c="dimmed">{none}</Text>}
    </section>
  );
}

function Line({ left, middle, right, action }: { left: ReactNode; middle: string; right: string; action?: ReactNode }) {
  return (
    <Group justify="space-between" align="baseline" gap="md" wrap="nowrap">
      <Group gap="sm" align="baseline" style={{ minWidth: 0 }}>
        {left}
        <Text c="dimmed" size="sm" className="long">
          {middle}
        </Text>
      </Group>
      <Group gap="sm" align="baseline" wrap="nowrap">
        <Text size="sm" className="time" style={{ whiteSpace: "nowrap" }}>
          {right}
        </Text>
        {action}
      </Group>
    </Group>
  );
}
