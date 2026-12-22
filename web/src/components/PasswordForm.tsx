import { Button, Center, Group, Modal, Paper, PasswordInput, Stack, Text, Title } from "@mantine/core";
import { useState, type FormEvent } from "react";
import { changePassword, signOut, type Me } from "../api";
import { useAction } from "../hooks";

interface Props {
  me: Me;
  leave: string; // what the other button says
  onLeave: () => void;
  onSignedOut: () => void;
}

/** Replaces the person's password. Afterwards they sign in with the new one. */
function PasswordForm({ me, leave, onLeave, onSignedOut }: Props) {
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [again, setAgain] = useState("");
  const [busy, setBusy] = useState(false);
  const act = useAction();
  const short = next !== "" && next.length < 12;
  const different = again !== "" && again !== next;

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    const worked = await act(() => changePassword(current, next), "Your password is changed.");
    setBusy(false);
    if (worked) onSignedOut();
  }

  return (
    <form onSubmit={submit}>
      <Stack>
        <input type="text" name="username" autoComplete="username" value={me.user} readOnly hidden />
        <PasswordInput label="Current password" autoComplete="current-password" data-autofocus value={current} onChange={(e) => setCurrent(e.currentTarget.value)} />
        <PasswordInput
          label="New password"
          description="At least 12 characters"
          autoComplete="new-password"
          error={short && "Use at least 12 characters."}
          value={next}
          onChange={(e) => setNext(e.currentTarget.value)}
        />
        <PasswordInput
          label="New password again"
          autoComplete="new-password"
          error={different && "This is not the same."}
          value={again}
          onChange={(e) => setAgain(e.currentTarget.value)}
        />
        <Text c="dimmed" size="sm">
          You are signed out everywhere, and sign in again with the new password.
        </Text>
        <Group justify="flex-end">
          <Button variant="default" onClick={onLeave}>
            {leave}
          </Button>
          <Button type="submit" loading={busy} disabled={!current || next.length < 12 || again !== next}>
            Change password
          </Button>
        </Group>
      </Stack>
    </form>
  );
}

/** For anyone who wants another password. */
export function PasswordWindow({ me, onClose, onSignedOut }: { me: Me; onClose: () => void; onSignedOut: () => void }) {
  return (
    <Modal
      opened
      centered
      onClose={onClose}
      closeButtonProps={{ "aria-label": "Close" }}
      title={
        <Text fw={600} fz="lg">
          Change password
        </Text>
      }
    >
      <PasswordForm me={me} leave="Cancel" onLeave={onClose} onSignedOut={onSignedOut} />
    </Modal>
  );
}

/** For someone who signed in with the password they were given. */
export function FirstPassword({ me, onSignedOut }: { me: Me; onSignedOut: () => void }) {
  const act = useAction();
  async function leave() {
    if (await act(signOut, "You are signed out.")) onSignedOut();
  }
  return (
    <Center component="main" mih="100vh" p="md">
      <Paper withBorder shadow="sm" p="xl" w="100%" maw={440}>
        <Title order={1} size="h2">
          Choose your own password
        </Title>
        <Text c="dimmed" mb="md">
          Welcome, {me.user}. The password you were given only works for this.
        </Text>
        <PasswordForm me={me} leave="Sign out" onLeave={leave} onSignedOut={onSignedOut} />
      </Paper>
    </Center>
  );
}
