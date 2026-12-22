import { Alert, Badge, Button, Code, Group, Loader, Paper, Select, SimpleGrid, Stack, Text, Textarea, Title } from "@mantine/core";
import { useDebouncedValue } from "@mantine/hooks";
import { useCallback, useState, type FormEvent } from "react";
import { cancelRequest, createRequest, getDevices, getMyKey, getMyRequests, type AccessRequest, type Me } from "../api";
import { between, duration, minutes, statuses, when } from "../format";
import { useAction, usePoll } from "../hooks";
import { Empty } from "./Empty";
import { KeyWindow } from "./KeyWindow";
import { PageTitle } from "./PageTitle";
import { TerminalWindow } from "./TerminalWindow";

const times = [15, 30, 60, 120, 240, 480].map((n) => ({ value: String(n), label: minutes(n) }));

/** For engineers: ask for access and follow the answer. */
export function MyAccessPage({ me }: { me: Me }) {
  const [search, setSearch] = useState("");
  const [find] = useDebouncedValue(search, 200);
  const get = useCallback(() => getDevices(find), [find]);
  const { data: devices } = usePoll(get, 60_000); // only the first ones that match
  const { data, failing, refresh } = usePoll(getMyRequests, 2000);
  const key = usePoll(getMyKey, 5000);
  const [addingKey, setAddingKey] = useState(false);
  const [terminal, setTerminal] = useState<string | null>(null); // the device it is on
  const [device, setDevice] = useState<string | null>(null);
  const [time, setTime] = useState<string | null>("30");
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const act = useAction();

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!device || !time) return;
    setBusy(true);
    if (await act(() => createRequest({ device, minutes: Number(time), reason }), `You asked for access to ${device}.`)) {
      setDevice(null);
      setSearch("");
      setReason("");
    }
    setBusy(false);
    refresh();
  }

  async function cancel(r: AccessRequest) {
    await act(() => cancelRequest(r.id), `You cancelled your request for ${r.device}.`);
    refresh();
  }

  const open = data?.items.find((r) => r.device === terminal && r.status === "active");

  return (
    <Stack gap="lg">
      {terminal && (
        <TerminalWindow
          device={terminal}
          left={data && open?.ends ? between(data.now, open.ends) : null}
          onClose={() => {
            setTerminal(null);
            refresh();
          }}
        />
      )}
      <PageTitle failing={failing}>Ask for access</PageTitle>
      {key.data?.fingerprint === "" && (
        <Alert title="You have no SSH key yet">
          <Group justify="space-between">
            <Text size="sm">You can connect here on the page without one. You need it only to connect from your own terminal.</Text>
            <Button size="xs" onClick={() => setAddingKey(true)}>
              Add my key
            </Button>
          </Group>
        </Alert>
      )}
      {addingKey && (
        <KeyWindow
          me={me}
          onClose={() => {
            setAddingKey(false);
            key.refresh();
          }}
        />
      )}
      <Paper withBorder p="lg">
        <form onSubmit={submit}>
          <Stack>
            <SimpleGrid cols={{ base: 1, xs: 2 }}>
              <Select
                label="Device"
                placeholder="Choose a device"
                searchable
                nothingFoundMessage="No device matches"
                description="Type a part of its name, site, vendor or owner"
                data={[...new Set([...(device ? [device] : []), ...(devices?.items ?? []).map((d) => d.name)])]}
                filter={({ options }) => options} // the gateway has searched already
                searchValue={search}
                onSearchChange={setSearch}
                renderOption={({ option }) => [option.value, devices?.items.find((d) => d.name === option.value)?.site].filter(Boolean).join(", ")}
                value={device}
                onChange={setDevice}
              />
              <Select label="For how long" description="From the moment it is approved" data={times} value={time} onChange={setTime} allowDeselect={false} />
            </SimpleGrid>
            <Textarea
              label="Reason"
              placeholder="For example: replace a faulty line card, ticket 1234"
              autosize
              minRows={2}
              maxLength={500}
              value={reason}
              onChange={(e) => setReason(e.currentTarget.value)}
            />
            <Group justify="flex-end">
              <Button type="submit" loading={busy} disabled={!device || !reason.trim()}>
                Send request
              </Button>
            </Group>
          </Stack>
        </form>
      </Paper>

      <Title order={2} size="h3">
        My requests
      </Title>
      {!data && !failing && <Loader aria-label="Loading" />}
      {data && !data.items.length && <Empty>You have not asked for access yet.</Empty>}
      {data?.items.map((r) => {
        const s = statuses[r.status];
        return (
          <Paper key={r.id} withBorder p="md" component="article" aria-label={`Request for ${r.device}`}>
            <Group justify="space-between" align="flex-start">
              <div style={{ flex: "1 1 260px", minWidth: 0 }}>
                <Text>
                  <b>{r.device}</b> for {minutes(r.minutes)}
                </Text>
                <Text className="long">{r.reason}</Text>
                {r.status === "active" && r.ends && (
                  <Text mt={4}>
                    Ends in <b className="time">{duration(between(data.now, r.ends))}</b>. You can also connect over SSH as{" "}
                    <Code fz="sm">{`${me.user}@${r.device}`}</Code>.
                  </Text>
                )}
                {r.status === "pending" && r.owner && <Text mt={4}>{r.owner} owns this device and decides.</Text>}
                {r.note && (
                  <Text className="long" mt={4}>
                    Note from {r.decided_by}: {r.note}
                  </Text>
                )}
                <Text c="dimmed" size="sm" mt={4}>
                  Asked {when(r.created)}
                  {r.status === "denied" && `, denied by ${r.decided_by}`}
                  {(r.status === "active" || r.status === "ended" || r.status === "removed") && `, approved by ${r.decided_by}`}
                  {r.status === "removed" && `, removed by ${r.removed_by}`}
                </Text>
              </div>
              <Group gap="xs">
                <Badge variant="light" size="lg" tt="none" color={s.color}>
                  {s.label}
                </Badge>
                {r.status === "active" && (
                  <Button size="xs" aria-label={`Connect to ${r.device}`} onClick={() => setTerminal(r.device)}>
                    Connect
                  </Button>
                )}
                {r.status === "pending" && (
                  <Button size="xs" variant="default" aria-label={`Cancel the request for ${r.device}`} onClick={() => cancel(r)}>
                    Cancel
                  </Button>
                )}
              </Group>
            </Group>
          </Paper>
        );
      })}
    </Stack>
  );
}
