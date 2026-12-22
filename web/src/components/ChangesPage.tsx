import { Loader, Paper, Stack, Table, Text, TextInput } from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { IconSearch } from "@tabler/icons-react";
import { useCallback, useState } from "react";
import { getChanges, type Change } from "../api";
import { when } from "../format";
import { usePoll } from "../hooks";
import { Empty } from "./Empty";
import { PageTitle } from "./PageTitle";

const actions: Record<string, string> = {
  person_added: "Added a person",
  person_changed: "Changed a person",
  person_turned_off: "Turned off a person",
  person_turned_on: "Turned on a person",
  password_reset: "Gave a new password",
  password_changed: "Chose a new password",
  key_changed: "Changed their own SSH key",
  made_admin: "Made an administrator",
  member_added: "Put in a team",
  member_removed: "Took out of a team",
  team_admin_added: "Made a team admin",
  team_admin_removed: "No longer a team admin",
  team_added: "Added a team",
  team_changed: "Changed a team",
  team_removed: "Removed a team",
  device_added: "Added a device",
  device_changed: "Changed a device",
  device_turned_off: "Turned off a device",
  device_turned_on: "Turned on a device",
  devices_imported: "Imported a CSV file",
  imported: "Imported a file",
};

/** For administrators: who changed what about people, teams and devices. */
export function ChangesPage() {
  const [text, setText] = useState("");
  const [find] = useDebouncedValue(text, 200);
  const get = useCallback(() => getChanges(find), [find]);
  const { data, failing } = usePoll(get, 5000);
  return (
    <Stack gap="lg">
      <PageTitle failing={failing}>Changes</PageTitle>
      <Text c="dimmed">Who changed people, teams and devices, newest first. The latest 200 are shown.</Text>
      <TextInput
        aria-label="Find changes"
        placeholder="Find by the name of a person, team or device, also in imported files"
        leftSection={<IconSearch size={16} />}
        value={text}
        onChange={(e) => setText(e.currentTarget.value)}
      />
      {!data && !failing && <Loader aria-label="Loading" />}
      {data && !data.items.length && <Empty>{find ? "No change matches." : "Nothing has been changed yet."}</Empty>}
      {data && data.items.length > 0 && (
        <Paper withBorder style={{ overflow: "hidden" }}>
          <Table.ScrollContainer minWidth={0}>
            <Table verticalSpacing="sm" horizontalSpacing="md">
              <Table.Thead>
                <Table.Tr>
                  <Table.Th>When</Table.Th>
                  <Table.Th>By</Table.Th>
                  <Table.Th>What</Table.Th>
                  <Table.Th>Who or which</Table.Th>
                  <Table.Th>Details</Table.Th>
                </Table.Tr>
              </Table.Thead>
              <Table.Tbody>
                {data.items.map((c) => (
                  <Table.Tr key={c.id}>
                    <Table.Td className="time">{when(c.at)}</Table.Td>
                    <Table.Td>{c.by}</Table.Td>
                    <Table.Td>{actions[c.action] ?? c.action}</Table.Td>
                    <Table.Td>{c.subject}</Table.Td>
                    <Table.Td className="long">
                      <Fields change={c} />
                    </Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          </Table.ScrollContainer>
        </Paper>
      )}
    </Stack>
  );
}

function Fields({ change: c }: { change: Change }) {
  return c.fields.map((f) => (
    <Text key={f.name} size="sm">
      <Text span c="dimmed" inherit>
        {f.name}:
      </Text>{" "}
      {f.from ? `${f.from} → ${f.to || "none"}` : f.to}
    </Text>
  ));
}
