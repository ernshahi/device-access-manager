import { Group, Paper, SimpleGrid, Text, ThemeIcon } from "@mantine/core";
import { IconRouter, IconTerminal2, IconUsers } from "@tabler/icons-react";
import type { LiveSession } from "../api";

export function Totals({ sessions }: { sessions: LiveSession[] }) {
  const totals = [
    { label: "Sessions", n: sessions.length, Icon: IconTerminal2 },
    { label: "People", n: new Set(sessions.map((s) => s.user)).size, Icon: IconUsers },
    { label: "Devices in use", n: new Set(sessions.map((s) => s.device)).size, Icon: IconRouter },
  ];
  return (
    <SimpleGrid cols={{ base: 1, xs: 3 }}>
      {totals.map(({ label, n, Icon }) => (
        <Paper key={label} withBorder p="md">
          <Group justify="space-between" align="flex-start" wrap="nowrap">
            <div>
              <Text c="dimmed" size="sm">
                {label}
              </Text>
              <Text className="time" fz={30} fw={650} lh={1.2}>
                {n}
              </Text>
            </div>
            <ThemeIcon variant="light" size="lg">
              <Icon size={20} />
            </ThemeIcon>
          </Group>
        </Paper>
      ))}
    </SimpleGrid>
  );
}
