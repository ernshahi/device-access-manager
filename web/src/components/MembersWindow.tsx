import { Badge, Button, Group, Modal, Select, Stack, Text } from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { useCallback, useState } from "react";
import { addMember, findCandidates, removeMember, setTeamAdmin, type Me, type Team } from "../api";
import { useAction, usePoll } from "../hooks";

interface Props {
  me: Me;
  team: Team;
  onChanged: () => void;
  onClose: () => void;
}

/** Who is in a team. Administrators also choose its admins here. */
export function MembersWindow({ me, team, onChanged, onClose }: Props) {
  const everything = me.roles.includes("admin");
  const [search, setSearch] = useState("");
  const [find] = useDebouncedValue(search, 200);
  const get = useCallback(() => findCandidates(find), [find]);
  const { data: found } = usePoll(get, 60_000);
  const [chosen, setChosen] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const act = useAction();
  const candidates = (found?.items ?? []).filter((p) => p.name !== me.user && !team.members.includes(p.name));
  // Its approvers decide on the devices of other teams too.
  const locked = !everything && team.all_devices;

  async function run(action: () => Promise<void>, done: string) {
    setBusy(true);
    const worked = await act(action, done);
    setBusy(false);
    onChanged();
    return worked;
  }

  async function add(name: string) {
    if (await run(() => addMember(team.name, name), `${name} is in the team ${team.name}.`)) {
      setChosen(null);
      setSearch("");
    }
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
          Members of {team.name}
        </Text>
      }
    >
      <Stack>
        <Text c="dimmed" size="sm">
          Team admins manage the team's devices and members. Approvers in the team decide on access to its devices.
        </Text>
        {locked ? (
          <Text>This team covers all devices, so an administrator has to change who is in it.</Text>
        ) : (
          <Group align="flex-end">
            <Select
              flex={1}
              label="Add someone"
              placeholder="Type a name"
              searchable
              nothingFoundMessage="Nobody else matches"
              data={[...new Set([...(chosen ? [chosen] : []), ...candidates.map((p) => p.name)])]}
              filter={({ options }) => options} // the gateway has searched already
              searchValue={search}
              onSearchChange={setSearch}
              renderOption={({ option }) => [option.value, candidates.find((p) => p.name === option.value)?.roles.join(", ")].filter(Boolean).join(": ")}
              value={chosen}
              onChange={setChosen}
            />
            <Button disabled={!chosen || busy} onClick={() => chosen && add(chosen)}>
              Add
            </Button>
          </Group>
        )}
        {!team.members.length && <Text>Nobody is in this team.</Text>}
        {team.members.map((name) => {
          const admin = team.admins?.includes(name) ?? false;
          return (
            <Group key={name} justify="space-between">
              <Group gap="xs">
                <Text fw={600}>{name}</Text>
                {admin && (
                  <Badge variant="light" tt="none">
                    Team admin
                  </Badge>
                )}
              </Group>
              {name === me.user ? (
                <Text size="sm" c="dimmed">
                  You. {everything ? "Another administrator" : "An administrator"} has to change this.
                </Text>
              ) : (
                <Group gap="xs">
                  {everything && (
                    <Button
                      size="xs"
                      variant="default"
                      disabled={busy}
                      aria-label={admin ? `Stop ${name} from being a team admin` : `Make ${name} a team admin`}
                      onClick={() => run(() => setTeamAdmin(team.name, name, !admin), admin ? `${name} is no longer a team admin.` : `${name} is now an admin of ${team.name}.`)}
                    >
                      {admin ? "Not team admin" : "Make team admin"}
                    </Button>
                  )}
                  {!locked && (everything || !admin) && (
                    <Button
                      size="xs"
                      variant="light"
                      color="red"
                      disabled={busy}
                      aria-label={`Take ${name} out of the team`}
                      onClick={() => run(() => removeMember(team.name, name), `${name} is not in the team ${team.name} any more.`)}
                    >
                      Remove
                    </Button>
                  )}
                </Group>
              )}
            </Group>
          );
        })}
      </Stack>
    </Modal>
  );
}
