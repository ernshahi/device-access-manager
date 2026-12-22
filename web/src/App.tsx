import { Center, Loader, Text } from "@mantine/core";
import { notifications } from "@mantine/notifications";
import { useCallback, useEffect, useState } from "react";
import { getMe, SignedOut, type Me } from "./api";
import { FirstPassword } from "./components/PasswordForm";
import { Shell } from "./components/Shell";
import { SignIn } from "./components/SignIn";
import { SignedOutContext } from "./hooks";

export function App() {
  const [me, setMe] = useState<Me | "unknown" | "nobody">("unknown");
  const [failing, setFailing] = useState(false);
  const onSignedOut = useCallback(() => {
    notifications.clean(); // the next person should not see them
    setMe("nobody");
  }, []);

  useEffect(() => {
    if (me !== "unknown") return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    async function ask() {
      try {
        const found = await getMe();
        if (!stopped) setMe(found);
        if (!stopped) setFailing(false);
      } catch (e) {
        if (stopped) return;
        if (e instanceof SignedOut) return setMe("nobody");
        setFailing(true);
        timer = setTimeout(ask, 1000);
      }
    }
    ask();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [me]);

  if (me === "nobody") return <SignIn onSignedIn={() => setMe("unknown")} />;
  if (me === "unknown") {
    return (
      <Center component="main" mih="100vh">
        {failing ? <Text>The gateway is not answering. Trying again…</Text> : <Loader aria-label="Loading" />}
      </Center>
    );
  }
  return (
    <SignedOutContext.Provider value={onSignedOut}>
      {me.must_change ? <FirstPassword me={me} onSignedOut={onSignedOut} /> : <Shell me={me} onSignedOut={onSignedOut} />}
    </SignedOutContext.Provider>
  );
}
