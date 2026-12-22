import { Checkbox, Text } from "@mantine/core";
import { useState } from "react";
import type { LiveSession } from "../api";
import { Confirm } from "./Confirm";

interface Props {
  session: LiveSession;
  onConfirm: (alsoRemove: boolean) => void;
  onCancel: () => void;
}

export function EndSessionDialog({ session, onConfirm, onCancel }: Props) {
  const [alsoRemove, setAlsoRemove] = useState(false);
  return (
    <Confirm
      title={`End ${session.user}'s session on ${session.device}?`}
      confirm="End session"
      onConfirm={() => onConfirm(alsoRemove)}
      onCancel={onCancel}
    >
      <Text>
        This disconnects {session.user} immediately.{" "}
        {alsoRemove ? "They need a new approval to connect again." : "They can connect again while their access lasts."}
      </Text>
      <Checkbox
        label={`Also remove their access to ${session.device}`}
        checked={alsoRemove}
        onChange={(e) => setAlsoRemove(e.currentTarget.checked)}
      />
    </Confirm>
  );
}
