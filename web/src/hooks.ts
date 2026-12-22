import { notifications } from "@mantine/notifications";
import { createContext, useCallback, useContext, useEffect, useState } from "react";
import { Refused, SignedOut } from "./api";

/** Called when the backend says nobody is signed in any more. */
export const SignedOutContext = createContext<() => void>(() => {});

/** Asks again and again. "get" must stay the same between renders. */
export function usePoll<T>(get: () => Promise<T>, every: number) {
  const onSignedOut = useContext(SignedOutContext);
  const [data, setData] = useState<T | null>(null);
  const [failing, setFailing] = useState(false);
  const [round, setRound] = useState(0);

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    async function ask() {
      try {
        const next = await get();
        if (stopped) return;
        setData(next);
        setFailing(false);
      } catch (e) {
        if (stopped) return;
        if (e instanceof SignedOut) return onSignedOut();
        setFailing(true);
      }
      timer = setTimeout(ask, every);
    }
    ask();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [get, every, onSignedOut, round]);

  /** Asks now, for example after a change. */
  const refresh = useCallback(() => setRound((n) => n + 1), []);
  return { data, failing, refresh };
}

/** Runs something the person asked for and says how it went; without "done", only if it failed. Resolves to whether it worked. */
export function useAction() {
  const onSignedOut = useContext(SignedOutContext);
  return useCallback(
    async (action: () => Promise<void>, done?: string): Promise<boolean> => {
      try {
        await action();
        if (done) notifications.show({ message: done, color: "teal" });
        return true;
      } catch (e) {
        if (e instanceof SignedOut) {
          onSignedOut();
          return false;
        }
        const message = e instanceof Refused ? e.message : "The gateway is not answering. Try again in a moment.";
        notifications.show({ message, color: "red", autoClose: 10_000 });
        return false;
      }
    },
    [onSignedOut],
  );
}
