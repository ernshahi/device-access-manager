import { Badge, Button, Paper, Table } from "@mantine/core";
import type { LiveSession } from "../api";
import { between, duration } from "../format";
import { DeviceLink, PersonLink } from "./Details";
import { Empty } from "./Empty";

interface Props {
  sessions: LiveSession[];
  now: string; // the gateway's clock, so a wrong clock here does not matter
  ending: number[];
  onEnd: (s: LiveSession) => void;
}

export function LiveTable({ sessions, now, ending, onEnd }: Props) {
  if (!sessions.length) {
    return <Empty>Nobody is connected to a device.</Empty>;
  }
  return (
    <Paper withBorder style={{ overflow: "hidden" }}>
      <Table.ScrollContainer minWidth={0}>
        <Table className="live" verticalSpacing="sm" horizontalSpacing="md">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Person</Table.Th>
              <Table.Th>Device</Table.Th>
              <Table.Th>Site</Table.Th>
              <Table.Th>Connected for</Table.Th>
              <Table.Th>Access ends in</Table.Th>
              <Table.Th>Vendor</Table.Th>
              <Table.Th>Connected from</Table.Th>
              <Table.Th aria-label="Action" />
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {sessions.map((s) => {
              const left = between(now, s.access_ends);
              return (
                <Table.Tr key={s.id}>
                  <Table.Td fw={600}>
                <PersonLink name={s.user} />
              </Table.Td>
                  <Table.Td>
                <DeviceLink name={s.device} />
              </Table.Td>
                  <Table.Td>{s.site || "–"}</Table.Td>
                  <Table.Td className="time">{duration(between(s.started, now))}</Table.Td>
                  <Table.Td>
                    <Badge className="time" variant="light" size="lg" tt="none" color={left < 60_000 ? "orange" : "teal"}>
                      {duration(left)}
                    </Badge>
                  </Table.Td>
                  <Table.Td>{s.vendor || "–"}</Table.Td>
                  <Table.Td>{s.from}</Table.Td>
                  <Table.Td>
                    <Button
                      size="xs"
                      color="red"
                      variant="light"
                      aria-label={`End ${s.user}'s session on ${s.device}`}
                      disabled={ending.includes(s.id)}
                      onClick={() => onEnd(s)}
                    >
                      End
                    </Button>
                  </Table.Td>
                </Table.Tr>
              );
            })}
          </Table.Tbody>
        </Table>
      </Table.ScrollContainer>
    </Paper>
  );
}
