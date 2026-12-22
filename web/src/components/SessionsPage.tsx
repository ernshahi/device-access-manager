import { Loader, Stack } from "@mantine/core";
import { useState } from "react";
import { endSession, getLive, removeAccess, type LiveSession } from "../api";
import { useAction, usePoll } from "../hooks";
import { EndSessionDialog } from "./EndSessionDialog";
import { LiveTable } from "./LiveTable";
import { PageTitle } from "./PageTitle";
import { Totals } from "./Totals";

/** For operators: who is connected now. */
export function SessionsPage() {
  const { data: live, failing } = usePoll(getLive, 1000);
  const [asking, setAsking] = useState<LiveSession | null>(null);
  const [ending, setEnding] = useState<number[]>([]);
  const act = useAction();

  async function end(s: LiveSession, alsoRemove: boolean) {
    setAsking(null);
    setEnding((ids) => [...ids, s.id]);
    const worked = alsoRemove
      ? await act(() => removeAccess(s.user, s.device), `You ended ${s.user}'s session and removed their access to ${s.device}.`)
      : await act(() => endSession(s.id), `You ended ${s.user}'s session on ${s.device}.`);
    if (!worked) setEnding((ids) => ids.filter((id) => id !== s.id));
  }

  return (
    <Stack gap="lg">
      <PageTitle failing={failing}>Connected now</PageTitle>
      {!live && !failing && <Loader aria-label="Loading" />}
      {live && (
        <>
          <Totals sessions={live.sessions} />
          <LiveTable sessions={live.sessions} now={live.now} ending={ending} onEnd={setAsking} />
        </>
      )}
      {asking && (
        <EndSessionDialog session={asking} onConfirm={(alsoRemove) => end(asking, alsoRemove)} onCancel={() => setAsking(null)} />
      )}
    </Stack>
  );
}
