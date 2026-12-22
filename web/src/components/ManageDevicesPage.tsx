import { ActionIcon, Badge, Button, Group, Loader, Menu, Paper, Stack, Table, Text, TextInput } from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { IconDots, IconFileImport, IconPlus, IconPower, IconSearch } from "@tabler/icons-react";
import { useCallback, useState } from "react";
import { findManagedDevices, turnOffDevice, turnOnDevice, type ManagedDevice, type Me } from "../api";
import { useAction, usePoll } from "../hooks";
import { Confirm } from "./Confirm";
import { DeviceForm } from "./DeviceForm";
import { Empty } from "./Empty";
import { ImportDevices } from "./ImportDevices";
import { PageTitle } from "./PageTitle";

/** The devices and how the gateway reaches them. Team admins see those of their teams. */
export function ManageDevicesPage({ me }: { me: Me }) {
  const everything = me.roles.includes("admin");
  const [text, setText] = useState("");
  const [find] = useDebouncedValue(text, 200);
  const get = useCallback(() => findManagedDevices(find), [find]);
  const { data, failing, refresh } = usePoll(get, 5000);
  const [editing, setEditing] = useState<ManagedDevice | "new" | null>(null);
  const [importing, setImporting] = useState(false);
  const [turningOff, setTurningOff] = useState<string | null>(null);
  const act = useAction();

  async function off(name: string) {
    setTurningOff(null);
    await act(() => turnOffDevice(name), `${name} is turned off.`);
    refresh();
  }

  async function on(name: string) {
    await act(() => turnOnDevice(name), `${name} is turned on.`);
    refresh();
  }

  return (
    <Stack gap="lg">
      <Group justify="space-between">
        <PageTitle failing={failing}>Manage devices</PageTitle>
        <Group gap="xs">
          <Button variant="default" leftSection={<IconFileImport size={18} />} onClick={() => setImporting(true)}>
            Import CSV
          </Button>
          <Button leftSection={<IconPlus size={18} />} onClick={() => setEditing("new")}>
            Add device
          </Button>
        </Group>
      </Group>
      {!everything && <Text c="dimmed">These are the devices of your team. An administrator can move a device to another team.</Text>}
      <TextInput
        aria-label="Find a device"
        placeholder="Find by name, address, site, vendor or owner"
        leftSection={<IconSearch size={16} />}
        value={text}
        onChange={(e) => setText(e.currentTarget.value)}
      />
      {!data && !failing && <Loader aria-label="Loading" />}
      {data && !data.items.length && <Empty>{find ? "No device matches." : "There are no devices yet. Add one, or import a CSV file."}</Empty>}
      {data && data.items.length > 0 && (
        <Paper withBorder style={{ overflow: "hidden" }}>
          <Table.ScrollContainer minWidth={0}>
            <Table verticalSpacing="sm" horizontalSpacing="md" className="live">
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>Device</Table.Th>
                  <Table.Th>Address</Table.Th>
                  <Table.Th>Owner</Table.Th>
                  <Table.Th>Site</Table.Th>
                  <Table.Th>Vendor</Table.Th>
                  <Table.Th aria-label="Actions" />
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {data.items.map((d) => (
                  <Table.Tr key={d.name}>
                    <Table.Td>
                      <Group gap="xs" wrap="nowrap">
                        <Text fw={600} c={d.turned_off ? "dimmed" : undefined}>
                          {d.name}
                        </Text>
                        {d.turned_off && (
                          <Badge variant="light" color="gray" tt="none">
                            Turned off
                          </Badge>
                        )}
                      </Group>
                    </Table.Td>
                    <Table.Td>{d.address}</Table.Td>
                    <Table.Td>{d.owner || <Text c="orange">No owner</Text>}</Table.Td>
                    <Table.Td>{d.site || "–"}</Table.Td>
                    <Table.Td>{d.vendor || "–"}</Table.Td>
                    <Table.Td>
                      <Group gap="xs" wrap="nowrap" justify="flex-end">
                        {d.turned_off ? (
                          <Button size="xs" variant="default" aria-label={`Turn on ${d.name}`} onClick={() => on(d.name)}>
                            Turn on
                          </Button>
                        ) : (
                          <>
                            <Button size="xs" variant="default" aria-label={`Change ${d.name}`} onClick={() => setEditing(d)}>
                              Change
                            </Button>
                            <Menu position="bottom-end">
                              <Menu.Target>
                                <ActionIcon variant="default" size={30} aria-label={`More for ${d.name}`}>
                                  <IconDots size={16} />
                                </ActionIcon>
                              </Menu.Target>
                              <Menu.Dropdown>
                                <Menu.Item leftSection={<IconPower size={16} />} color="red" onClick={() => setTurningOff(d.name)}>
                                  Turn off
                                </Menu.Item>
                              </Menu.Dropdown>
                            </Menu>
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
          Showing {data.items.length} of {data.total} devices. Search to find the others.
        </Text>
      )}

      {editing && (
        <DeviceForm
          everything={everything}
          device={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null);
            refresh();
          }}
        />
      )}
      {importing && (
        <ImportDevices
          onClose={() => setImporting(false)}
          onDone={() => {
            setImporting(false);
            refresh();
          }}
        />
      )}
      {turningOff && (
        <Confirm title={`Turn off ${turningOff}?`} confirm="Turn off" onConfirm={() => off(turningOff)} onCancel={() => setTurningOff(null)}>
          <Text>
            Sessions on it are closed within seconds, and all access and waiting requests for it are removed. Its history stays, and you can turn it on again.
          </Text>
        </Confirm>
      )}
    </Stack>
  );
}
