import { Paper, Text } from "@mantine/core";
import type { ReactNode } from "react";

export function Empty({ children }: { children: ReactNode }) {
  return (
    <Paper withBorder p="xl">
      <Text ta="center" c="dimmed">
        {children}
      </Text>
    </Paper>
  );
}
