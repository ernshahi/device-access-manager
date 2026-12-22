import { Button, Group, Loader, Modal, Paper, Stack, Text, Textarea } from "@mantine/core";
import { useState } from "react";
import { approve, deny, getPending, type AccessRequest, type Me } from "../api";
import { between, duration, minutes } from "../format";
import { useAction, usePoll } from "../hooks";
import { DeviceLink, PersonLink } from "./Details";
import { Empty } from "./Empty";
import { PageTitle } from "./PageTitle";

/** For approvers: requests waiting for a decision, for devices they may decide on. */
export function ApprovalsPage({ me }: { me: Me }) {
  const { data, failing, refresh } = usePoll(getPending, 2000);
  const [denying, setDenying] = useState<AccessRequest | null>(null);
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState<number | null>(null);
  const act = useAction();

  async function decide(r: AccessRequest, action: () => Promise<void>, done: string) {
    setBusy(r.id);
    await act(action, done);
    setBusy(null);
    refresh();
  }

  return (
    <Stack gap="lg">
      <PageTitle failing={failing}>Waiting for approval</PageTitle>
      {!data && !failing && <Loader aria-label="Loading" />}
      {data && !data.items.length && <Empty>No requests are waiting for your team.</Empty>}
      {data?.items.map((r) => (
        <Paper key={r.id} withBorder p="md" component="article" aria-label={`Request from ${r.requester} for ${r.device}`}>
          <Group justify="space-between" align="flex-start">
            <div style={{ flex: "1 1 260px", minWidth: 0 }}>
              <Text>
                <PersonLink name={r.requester} /> asks for <DeviceLink name={r.device} /> for <b>{minutes(r.minutes)}</b>
              </Text>
              <Text className="long" mt={4}>
                {r.reason}
              </Text>
              <Text c="dimmed" size="sm" mt={4}>
                Asked {duration(between(r.created, data.now))} ago
              </Text>
              {!r.owns && (
                <Text c="orange" size="sm" mt={4}>
                  {r.owner ? `${r.owner} owns this device.` : "This device has no owner."} You can decide because your team covers all devices.
                </Text>
              )}
            </div>
            {r.requester === me.user ? (
              <Text c="dimmed">Someone else must decide on your request.</Text>
            ) : (
              <Group gap="xs">
                <Button
                  variant="default"
                  disabled={busy === r.id}
                  onClick={() => {
                    setNote("");
                    setDenying(r);
                  }}
                >
                  Deny
                </Button>
                <Button
                  loading={busy === r.id}
                  onClick={() => decide(r, () => approve(r.id), `${r.requester} can use ${r.device} for ${minutes(r.minutes)}.`)}
                >
                  Approve
                </Button>
              </Group>
            )}
          </Group>
        </Paper>
      ))}
      {denying && (
        <Modal
          opened
          centered
          onClose={() => setDenying(null)}
          withCloseButton={false}
          title={
            <Text fw={600} fz="lg">
              Deny {denying.requester}'s request for {denying.device}?
            </Text>
          }
        >
          <Textarea
            label="Note to them (optional)"
            autosize
            minRows={2}
            maxLength={500}
            data-autofocus
            value={note}
            onChange={(e) => setNote(e.currentTarget.value)}
          />
          <Group justify="flex-end" mt="lg">
            <Button variant="default" onClick={() => setDenying(null)}>
              Cancel
            </Button>
            <Button
              color="red"
              onClick={() => {
                setDenying(null);
                decide(denying, () => deny(denying.id, note), `You denied ${denying.requester}'s request.`);
              }}
            >
              Deny request
            </Button>
          </Group>
        </Modal>
      )}
    </Stack>
  );
}
