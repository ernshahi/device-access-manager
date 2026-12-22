import { Button, Group, Modal, PasswordInput, Select, Stack, Text, Textarea, TextInput } from "@mantine/core";
import { useState, type FormEvent } from "react";
import { addDevice, changeDevice, getTeams, type DeviceDetails, type ManagedDevice } from "../api";
import { useAction, usePoll } from "../hooks";

interface Props {
  everything: boolean; // false for a team admin, who cannot choose any owner
  device: ManagedDevice | null; // null adds one
  onClose: () => void;
  onDone: () => void;
}

const nothing: DeviceDetails = { vendor: "", site: "", owner: "", address: "", username: "", host_key: "" };

/** Adds or changes a device. */
export function DeviceForm({ everything, device, onClose, onDone }: Props) {
  const { data: teams } = usePoll(getTeams, 60_000);
  const [before] = useState<DeviceDetails>(() => {
    const { vendor, site, owner, address, username, host_key } = device ?? nothing;
    return { vendor, site, owner, address, username, host_key };
  });
  const [name, setName] = useState(device?.name ?? "");
  const [details, setDetails] = useState(before);
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const act = useAction();
  const onlyTeam = !everything && !device && teams?.items.length === 1 ? teams.items[0].name : "";
  const owner = details.owner || onlyTeam;

  const set = (part: Partial<DeviceDetails>) => setDetails((d) => ({ ...d, ...part }));
  const moved = (["address", "username", "host_key"] as const).some((k) => details[k].trim() !== before[k].trim());
  const complete = name.trim() && details.address.trim() && details.username.trim() && details.host_key.trim() && (everything || owner) && (password || !moved);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    const worked = await act(
      () => (device ? changeDevice(device.name, before, details, password) : addDevice(name, { ...details, owner }, password)),
      device ? `${device.name} is changed.` : `${name.trim()} is added.`,
    );
    setBusy(false);
    if (worked) onDone();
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
          {device ? `Change ${device.name}` : "Add a device"}
        </Text>
      }
    >
      <form onSubmit={submit} autoComplete="off">
        <Stack>
          {!device && (
            <TextInput
              label="Name"
              description="Engineers connect with it, and it cannot be changed later. No spaces."
              autoCapitalize="none"
              data-autofocus
              value={name}
              onChange={(e) => setName(e.currentTarget.value)}
            />
          )}
          <Select
            label="Owner"
            description={everything || !device ? "The team that decides who gets access" : "Only an administrator can change this"}
            placeholder={everything ? "No owner" : "Choose your team"}
            clearable={everything}
            disabled={!everything && device !== null}
            searchable
            nothingFoundMessage="No team has this name"
            data={[...new Set([...(teams?.items ?? []).map((t) => t.name), ...(owner ? [owner] : [])])]}
            value={owner || null}
            onChange={(owner) => set({ owner: owner ?? "" })}
          />
          <Group grow align="flex-start">
            <TextInput label="Site (optional)" value={details.site} onChange={(e) => set({ site: e.currentTarget.value })} />
            <TextInput label="Vendor (optional)" value={details.vendor} onChange={(e) => set({ vendor: e.currentTarget.value })} />
          </Group>
          <Group grow align="flex-start">
            <TextInput
              label="Address"
              description="Port 22, unless you add another"
              placeholder="192.0.2.1"
              value={details.address}
              onChange={(e) => set({ address: e.currentTarget.value })}
            />
            <TextInput
              label="Account"
              description="The gateway logs in with it"
              autoCapitalize="none"
              autoComplete="off"
              value={details.username}
              onChange={(e) => set({ username: e.currentTarget.value })}
            />
          </Group>
          <Textarea
            label="Host key"
            description="How the gateway recognizes the device: its public key, or the line that ssh-keyscan prints"
            autosize
            minRows={2}
            maxRows={5}
            value={details.host_key}
            onChange={(e) => set({ host_key: e.currentTarget.value })}
          />
          <PasswordInput
            label="Device password"
            description={
              !device
                ? "Kept encrypted, and never shown again"
                : moved
                  ? "Needed again, because the address, account or host key is different"
                  : "Leave empty to keep the current one"
            }
            autoComplete="new-password"
            value={password}
            onChange={(e) => setPassword(e.currentTarget.value)}
          />
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" loading={busy} disabled={!complete}>
              {device ? "Save" : "Add device"}
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}
