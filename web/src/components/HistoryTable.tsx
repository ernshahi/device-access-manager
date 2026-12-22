import { Badge, Button, Paper, Table } from "@mantine/core";
import { IconPlayerPlay } from "@tabler/icons-react";
import type { PastSession } from "../api";
import { between, duration, when, whyEnded } from "../format";
import { DeviceLink, PersonLink } from "./Details";
import { Empty } from "./Empty";

// Colour only where an operator may want to look closer.
const colors: Record<string, string> = {
  operator_ended: "red",
  access_removed: "red",
  key_replaced: "red",
  recording_failed: "red",
  device_refused: "red",
  gateway_cut_off: "red",
  access_expired: "orange",
  gateway_stopped: "orange",
};

export function HistoryTable({ sessions, onPlay }: { sessions: PastSession[]; onPlay: (s: PastSession) => void }) {
  if (!sessions.length) {
    return <Empty>No sessions have ended yet.</Empty>;
  }
  return (
    <Paper withBorder style={{ overflow: "hidden" }}>
      <Table.ScrollContainer minWidth={0}>
        <Table className="live" verticalSpacing="sm" horizontalSpacing="md">
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Person</Table.Th>
              <Table.Th>Device</Table.Th>
              <Table.Th>Why</Table.Th>
              <Table.Th>Disconnected</Table.Th>
              <Table.Th>Lasted</Table.Th>
              <Table.Th>Site</Table.Th>
              <Table.Th>Vendor</Table.Th>
              <Table.Th>Connected from</Table.Th>
              <Table.Th aria-label="Action" />
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {sessions.map((s) => (
              <Table.Tr key={s.recording}>
                <Table.Td fw={600}>
                  <PersonLink name={s.user} />
                </Table.Td>
                <Table.Td>
                  <DeviceLink name={s.device} />
                </Table.Td>
                <Table.Td>
                  <Badge variant="light" size="lg" tt="none" fw={500} color={colors[s.reason] ?? "gray"}>
                    {whyEnded(s)}
                  </Badge>
                </Table.Td>
                <Table.Td className="time">{s.ended ? when(s.ended) : "Unknown"}</Table.Td>
                <Table.Td className="time">{s.ended ? duration(between(s.started, s.ended)) : "Unknown"}</Table.Td>
                <Table.Td>{s.site || "–"}</Table.Td>
                <Table.Td>{s.vendor || "–"}</Table.Td>
                <Table.Td>{s.from}</Table.Td>
                <Table.Td>
                  <Button
                    size="xs"
                    variant="light"
                    leftSection={<IconPlayerPlay size={14} />}
                    aria-label={`Play ${s.user}'s session on ${s.device}, ${when(s.started)}`}
                    onClick={() => onPlay(s)}
                  >
                    Play
                  </Button>
                </Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      </Table.ScrollContainer>
    </Paper>
  );
}
