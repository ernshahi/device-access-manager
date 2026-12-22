import { Button, Group, Modal, Stack, Text } from "@mantine/core";
import type { ReactNode } from "react";

interface Props {
  title: string;
  confirm: string;
  children: ReactNode;
  onConfirm: () => void;
  onCancel: () => void;
}

/** Asks before doing something that affects another person. */
export function Confirm({ title, confirm, children, onConfirm, onCancel }: Props) {
  return (
    <Modal
      opened
      centered
      onClose={onCancel}
      withCloseButton={false}
      title={
        <Text fw={600} fz="lg">
          {title}
        </Text>
      }
    >
      <Stack>{children}</Stack>
      <Group justify="flex-end" mt="lg">
        <Button variant="default" data-autofocus onClick={onCancel}>
          Cancel
        </Button>
        <Button color="red" onClick={onConfirm}>
          {confirm}
        </Button>
      </Group>
    </Modal>
  );
}
