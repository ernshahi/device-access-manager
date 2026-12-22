import { Loader, Stack, Text } from "@mantine/core";
import { useState } from "react";
import type { PastSession } from "../api";
import { usePastSessions } from "../usePastSessions";
import { HistoryTable } from "./HistoryTable";
import { PageTitle } from "./PageTitle";
import { Player } from "./Player";

/** For operators: sessions that have ended, and their recordings. */
export function HistoryPage() {
  const { past, failing } = usePastSessions();
  const [playing, setPlaying] = useState<PastSession | null>(null);
  return (
    <Stack gap="lg">
      <PageTitle failing={failing}>Past sessions</PageTitle>
      <Text c="dimmed">The latest 200, newest first. Press Play to see what was done.</Text>
      {!past && !failing && <Loader aria-label="Loading" />}
      {past && <HistoryTable sessions={past} onPlay={setPlaying} />}
      {playing && <Player session={playing} onClose={() => setPlaying(null)} />}
    </Stack>
  );
}
