import { Badge, Button, Checkbox, Group, Loader, Modal, Paper, Stack, Text, TextInput } from "@mantine/core";
import { IconPlus } from "@tabler/icons-react";
import { useState, type FormEvent } from "react";
import { addTeam, changeTeam, getTeams, removeTeam, type Me, type Team } from "../api";
import { useAction, usePoll } from "../hooks";
import { Confirm } from "./Confirm";
import { Empty } from "./Empty";
import { MembersWindow } from "./MembersWindow";
import { PageTitle } from "./PageTitle";

/** The teams that own devices. Team admins see their own. */
export function TeamsPage({ me }: { me: Me }) {
  const { data, failing, refresh } = usePoll(getTeams, 5000);
  const [editing, setEditing] = useState<Team | "new" | null>(null);
  const [removing, setRemoving] = useState<Team | null>(null);
  const [showing, setShowing] = useState<string | null>(null); // whose members
  const everything = me.roles.includes("admin");
  const shown = data?.items.find((t) => t.name === showing);
  const act = useAction();

  async function remove(t: Team) {
    setRemoving(null);
    await act(() => removeTeam(t.name), `The team ${t.name} is removed.`);
    refresh();
  }

  return (
    <Stack gap="lg">
      <Group justify="space-between">
        <PageTitle failing={failing}>Teams</PageTitle>
        {everything && (
          <Button leftSection={<IconPlus size={18} />} onClick={() => setEditing("new")}>
            Add team
          </Button>
        )}
      </Group>
      <Text c="dimmed">The approvers in a team decide on access to the devices it owns. Its team admins manage those devices and who is in the team.</Text>
      {!data && !failing && <Loader aria-label="Loading" />}
      {data && !data.items.length && <Empty>There are no teams yet.</Empty>}
      {data?.items.map((t) => (
        <Paper key={t.name} withBorder p="md" component="article" aria-label={`Team ${t.name}`}>
          <Group justify="space-between" align="flex-start">
            <div style={{ flex: "1 1 260px", minWidth: 0 }}>
              <Group gap="sm">
                <Text fw={600} className="long">
                  {t.name}
                </Text>
                {t.all_devices && (
                  <Badge variant="light" color="orange" tt="none">
                    Covers all devices
                  </Badge>
                )}
              </Group>
              <Text className="long" mt={4}>
                {t.members.map((m) => (t.admins?.includes(m) ? `${m} (team admin)` : m)).join(", ") || "Nobody is in this team."}
              </Text>
              <Text c="dimmed" size="sm" mt={4}>
                Owns {t.devices === 1 ? "1 device" : `${t.devices} devices`}
              </Text>
            </div>
            <Group gap="xs">
              <Button size="xs" variant="default" aria-label={`Members of ${t.name}`} onClick={() => setShowing(t.name)}>
                Members
              </Button>
              {everything && (
                <>
                  <Button size="xs" variant="default" aria-label={`Change ${t.name}`} onClick={() => setEditing(t)}>
                    Change
                  </Button>
                  <Button size="xs" variant="light" color="red" aria-label={`Remove ${t.name}`} onClick={() => setRemoving(t)}>
                    Remove
                  </Button>
                </>
              )}
            </Group>
          </Group>
        </Paper>
      ))}
      {shown && <MembersWindow me={me} team={shown} onChanged={refresh} onClose={() => setShowing(null)} />}
      {editing && (
        <TeamForm
          team={editing === "new" ? null : editing}
          own={editing !== "new" && editing.members.includes(me.user)}
          onClose={() => setEditing(null)}
          onDone={() => {
            setEditing(null);
            refresh();
          }}
        />
      )}
      {removing && (
        <Confirm title={`Remove the team ${removing.name}?`} confirm="Remove team" onConfirm={() => remove(removing)} onCancel={() => setRemoving(null)}>
          <Text>
            {removing.devices > 0
              ? `${removing.devices === 1 ? "The device it owns" : `The ${removing.devices} devices it owns`} will have no owner. Only teams that cover all devices can then decide on access.`
              : "It owns no devices."}{" "}
            The people in it stay.
          </Text>
        </Confirm>
      )}
    </Stack>
  );
}

function TeamForm({ team, own, onClose, onDone }: { team: Team | null; own: boolean; onClose: () => void; onDone: () => void }) {
  const [name, setName] = useState(team?.name ?? "");
  const [all, setAll] = useState(team?.all_devices ?? false);
  const [busy, setBusy] = useState(false);
  const act = useAction();

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    const worked = await act(
      () => (team ? changeTeam(team.name, name, team.all_devices ?? false, all) : addTeam(name, all)),
      `The team ${name.trim()} is ${team ? "changed" : "added"}.`,
    );
    setBusy(false);
    if (worked) onDone();
  }

  return (
    <Modal
      opened
      centered
      onClose={onClose}
      closeButtonProps={{ "aria-label": "Close" }}
      title={
        <Text fw={600} fz="lg">
          {team ? `Change ${team.name}` : "Add a team"}
        </Text>
      }
    >
      <form onSubmit={submit}>
        <Stack>
          <TextInput label="Team name" autoComplete="off" maxLength={64} data-autofocus value={name} onChange={(e) => setName(e.currentTarget.value)} />
          <Checkbox
            label="Covers all devices"
            description={
              own
                ? "Another administrator has to change this, because you are in this team."
                : "Its approvers can decide on every device, for when the owners are away. Give this to few people."
            }
            disabled={own}
            checked={all}
            onChange={(e) => setAll(e.currentTarget.checked)}
          />
          <Group justify="flex-end">
            <Button variant="default" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" loading={busy} disabled={!name.trim()}>
              {team ? "Save" : "Add team"}
            </Button>
          </Group>
        </Stack>
      </form>
    </Modal>
  );
}
