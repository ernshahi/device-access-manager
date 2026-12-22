import { Alert, Button, Center, Divider, Paper, PasswordInput, Stack, Text, TextInput, ThemeIcon, Title } from "@mantine/core";
import { IconAlertCircle, IconShieldLock } from "@tabler/icons-react";
import { useEffect, useState, type FormEvent } from "react";
import { getCompany, Refused, signIn } from "../api";

// What went wrong at company sign-in. The gateway's log has the details.
const problems: Record<string, string> = {
  "no-role": "Your company account works, but you have not been given a role here yet.",
  unavailable: "The company sign-in is not answering. Try again in a moment.",
  again: "That took too long, or it began in another browser. Try again.",
  failed: "Company sign-in did not work. Try again.",
};

/** Takes the problem out of the address, so that it is only shown once. */
function takeProblem(): string | null {
  const code = new URLSearchParams(window.location.search).get("sign-in");
  return code === null ? null : (problems[code] ?? problems.failed);
}

export function SignIn({ onSignedIn }: { onSignedIn: () => void }) {
  const [problem, setProblem] = useState(takeProblem);
  const [company, setCompany] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (window.location.search) window.history.replaceState(null, "", "/");
    getCompany().then(setCompany, () => {}); // the password still works without it
  }, []);

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = new FormData(e.currentTarget);
    setBusy(true);
    try {
      await signIn(String(form.get("user")), String(form.get("password")));
      onSignedIn();
    } catch (e) {
      setProblem(e instanceof Refused ? e.message : "The gateway is not answering. Try again in a moment.");
      setBusy(false);
    }
  }

  return (
    <Center component="main" mih="100vh" p="md">
      <Paper withBorder shadow="sm" p="xl" w="100%" maw={380}>
        <form onSubmit={submit}>
          <Stack>
            <ThemeIcon size={44} variant="light">
              <IconShieldLock />
            </ThemeIcon>
            <div>
              <Title order={1} size="h2">
                Sign in
              </Title>
              <Text c="dimmed">To ask for access, approve it or see who is connected.</Text>
            </div>
            {problem && (
              <Alert color="red" icon={<IconAlertCircle />}>
                {problem}
              </Alert>
            )}
            {company && (
              <>
                <Button component="a" href="/api/company/start">
                  Sign in with {company}
                </Button>
                <Divider label="or with a password" />
              </>
            )}
            <TextInput name="user" label="Name" autoComplete="username" autoCapitalize="none" required withAsterisk={false} autoFocus />
            <PasswordInput name="password" label="Password" autoComplete="current-password" required withAsterisk={false} />
            <Button type="submit" variant={company ? "default" : "filled"} loading={busy}>
              Sign in
            </Button>
          </Stack>
        </form>
      </Paper>
    </Center>
  );
}
