import { Container, Group, Paper, Text, ThemeIcon } from "@mantine/core";
import { IconShieldLock } from "@tabler/icons-react";
import type { Me } from "../api";
import { UserMenu, type AccountActions } from "./UserMenu";

export function Header({ me, ...actions }: { me: Me } & AccountActions) {
  return (
    <Paper component="header" radius={0} shadow="xs" py="sm">
      <Container size="lg">
        <Group justify="space-between" wrap="nowrap">
          <Group gap="sm" wrap="nowrap">
            <ThemeIcon variant="light" size="lg">
              <IconShieldLock size={20} />
            </ThemeIcon>
            <Text fw={600}>Device Access Manager</Text>
          </Group>
          <UserMenu me={me} {...actions} />
        </Group>
      </Container>
    </Paper>
  );
}
