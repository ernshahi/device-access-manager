import { Badge, Loader, Paper, Stack, Table, Text, TextInput } from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { IconSearch } from "@tabler/icons-react";
import { useCallback, useState } from "react";
import { findDevices } from "../api";
import { usePoll } from "../hooks";
import { DeviceLink } from "./Details";
import { Empty } from "./Empty";
import { PageTitle } from "./PageTitle";

/** Every device. Choosing one shows who has access to it, and who had. */
export function DevicesPage() {
  const [text, setText] = useState("");
  const [find] = useDebouncedValue(text, 200);
  const get = useCallback(() => findDevices(find), [find]);
  const { data, failing } = usePoll(get, 2000);

  return (
    <Stack gap="lg">
      <PageTitle failing={failing}>Devices</PageTitle>
      <Text c="dimmed">Choose a device to see who has access to it, and its access history.</Text>
      <TextInput
        aria-label="Find a device"
        placeholder="Find by name, site, vendor or owner"
        leftSection={<IconSearch size={16} />}
        value={text}
        onChange={(e) => setText(e.currentTarget.value)}
      />
      {!data && !failing && <Loader aria-label="Loading" />}
      {data && !data.items.length && <Empty>No device matches.</Empty>}
      {data && data.items.length > 0 && (
        <Paper withBorder style={{ overflow: "hidden" }}>
          <Table.ScrollContainer minWidth={0}>
            <Table verticalSpacing="sm" horizontalSpacing="md">
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>Device</Table.Th>
                  <Table.Th>Site</Table.Th>
                  <Table.Th>Vendor</Table.Th>
                  <Table.Th>Owner</Table.Th>
                  <Table.Th>Have access</Table.Th>
                  <Table.Th>Connected</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {data.items.map((d) => (
                  <Table.Tr key={d.name}>
                    <Table.Td>
                      <DeviceLink name={d.name} />
                    </Table.Td>
                    <Table.Td>{d.site || "–"}</Table.Td>
                    <Table.Td>{d.vendor || "–"}</Table.Td>
                    <Table.Td>{d.owner || <Text c="orange">No owner</Text>}</Table.Td>
                    <Table.Td>
                      <Count n={d.access} color="blue" />
                    </Table.Td>
                    <Table.Td>
                      <Count n={d.connected} color="teal" />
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
    </Stack>
  );
}

function Count({ n, color }: { n: number; color: string }) {
  if (n === 0) return <Text c="dimmed">Nobody</Text>;
  return (
    <Badge variant="light" size="lg" tt="none" color={color}>
      {n === 1 ? "1 person" : `${n} people`}
    </Badge>
  );
}
