import { Alert, Button, Code, CopyButton, Group, Modal, PasswordInput, SegmentedControl, Stack, Text, Textarea } from "@mantine/core";
import { useState, type FormEvent, type ReactNode } from "react";
import { changeMyKey, getMyKey, type Me } from "../api";
import { useAction, usePoll } from "../hooks";

// How to put the public key on the clipboard. Linux has no command for it that
// is always there, so the key is printed instead.
const copyKey = {
  Mac: "pbcopy < ~/.ssh/id_ed25519.pub",
  Windows: "Get-Content ~/.ssh/id_ed25519.pub | Set-Clipboard",
  Linux: "cat ~/.ssh/id_ed25519.pub",
};
type System = keyof typeof copyKey;

function thisSystem(): System {
  if (navigator.userAgent.includes("Windows")) return "Windows";
  return navigator.userAgent.includes("Mac") ? "Mac" : "Linux";
}

function Command({ label, command, children }: { label: string; command: string; children: ReactNode }) {
  return (
    <div>
      <Text fw={600} size="sm">
        {label}
      </Text>
      <Group wrap="nowrap" gap="xs" my={4}>
        <Code fz="sm" p="xs" flex={1} className="long">
          {command}
        </Code>
        <CopyButton value={command}>
          {({ copied, copy }) => (
            <Button variant="default" size="xs" aria-label={`Copy: ${command}`} onClick={copy}>
              {copied ? "Copied" : "Copy"}
            </Button>
          )}
        </CopyButton>
      </Group>
      <Text size="sm" c="dimmed">
        {children}
      </Text>
    </div>
  );
}

/** Lets an engineer add, replace or remove the SSH key they connect with. */
export function KeyWindow({ me, onClose }: { me: Me; onClose: () => void }) {
  const { data: now } = usePoll(getMyKey, 5000);
  const [key, setKey] = useState("");
  const [password, setPassword] = useState("");
  const [system, setSystem] = useState(thisSystem);
  const [busy, setBusy] = useState(false);
  const act = useAction();
  // Checked here, so that a private key does not even leave the browser.
  const secret = key.includes("PRIVATE KEY");
  const confirmed = !me.has_password || password;

  async function save(next: string) {
    setBusy(true);
    const worked = await act(() => changeMyKey(next, password), next ? "Your SSH key is saved." : "Your SSH key is removed.");
    setBusy(false);
    if (worked) onClose();
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    save(key.trim());
  }

  return (
    <Modal
      opened
      centered
      size="lg"
      onClose={onClose}
      closeButtonProps={{ "aria-label": "Close" }}
      title={
        <Text fw={600} fz="lg">
          My SSH key
        </Text>
      }
    >
      <form onSubmit={submit}>
        <Stack>
          {now?.fingerprint && (
            <Text className="long">
              Your key now: <Code fz="sm">{now.fingerprint}</Code>
            </Text>
          )}
          <Text>You connect to devices with this key. Run these two commands on your own computer, in {system === "Windows" ? "PowerShell" : "a terminal"}:</Text>
          <SegmentedControl aria-label="Your computer" data={Object.keys(copyKey)} value={system} onChange={(v) => setSystem(v as System)} />
          <Command label="1. Make a key" command="ssh-keygen -t ed25519">
            Press Enter to accept the suggested file, then choose a passphrase. If it asks to overwrite, answer n: you already have a key.
          </Command>
          <Command label={system === "Linux" ? "2. Show the public key" : "2. Copy the public key"} command={copyKey[system]}>
            {system === "Linux" ? "Copy the whole line that it prints, and paste it below." : "It prints nothing: the key is copied. Paste it below."}
          </Command>
          <Textarea
            label={now?.fingerprint ? "New public key" : "Public key"}
            description="The key from step 2. It starts with ssh-ed25519"
            placeholder="ssh-ed25519 AAAA…"
            autosize
            minRows={2}
            maxRows={5}
            data-autofocus
            error={secret && "This is your private key. Never give it to anyone, this page included. Paste the file that ends in .pub."}
            value={key}
            onChange={(e) => setKey(e.currentTarget.value)}
          />
          {me.has_password ? (
            <>
              <input type="text" name="username" autoComplete="username" value={me.user} readOnly hidden />
              <PasswordInput
                label="Your password"
                description="To be sure that it is you"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.currentTarget.value)}
              />
            </>
          ) : (
            <Text size="sm" c="dimmed">
              This works for 10 minutes after you sign in. Later, sign out and in again first.
            </Text>
          )}
          {now?.fingerprint && <Alert color="orange">Sessions that you opened with the current key are closed when you replace or remove it.</Alert>}
          <Group justify="space-between">
            {now?.fingerprint ? (
              <Button variant="subtle" color="red" disabled={!confirmed || busy} onClick={() => save("")}>
                Remove my key
              </Button>
            ) : (
              <span />
            )}
            <Group>
              <Button variant="default" onClick={onClose}>
                Cancel
              </Button>
              <Button type="submit" loading={busy} disabled={!key.trim() || secret || !confirmed}>
                Save key
              </Button>
            </Group>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}
