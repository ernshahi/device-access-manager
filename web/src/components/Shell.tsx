import { Container, Tabs } from "@mantine/core";
import { IconCheckbox, IconHistory, IconKey, IconListDetails, IconRouter, IconServerCog, IconTerminal2, IconUsers, IconUsersGroup } from "@tabler/icons-react";
import { useState, type ComponentType } from "react";
import { signOut, type Me, type Role } from "../api";
import { useAction } from "../hooks";
import { ApprovalsPage } from "./ApprovalsPage";
import { ChangesPage } from "./ChangesPage";
import { DetailsProvider } from "./Details";
import { DevicesPage } from "./DevicesPage";
import { Header } from "./Header";
import { HistoryPage } from "./HistoryPage";
import { KeyWindow } from "./KeyWindow";
import { ManageDevicesPage } from "./ManageDevicesPage";
import { MyAccessPage } from "./MyAccessPage";
import { PasswordWindow } from "./PasswordForm";
import { PeoplePage } from "./PeoplePage";
import { SessionsPage } from "./SessionsPage";
import { TeamsPage } from "./TeamsPage";

const pages: { roles: Role[]; label: string; Icon: typeof IconKey; Page: ComponentType<{ me: Me }> }[] = [
  { roles: ["engineer"], label: "My access", Icon: IconKey, Page: MyAccessPage },
  { roles: ["approver"], label: "Approvals", Icon: IconCheckbox, Page: ApprovalsPage },
  { roles: ["operator"], label: "Connected", Icon: IconTerminal2, Page: SessionsPage },
  { roles: ["approver", "operator"], label: "Devices", Icon: IconRouter, Page: DevicesPage },
  { roles: ["operator"], label: "Past sessions", Icon: IconHistory, Page: HistoryPage },
  { roles: ["admin"], label: "People", Icon: IconUsers, Page: PeoplePage },
  { roles: ["admin", "team_admin"], label: "Teams", Icon: IconUsersGroup, Page: TeamsPage },
  { roles: ["admin", "team_admin"], label: "Manage devices", Icon: IconServerCog, Page: ManageDevicesPage },
  { roles: ["admin"], label: "Changes", Icon: IconListDetails, Page: ChangesPage },
];

/** The frame around the pages. Each role has its own pages. */
export function Shell({ me, onSignedOut }: { me: Me; onSignedOut: () => void }) {
  const mine = pages.filter((p) => p.roles.some((r) => me.roles.includes(r)));
  const [open, setOpen] = useState<string | null>(mine[0]?.label ?? null);
  const [changing, setChanging] = useState<"password" | "key" | null>(null);
  const act = useAction();
  const { Page } = mine.find((p) => p.label === open) ?? mine[0];

  async function leave() {
    if (await act(signOut, "You are signed out.")) onSignedOut();
  }

  return (
    <DetailsProvider allowed={me.roles.includes("approver") || me.roles.includes("operator")}>
      <Header me={me} onSignOut={leave} onChangePassword={() => setChanging("password")} onChangeKey={() => setChanging("key")} />
      {changing === "password" && <PasswordWindow me={me} onClose={() => setChanging(null)} onSignedOut={onSignedOut} />}
      {changing === "key" && <KeyWindow me={me} onClose={() => setChanging(null)} />}
      {mine.length > 1 && (
        <Container size="lg" pt="md">
          <Tabs value={open} onChange={setOpen}>
            <Tabs.List>
              {mine.map(({ label, Icon }) => (
                <Tabs.Tab key={label} value={label} leftSection={<Icon size={16} />}>
                  {label}
                </Tabs.Tab>
              ))}
            </Tabs.List>
          </Tabs>
        </Container>
      )}
      <Container component="main" size="lg" py="xl">
        <Page me={me} />
      </Container>
    </DetailsProvider>
  );
}
