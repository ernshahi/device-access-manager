import { Alert, Badge, Group, Title } from "@mantine/core";
import { IconAlertTriangle } from "@tabler/icons-react";

/** A page heading that shows whether the page is still being updated. */
export function PageTitle({ children, failing }: { children: string; failing: boolean }) {
  return (
    <>
      <Group gap="sm">
        <Title order={1} size="h2">
          {children}
        </Title>
        {!failing && (
          <Badge variant="dot" color="teal" tt="none" size="lg">
            Live
          </Badge>
        )}
      </Group>
      {failing && (
        <Alert color="orange" icon={<IconAlertTriangle />} title="The gateway is not answering">
          This page may be out of date. Trying again…
        </Alert>
      )}
    </>
  );
}
