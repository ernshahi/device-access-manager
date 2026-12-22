import { useCallback, useRef, useState } from "react";
import { getHistory, getLive, type PastSession } from "./api";
import { usePoll } from "./hooks";

/** Keeps the past sessions up to date. */
export function usePastSessions() {
  const [past, setPast] = useState<PastSession[] | null>(null);
  const version = useRef<number | null>(null);
  const get = useCallback(async () => {
    const live = await getLive();
    // The history is longer, so it is only fetched when it has changed.
    if (live.history_version !== version.current) {
      const history = await getHistory();
      setPast(history.sessions);
      version.current = history.version;
    }
    return live;
  }, []);
  const { failing } = usePoll(get, 1000);
  return { past, failing };
}
