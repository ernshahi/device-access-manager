import { ActionIcon, Avatar, Badge, Group, Menu, SegmentedControl, Text, useMantineColorScheme, VisuallyHidden, type MantineColorScheme } from "@mantine/core";
import { IconDeviceDesktop, IconKey, IconLock, IconLogout, IconMoon, IconSun, IconUser } from "@tabler/icons-react";
import type { Me } from "../api";

const themes = [
  { value: "light", label: "Light", Icon: IconSun },
  { value: "dark", label: "Dark", Icon: IconMoon },
  { value: "auto", label: "Same as this computer", Icon: IconDeviceDesktop },
];

export interface AccountActions {
  onSignOut: () => void;
  onChangePassword: () => void;
  onChangeKey: () => void;
}

export function UserMenu({ me, onSignOut, onChangePassword, onChangeKey }: { me: Me } & AccountActions) {
  const { colorScheme, setColorScheme } = useMantineColorScheme();
  return (
    <Menu position="bottom-end" width={270} radius="lg" shadow="md" offset={6}>
      <Menu.Target>
        <ActionIcon variant="default" size={40} radius="xl" aria-label={`Account menu for ${me.user}`}>
          <IconUser size={20} />
        </ActionIcon>
      </Menu.Target>
      <Menu.Dropdown p="xs">
        <Group p="xs" gap="sm" wrap="nowrap">
          <Avatar name={me.user} color="indigo" radius="xl" />
          <div>
            <Text fw={600} lh={1.3}>
              {me.user}
            </Text>
            <Group gap={4} mt={2}>
              {me.roles.map((role) => (
                <Badge key={role} variant="light" tt="capitalize">
                  {role.replace("_", " ")}
                </Badge>
              ))}
            </Group>
          </div>
        </Group>
        <Menu.Divider />
        {me.roles.includes("engineer") && (
          <Menu.Item leftSection={<IconKey size={18} />} fz="md" onClick={onChangeKey}>
            My SSH key
          </Menu.Item>
        )}
        {me.has_password && (
          <Menu.Item leftSection={<IconLock size={18} />} fz="md" onClick={onChangePassword}>
            Change password
          </Menu.Item>
        )}
        <Menu.Item leftSection={<IconLogout size={18} />} fz="md" onClick={onSignOut}>
          Sign out
        </Menu.Item>
        <Menu.Divider />
        <Text size="sm" fw={600} px="xs" pt="xs">
          Appearance
        </Text>
        <Group justify="space-between" px="xs" pb="xs" pt={6} wrap="nowrap">
          <Text size="sm">Theme</Text>
          <SegmentedControl
            aria-label="Theme"
            radius="xl"
            value={colorScheme}
            onChange={(v) => setColorScheme(v as MantineColorScheme)}
            data={themes.map(({ value, label, Icon }) => ({
              value,
              label: (
                <>
                  <Icon size={17} style={{ display: "block" }} aria-hidden />
                  <VisuallyHidden>{label}</VisuallyHidden>
                </>
              ),
            }))}
          />
        </Group>
      </Menu.Dropdown>
    </Menu>
  );
}
