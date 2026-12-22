import { MantineProvider } from "@mantine/core";
import { Notifications, notifications } from "@mantine/notifications";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "./App";
import type { AccessRequest, Given, Grant, LiveSession, Me, PastSession, Person } from "./api";
import { duration, minutes, whyEnded } from "./format";

const now = "2026-01-01T10:01:30Z";
const session = (id: number, user: string, device: string): LiveSession => ({
  id, user, device, vendor: "", site: "north", from: "127.0.0.1:1",
  started: "2026-01-01T10:00:00Z", access_ends: "2026-01-01T10:05:00Z", recording: `${id}.cast`,
});
const request = (id: number, requester: string, more: Partial<AccessRequest> = {}): AccessRequest => ({
  id, requester, device: "router1", minutes: 60, reason: "replace a card", created: "2026-01-01T10:00:00Z", status: "pending", ...more,
});

const start = () =>
  render(
    <MantineProvider env="test">
      <Notifications />
      <App />
    </MantineProvider>,
  );
const slow = { timeout: 4000 };

const played = vi.hoisted(() => vi.fn());
vi.mock("asciinema-player", () => ({
  create: (source: { data: string }) => {
    played(source.data);
    return { dispose: () => {} };
  },
}));

const screenOf = vi.hoisted(() => ({ written: "", type: (_: string) => {} }));
vi.mock("@xterm/xterm", () => ({
  Terminal: class {
    cols = 80;
    rows = 24;
    loadAddon() {}
    open() {}
    focus() {}
    dispose() {}
    onResize() {}
    onData(f: (text: string) => void) {
      screenOf.type = f;
    }
    write(data: string | Uint8Array) {
      screenOf.written += typeof data === "string" ? data : new TextDecoder().decode(data);
    }
  },
}));
vi.mock("@xterm/addon-fit", () => ({ FitAddon: class { fit() {} } }));

// A small stand-in for the Go backend.
let me: Me;
let signedIn: boolean, down: boolean, company: string;
let live: LiveSession[], past: PastSession[], requests: AccessRequest[], access: Grant[], given: Given[];
let sent: [string, unknown][];
let people: Person[];
let deviceOff: boolean;
let myKey: string;
let teamAdmins: string[];

beforeEach(() => {
  me = { user: "olivia", roles: ["operator"] };
  signedIn = true;
  down = false;
  company = "";
  played.mockClear();
  live = [session(1, "alice", "router1"), session(2, "bob", "router1")];
  past = [];
  requests = [];
  access = [];
  given = [];
  sent = [];
  deviceOff = false;
  myKey = "";
  teamAdmins = ["tina"];
  const person = (name: string, more: Partial<Person> = {}): Person => ({
    name, roles: ["engineer"], teams: ["North"], authorized_key: "", company_id: "", has_password: true, password_expires: null, turned_off: null, ...more,
  });
  people = [person("ada", { roles: ["admin"], teams: [] }), person("alice")];
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (down) throw new TypeError("failed");
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
    const list = (items: unknown[]) => json({ now, items });
    const ok = () => new Response(null, { status: 204 });
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    if (path === "/api/login") {
      signedIn = body.password === "right";
      return signedIn ? ok() : json({ error: "That name and password do not match." }, 401);
    }
    if (path === "/api/sign-in-options") return json({ company });
    if (!signedIn) return json({ error: "Sign in first." }, 401);
    if (init?.method === "POST") sent.push([path, body]);
    if (path === "/api/logout") {
      signedIn = false;
      return ok();
    }
    if (path === "/api/me") return json(me);
    if (path === "/api/sessions") return json({ now, sessions: live, history_version: past.length });
    if (path === "/api/history") return json({ version: past.length, sessions: past });
    if (path === "/api/recordings/5.cast") return new Response('{"version":2}\n[0,"o","hello"]\n[1,"o","cut o');
    if (path.startsWith("/api/recordings/")) return json({ error: "The recording file is missing." }, 404);
    if (path.startsWith("/api/access/devices?find=")) {
      const all = ["router1", "router2"].map((name) => ({ name, vendor: "Cisco", site: "north", owner: name === "router1" ? "North" : "", access: name === "router1" ? 2 : 0, connected: 0 }));
      const items = all.filter((d) => d.name.includes(path.split("=")[1]));
      return json({ total: items.length, items });
    }
    if (path.startsWith("/api/admin/people?find=")) {
      const items = people.filter((p) => p.name.includes(path.split("=")[1]));
      return json({ total: items.length, items });
    }
    if (path === "/api/admin/people") {
      if (people.some((p) => p.name === body.name)) return json({ error: "This name is already used." }, 409);
      people = [...people, { ...people[1], ...body, has_password: body.password }];
      return json({ password: body.password ? "FIRST-PASSWORD" : "" });
    }
    if (path === "/api/admin/people/alice/password") return json({ password: "NEW-PASSWORD" });
    if (path === "/api/admin/people/alice/turn-off" || path === "/api/admin/people/alice/turn-on") {
      people = people.map((p) => (p.name === "alice" ? { ...p, turned_off: path.endsWith("off") ? now : null } : p));
      return ok();
    }
    if (path === "/api/admin/teams" && !body) return list([{ name: "North", members: ["alice", "tina"], admins: teamAdmins, all_devices: false, devices: 2 }]);
    if (path === "/api/admin/teams/set-admin") {
      teamAdmins = body.admin ? [...teamAdmins, body.name] : teamAdmins.filter((n) => n !== body.name);
      return ok();
    }
    if (path.startsWith("/api/admin/teams/candidates?find=")) return list([{ name: "alice", roles: ["engineer"] }, { name: "sam", roles: ["approver"] }]);
    if (path.startsWith("/api/admin/devices?find=")) {
      const one = { name: "router1", vendor: "Cisco", site: "north", owner: "North", address: "192.0.2.1:22", username: "gw", host_key: "ssh-ed25519 AAAA", turned_off: deviceOff ? now : null };
      return json({ total: 1, items: [one] });
    }
    if (path.startsWith("/api/admin/devices/router1/turn-")) {
      deviceOff = path.endsWith("off");
      return ok();
    }
    if (path === "/api/admin/import-devices" && body.check) {
      const wrong = body.csv.includes("typo") ? [{ line: 2, text: "There is no team." }] : [];
      return json({ added: 3, changed: 1, unchanged: 0, wrong: wrong.length, problems: wrong });
    }
    if (path.startsWith("/api/admin/changes?find=")) {
      return list([{ id: 1, at: now, by: "ada", action: "person_changed", subject: "alice", fields: [{ name: "Roles", from: "engineer", to: "operator" }] }]);
    }
    if (path.startsWith("/api/admin/")) return ok();
    if (path === "/api/my-key") {
      if (!body) return json({ fingerprint: myKey });
      if (body.password !== "right") return json({ error: "The current password is not right." }, 400);
      myKey = body.key && "SHA256:abc";
      return ok();
    }
    if (path === "/api/password") {
      if (body.current !== "given") return json({ error: "The current password is not right." }, 400);
      signedIn = false;
      return ok();
    }
    if (path === "/api/access/remove") {
      access = [];
      live = live.filter((s) => s.user !== body.user || s.device !== body.device);
      return ok();
    }
    if (path.startsWith("/api/devices?find=")) {
      const items = ["router1", "router2"].filter((name) => name.includes(path.split("=")[1])).map((name) => ({ name, vendor: "Cisco", site: "north", owner: "North" }));
      return json({ total: items.length, items });
    }
    if (path === "/api/requests/mine") return list(requests.map((r) => ({ ...r, owner: "North" })));
    if (path === "/api/requests/pending") return list(requests.filter((r) => r.status === "pending").map((r) => ({ ...r, owner: "North", owns: me.user !== "sam" })));
    if (path === "/api/requests") {
      requests = [request(9, me.user, body), ...requests];
      return ok();
    }
    if (path === "/api/people/alice") return json({ now, user: "alice", roles: ["engineer"], live: live.slice(0, 1), access, given, past: [] });
    if (path === "/api/devices/router1") {
      return json({ now, device: { name: "router1", vendor: "Cisco", site: "north", owner: "North", address: "192.0.2.1:22" }, owners: ["paul"], live, access, given, past: [] });
    }
    const [, what, id, action] = path.match(/^\/api\/(\w+)\/(\d+)\/(\w+)$/) ?? [];
    if (what === "requests") {
      const status = ({ approve: "active", deny: "denied", cancel: "cancelled" } as const)[action];
      requests = requests.map((r) => (r.id === Number(id) ? { ...r, status: status! } : r));
      return ok();
    }
    const s = live.find((s) => s.id === Number(id));
    if (!s) return json({ error: "This was not found." }, 404);
    live = live.filter((o) => o !== s);
    past = [{ ...s, ended: "2026-01-01T10:02:00Z", reason: "operator_ended", ended_by: "olivia" }, ...past];
    return ok();
  });
});
afterEach(() => {
  notifications.clean();
  cleanup();
  vi.unstubAllGlobals();
});

test("signs in after a wrong password, then out", async () => {
  signedIn = false;
  start();
  const enter = async (password: string) => {
    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "olivia" } });
    fireEvent.change(screen.getByLabelText("Password"), { target: { value: password } });
    fireEvent.submit(screen.getByLabelText("Password").closest("form")!);
  };
  await enter("wrong");
  expect((await screen.findByRole("alert")).textContent).toContain("do not match");
  await enter("right");
  await screen.findByText("Connected now");
  fireEvent.click(screen.getByLabelText("Account menu for olivia"));
  await screen.findByText("operator");
  fireEvent.click(screen.getByText("Sign out"));
  await screen.findByLabelText("Password");
  await waitFor(() => expect(screen.queryByText("You are signed out.")).toBeNull());
});

test("changes the theme from the account menu", async () => {
  start();
  fireEvent.click(await screen.findByLabelText("Account menu for olivia"));
  fireEvent.click(await screen.findByLabelText("Dark"));
  await waitFor(() => expect(document.documentElement.getAttribute("data-mantine-color-scheme")).toBe("dark"));
});

test("shows live sessions, totals and times", async () => {
  start();
  const row = (await screen.findByText("alice")).closest("tr")!;
  expect(within(row).getByText("1m 30s")).toBeTruthy();
  expect(within(row).getByText("3m 30s")).toBeTruthy();
  expect(screen.getByText("People").parentElement!.textContent).toBe("People2");
  expect(screen.getByText("Devices in use").parentElement!.textContent).toBe("Devices in use1");
  expect(screen.queryByText("No sessions have ended yet.")).toBeNull(); // past sessions have their own page
  fireEvent.click(screen.getByRole("tab", { name: "Past sessions" }));
  await screen.findByText("No sessions have ended yet.");
  expect(screen.queryByText("alice")).toBeNull();
});

test("ends only the chosen session, and only after confirming", async () => {
  start();
  const button = await screen.findByLabelText("End alice's session on router1");
  fireEvent.click(button);
  fireEvent.click(screen.getByText("Cancel"));
  await waitFor(() => expect(screen.queryByText("End session")).toBeNull());
  expect(sent).toEqual([]);

  fireEvent.click(button);
  fireEvent.click(screen.getByText("End session"));
  await screen.findByText("You ended alice's session on router1.");
  await waitFor(() => expect(screen.queryByLabelText("End alice's session on router1")).toBeNull(), slow);
  expect(screen.getByLabelText("End bob's session on router1")).toBeTruthy();
  expect(sent).toEqual([["/api/sessions/1/end", {}]]);
  fireEvent.click(screen.getByRole("tab", { name: "Past sessions" }));
  await screen.findByText("Ended by olivia");
});

test("can remove access while ending a session", async () => {
  start();
  fireEvent.click(await screen.findByLabelText("End alice's session on router1"));
  fireEvent.click(screen.getByLabelText("Also remove their access to router1"));
  fireEvent.click(screen.getByText("End session"));
  await screen.findByText("You ended alice's session and removed their access to router1.");
  expect(sent).toEqual([["/api/access/remove", { user: "alice", device: "router1" }]]);
});

test("warns when the gateway stops answering, and recovers", async () => {
  start();
  await screen.findByText("alice");
  down = true;
  await screen.findByText(/may be out of date/, undefined, slow);
  expect(screen.getByText("alice")).toBeTruthy();
  down = false;
  await screen.findByText("Live", undefined, slow);
});

test("goes to sign-in when the person is signed out elsewhere", async () => {
  start();
  await screen.findByText("alice");
  signedIn = false;
  await screen.findByLabelText("Password", undefined, slow);
  await waitFor(() => expect(screen.queryByText("alice")).toBeNull());
});

test("opens person and device details, and moves between them", async () => {
  start();
  const row = (await screen.findByText("alice")).closest("tr")!;
  fireEvent.click(within(row).getByText("alice"));
  let dialog = await screen.findByRole("dialog");
  await within(dialog).findByText("engineer");
  within(dialog).getByText("No access to a device now.");
  fireEvent.click(within(dialog).getByText("router1"));
  await screen.findByText("192.0.2.1:22");
  dialog = screen.getByRole("dialog");
  within(dialog).getByText("Cisco");
  within(dialog).getByText("bob");
  fireEvent.click(within(dialog).getByLabelText("Close"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

test("an engineer asks for access and cancels", async () => {
  me = { user: "alice", roles: ["engineer"] };
  start();
  await screen.findByText("You have not asked for access yet.");
  expect(screen.queryByText("Connected now")).toBeNull();
  const send = screen.getByText("Send request").closest("button")!;
  expect(send.disabled).toBe(true);
  fireEvent.click(screen.getByPlaceholderText("Choose a device"));
  fireEvent.click(await screen.findByText("router1, north"));
  fireEvent.change(screen.getByLabelText("Reason"), { target: { value: "replace a card" } });
  fireEvent.submit(send.closest("form")!);
  await screen.findByText("Waiting for approval");
  screen.getByText("North owns this device and decides.");
  expect(sent).toEqual([["/api/requests", { device: "router1", minutes: 30, reason: "replace a card" }]]);
  fireEvent.click(screen.getByLabelText("Cancel the request for router1"));
  await screen.findByText("Cancelled");
});

test("an engineer sees how to connect, and why a request was denied", async () => {
  me = { user: "alice", roles: ["engineer"] };
  requests = [
    request(2, "alice", { status: "active", decided_by: "paul", ends: "2026-01-01T10:03:30Z" }),
    request(1, "alice", { status: "denied", decided_by: "paul", note: "use router2" }),
  ];
  start();
  await screen.findByText("alice@router1");
  screen.getByText("2m 0s");
  screen.getByText("Note from paul: use router2");
});

test("an approver approves, denies with a note, and cannot decide on their own request", async () => {
  me = { user: "paul", roles: ["approver"] };
  requests = [request(1, "alice"), request(2, "bob"), request(3, "paul")];
  start();
  const card = async (name: string) => within(await screen.findByLabelText(`Request from ${name} for router1`));
  expect((await card("alice")).getByText("1 hour")).toBeTruthy();
  (await card("paul")).getByText("Someone else must decide on your request.");
  expect((await card("paul")).queryByText("Approve")).toBeNull();

  fireEvent.click((await card("alice")).getByText("Approve"));
  await screen.findByText("alice can use router1 for 1 hour.");
  fireEvent.click((await card("bob")).getByText("Deny"));
  fireEvent.change(screen.getByLabelText("Note to them (optional)"), { target: { value: "not today" } });
  fireEvent.click(screen.getByText("Deny request"));
  await screen.findByText("You denied bob's request.");
  expect(sent).toEqual([
    ["/api/requests/1/approve", {}],
    ["/api/requests/2/deny", { note: "not today" }],
  ]);
  await waitFor(() => expect(screen.queryByLabelText("Request from alice for router1")).toBeNull(), slow);
});

test("shows each device's access and its history", async () => {
  me = { user: "paul", roles: ["approver"] };
  const at = "2026-01-01T10:00:00Z";
  access = [{ id: 1, user: "alice", device: "router1", ends: "2026-01-01T10:05:00Z", approved_by: "paul", reason: "replace a card", can_remove: true }];
  given = [
    { ...request(2, "alice", { status: "active", decided_by: "paul" }), at, times: 2 },
    { ...request(1, "alice", { status: "removed", decided_by: "petra", removed_by: "olivia", minutes: 30 }), at, times: 2 },
  ];
  start();
  await screen.findByText("No requests are waiting for your team.");
  expect(screen.queryByText("Access history")).toBeNull(); // not mixed for all devices any more
  fireEvent.click(screen.getByText("Devices"));
  await screen.findByText("router2");
  screen.getByText("2 people");
  screen.getByText("No owner");
  fireEvent.change(screen.getByLabelText("Find a device"), { target: { value: "router1" } });
  await waitFor(() => expect(screen.queryByText("router2")).toBeNull(), slow);
  fireEvent.click(screen.getByText("router1"));
  const dialog = within(await screen.findByRole("dialog"));
  const row = within((await dialog.findByText("petra")).closest("tr")!);
  row.getByText("alice");
  row.getByText("30 minutes");
  row.getByText("2 times");
  row.getByText("Removed by olivia");
  dialog.getByText("Active");
  dialog.getByText("replace a card (approved by paul)");
});

test("another team sees the access but cannot remove it", async () => {
  me = { user: "petra", roles: ["approver"] };
  access = [{ id: 1, user: "alice", device: "router1", ends: "2026-01-01T10:05:00Z", approved_by: "paul", reason: "replace a card", can_remove: false }];
  start();
  fireEvent.click(await screen.findByText("Devices"));
  fireEvent.click(await screen.findByText("router1"));
  await screen.findByText("replace a card (approved by paul)");
  expect(within(screen.getByRole("dialog")).getByText("Approvers")).toBeTruthy();
  expect(screen.queryByLabelText("Remove alice's access to router1")).toBeNull();
});

test("someone deciding in place of the owners is told so", async () => {
  me = { user: "sam", roles: ["approver"] };
  requests = [request(1, "alice")];
  start();
  await screen.findByText("North owns this device. You can decide because your team covers all devices.");
});

test("removes access from the device's window after confirming", async () => {
  me = { user: "paul", roles: ["approver"] };
  access = [{ id: 1, user: "alice", device: "router1", ends: "2026-01-01T10:05:00Z", approved_by: "paul", reason: "replace a card", can_remove: true }];
  start();
  fireEvent.click(await screen.findByText("Devices"));
  fireEvent.click(await screen.findByText("router1"));
  const button = await screen.findByLabelText("Remove alice's access to router1");
  fireEvent.click(button);
  fireEvent.click(await screen.findByText("Cancel"));
  await waitFor(() => expect(screen.queryByText("Remove access")).toBeNull());
  expect(sent).toEqual([]);
  fireEvent.click(button);
  fireEvent.click(await screen.findByText("Remove access"));
  await screen.findByText("Nobody has access now.");
  expect(sent).toEqual([["/api/access/remove", { user: "alice", device: "router1" }]]);
});

test("someone with several roles can switch between their pages", async () => {
  me = { user: "eve", roles: ["approver", "engineer"] };
  start();
  await screen.findByText("Ask for access");
  expect(screen.queryByText("Connected")).toBeNull();
  fireEvent.click(screen.getByText("Approvals"));
  await screen.findByText("No requests are waiting for your team.");
});

test("plays a finished session, or says why it cannot", async () => {
  const ended = { ended: "2026-01-01T10:02:00Z", reason: "finished" };
  past = [{ ...session(5, "alice", "router1"), ...ended }, { ...session(6, "bob", "router1"), ...ended }];
  start();
  fireEvent.click(await screen.findByRole("tab", { name: "Past sessions" }));
  fireEvent.click(await screen.findByLabelText(/^Play alice's session on router1/));
  await waitFor(() => expect(played).toHaveBeenCalledWith('{"version":2}\n[0,"o","hello"]\n')); // without the half line
  fireEvent.click(within(screen.getByRole("dialog")).getByLabelText("Close"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  fireEvent.click(screen.getByLabelText(/^Play bob's session on router1/));
  await screen.findByText("The recording file is missing.");
});

test("offers company sign-in only when it is set up, and explains a problem once", async () => {
  signedIn = false;
  company = "Example Telecom";
  window.history.replaceState(null, "", "/?sign-in=no-role");
  start();
  const link = (await screen.findByText("Sign in with Example Telecom")).closest("a")!;
  expect(link.getAttribute("href")).toBe("/api/company/start");
  expect(screen.getByRole("alert").textContent).toContain("not been given a role");
  expect(window.location.search).toBe("");
  cleanup();
  company = "";
  start();
  await screen.findByLabelText("Password");
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.queryByText(/^Sign in with/)).toBeNull();
});

test("formats durations, times and reasons", () => {
  expect([duration(-5), duration(59_999), duration(61_000), duration(3_660_000)]).toEqual(["0s", "59s", "1m 1s", "1h 1m"]);
  expect([minutes(1), minutes(30), minutes(60), minutes(90), minutes(120)]).toEqual(["1 minute", "30 minutes", "1 hour", "90 minutes", "2 hours"]);
  const ended = (reason: string, ended_by?: string) => whyEnded({ ...session(1, "a", "b"), reason, ended_by });
  expect(ended("gateway_cut_off")).toBe("Gateway stopped unexpectedly");
  expect(ended("access_removed", "paul")).toBe("Access removed by paul");
  expect(ended("something_new")).toBe("something_new");
});

test("an administrator adds someone and is shown the password once", async () => {
  me = { user: "ada", roles: ["admin"] };
  start();
  await screen.findByText("alice");
  expect(screen.queryByLabelText("More for ada")).toBeNull(); // not their own account
  fireEvent.click(screen.getByText("Add person"));
  const dialog = await screen.findByRole("dialog");
  const add = async (name: string) => {
    fireEvent.change(within(dialog).getByLabelText("Name"), { target: { value: name } });
    fireEvent.submit(within(dialog).getByLabelText("Name").closest("form")!);
  };
  fireEvent.click(within(dialog).getByLabelText("Approver"));
  within(dialog).getByText("An approver without a team cannot decide on any request.");
  await add("alice");
  await screen.findByText("This name is already used.");
  await add("nils");
  await screen.findByText("FIRST-PASSWORD");
  expect(sent.at(-1)).toEqual(["/api/admin/people", { name: "nils", roles: ["approver"], teams: [], authorized_key: "", company_id: "", password: true }]);
  fireEvent.click(screen.getByText("Done"));
  await waitFor(() => expect(screen.queryByText("FIRST-PASSWORD")).toBeNull());
  await screen.findByText("nils");
});

test("an administrator turns someone off and on, and gives a new password", async () => {
  me = { user: "ada", roles: ["admin"] };
  start();
  fireEvent.click(await screen.findByLabelText("More for alice"));
  fireEvent.click(await screen.findByRole("menuitem", { name: "New password" }));
  fireEvent.click(await screen.findByText("Make new password"));
  await screen.findByText("NEW-PASSWORD");
  fireEvent.click(screen.getByText("Done"));
  fireEvent.click(screen.getByLabelText("More for alice"));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Turn off" }));
  fireEvent.click(within(await screen.findByRole("dialog", { name: "Turn off alice?" })).getByText("Turn off"));
  await screen.findByText("Turned off");
  fireEvent.click(screen.getByLabelText("Turn on alice"));
  await screen.findByLabelText("More for alice");
  expect(sent.map(([path]) => path)).toEqual(["/api/admin/people/alice/password", "/api/admin/people/alice/turn-off", "/api/admin/people/alice/turn-on"]);
});

test("an administrator changes a team and sees the changes", async () => {
  me = { user: "ada", roles: ["admin"] };
  start();
  fireEvent.click(await screen.findByRole("tab", { name: "Teams" }));
  await screen.findByText("Owns 2 devices");
  fireEvent.click(screen.getByLabelText("Change North"));
  fireEvent.change(await screen.findByLabelText("Team name"), { target: { value: "Far north" } });
  fireEvent.submit(screen.getByLabelText("Team name").closest("form")!);
  await screen.findByText("The team Far north is changed.");
  expect(sent).toEqual([["/api/admin/teams/change", { name: "North", new_name: "Far north", before: false, all_devices: false }]]);
  fireEvent.click(screen.getByRole("tab", { name: "Changes" }));
  await screen.findByText("engineer → operator");
  screen.getByText("Changed a person");
});

test("someone with a given password must choose their own", async () => {
  me = { user: "alice", roles: ["engineer"], must_change: true, has_password: true };
  start();
  await screen.findByText("Choose your own password");
  expect(screen.queryByText("Ask for access")).toBeNull();
  const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
  const button = screen.getByText("Change password").closest("button")!;
  type("Current password", "wrong");
  type("New password", "short");
  screen.getByText("Use at least 12 characters.");
  type("New password", "a long password");
  type("New password again", "a long passwort");
  expect(button.disabled).toBe(true);
  type("New password again", "a long password");
  fireEvent.submit(button.closest("form")!);
  await screen.findByText("The current password is not right.");
  type("Current password", "given");
  fireEvent.submit(button.closest("form")!);
  await screen.findByLabelText("Name"); // the sign-in page
});

test("changing someone says what was there before", async () => {
  me = { user: "ada", roles: ["admin"] };
  start();
  fireEvent.click(await screen.findByLabelText("Change alice"));
  fireEvent.click(await screen.findByLabelText("Operator"));
  fireEvent.submit(screen.getByText("Save").closest("form")!);
  await screen.findByText("alice is changed.");
  const before = { roles: ["engineer"], teams: ["North"], authorized_key: "", company_id: "" };
  expect(sent).toEqual([["/api/admin/people/alice", { ...before, roles: ["engineer", "operator"], before }]]);
});

test("the gateway searches the devices to ask for", async () => {
  me = { user: "alice", roles: ["engineer"] };
  start();
  const input = await screen.findByRole("combobox", { name: "Device" });
  fireEvent.click(input);
  await screen.findByRole("option", { name: "router1, north" });
  input.focus(); // as when a person types
  fireEvent.change(input, { target: { value: "2" } });
  await waitFor(() => expect(screen.queryByRole("option", { name: "router1, north" })).toBeNull());
  fireEvent.click(screen.getByRole("option", { name: "router2, north" }));
  fireEvent.change(screen.getByLabelText("Reason"), { target: { value: "new card" } });
  fireEvent.submit(screen.getByText("Send request").closest("form")!);

  await screen.findByText("You asked for access to router2.");
  expect(sent).toEqual([["/api/requests", { device: "router2", minutes: 30, reason: "new card" }]]);
});

async function manageDevices() {
  me = { user: "ada", roles: ["admin"] };
  start();
  fireEvent.click(await screen.findByRole("tab", { name: "Manage devices" }));
  await screen.findByText("192.0.2.1:22");
}

test("moving a device needs its password again", async () => {
  await manageDevices();
  fireEvent.click(screen.getByLabelText("Change router1"));
  const dialog = await screen.findByRole("dialog");
  const save = within(dialog).getByText("Save").closest("button")!;
  fireEvent.change(within(dialog).getByLabelText("Site (optional)"), { target: { value: "south" } });
  expect(save.disabled).toBe(false);
  fireEvent.change(within(dialog).getByLabelText("Address"), { target: { value: "192.0.2.9" } });
  within(dialog).getByText(/Needed again/);
  expect(save.disabled).toBe(true);
  fireEvent.change(within(dialog).getByLabelText("Device password"), { target: { value: "secret" } });
  fireEvent.submit(save.closest("form")!);
  await screen.findByText("router1 is changed.");
  const before = { vendor: "Cisco", site: "north", owner: "North", address: "192.0.2.1:22", username: "gw", host_key: "ssh-ed25519 AAAA" };
  expect(sent).toEqual([["/api/admin/devices/router1", { ...before, site: "south", address: "192.0.2.9", before, password: "secret" }]]);
});

test("a device is turned off and on", async () => {
  await manageDevices();
  fireEvent.click(screen.getByLabelText("More for router1"));
  fireEvent.click(await screen.findByRole("menuitem", { name: "Turn off" }));
  fireEvent.click(within(await screen.findByRole("dialog", { name: "Turn off router1?" })).getByText("Turn off"));
  fireEvent.click(await screen.findByLabelText("Turn on router1"));
  await screen.findByLabelText("Change router1");
});

test("a file is checked before it is imported", async () => {
  await manageDevices();
  fireEvent.click(screen.getByText("Import CSV"));
  await screen.findByRole("dialog");
  const choose = (content: BlobPart) =>
    fireEvent.change(document.querySelector("input[type=file]")!, { target: { files: [new File([content], "devices.csv")] } });
  const button = () => screen.getByText("Import").closest("button")!;
  choose(new Uint8Array([0x6e, 0xe9, 0x0a]));
  await screen.findByText(/cannot be read/);
  choose("name,owner\nr1,typo");
  await screen.findByText("Line 2: There is no team.");
  expect(button().disabled).toBe(true);
  choose("name,owner\nr1,North");
  await screen.findByText("3 to add, 1 to change, 0 already the same.");
  await waitFor(() => expect(button().disabled).toBe(false));
  fireEvent.click(button());
  await screen.findByText("The devices are imported.");
  expect(sent.at(-1)).toEqual(["/api/admin/import-devices", { csv: "name,owner\nr1,North", added: 3, changed: 1 }]);
});

test("an engineer adds their own SSH key, and never a private one", async () => {
  me = { user: "alice", roles: ["engineer"], has_password: true };
  start();
  fireEvent.click(await screen.findByText("Add my key"));
  const dialog = await screen.findByRole("dialog");
  within(dialog).getByLabelText("Copy: ssh-keygen -t ed25519");
  fireEvent.click(within(dialog).getByLabelText("Mac"));
  within(dialog).getByLabelText("Copy: pbcopy < ~/.ssh/id_ed25519.pub");
  fireEvent.click(within(dialog).getByLabelText("Windows"));
  within(dialog).getByLabelText("Copy: Get-Content ~/.ssh/id_ed25519.pub | Set-Clipboard");
  fireEvent.click(within(dialog).getByLabelText("Linux"));
  within(dialog).getByLabelText("Copy: cat ~/.ssh/id_ed25519.pub");
  const field = within(dialog).getByLabelText("Public key");
  const save = within(dialog).getByText("Save key").closest("button")!;
  fireEvent.change(within(dialog).getByLabelText("Your password"), { target: { value: "right" } });
  fireEvent.change(field, { target: { value: "-----BEGIN OPENSSH PRIVATE KEY-----" } });
  within(dialog).getByText(/This is your private key/);
  expect(save.disabled).toBe(true);
  fireEvent.change(field, { target: { value: "ssh-ed25519 AAAA alice@laptop\n" } });
  fireEvent.submit(save.closest("form")!);
  await screen.findByText("Your SSH key is saved.");
  expect(sent).toEqual([["/api/my-key", { key: "ssh-ed25519 AAAA alice@laptop", password: "right" }]]);
  await waitFor(() => expect(screen.queryByText("You have no SSH key yet")).toBeNull());

  fireEvent.click(screen.getByLabelText("Account menu for alice"));
  fireEvent.click(await screen.findByRole("menuitem", { name: "My SSH key" }));
  await screen.findByText("SHA256:abc");
});

test("an engineer connects to a device on the page", async () => {
  me = { user: "alice", roles: ["engineer"], has_password: true };
  requests = [request(1, "alice", { status: "active", ends: "2026-01-01T10:11:30Z" }), request(2, "alice", { status: "ended", device: "router2" })];
  const opened: Socket[] = [];
  class Socket {
    static OPEN = 1;
    readyState = 1;
    sent: unknown[] = [];
    onopen!: () => void;
    onmessage!: ((e: { data: ArrayBuffer }) => void) | null;
    onclose!: ((e: { code: number }) => void) | null;
    closed = false;
    constructor(readonly url: URL) {
      opened.push(this);
    }
    send(data: string | Uint8Array) {
      this.sent.push(typeof data === "string" ? JSON.parse(data) : new TextDecoder().decode(data));
    }
    close() {
      this.closed = true;
    }
  }
  vi.stubGlobal("WebSocket", Socket);
  start();
  const connect = await screen.findByLabelText("Connect to router1");
  expect(screen.queryByLabelText("Connect to router2")).toBeNull();
  fireEvent.click(connect);
  await waitFor(() => expect(opened.length).toBe(1));
  expect(opened[0].url.pathname).toBe("/api/terminal/router1");
  expect(opened[0].url.protocol).toMatch(/^ws/);
  opened[0].onopen();
  opened[0].onmessage!({ data: new TextEncoder().encode("router1#").buffer as ArrayBuffer });
  await screen.findByText("Connected");
  screen.getByText("This session is recorded. Access ends in 10m 0s.");
  screenOf.type("show version\r");
  expect(opened[0].sent).toEqual([{ cols: 80, rows: 24 }, "show version\r"]);
  expect(screenOf.written).toBe("router1#");

  opened[0].onclose!({ code: 1006 });
  fireEvent.click(await screen.findByText("Connect again"));
  expect(screenOf.written).toContain("The connection was lost.");
  await waitFor(() => expect(opened.length).toBe(2));
  fireEvent.click(screen.getByLabelText("Disconnect and close"));
  await waitFor(() => expect(opened[1].closed).toBe(true));
});

test("an administrator makes someone a team admin", async () => {
  me = { user: "ada", roles: ["admin"] };
  start();
  fireEvent.click(await screen.findByRole("tab", { name: "Teams" }));
  await screen.findByText("alice, tina (team admin)");
  fireEvent.click(screen.getByLabelText("Members of North"));
  fireEvent.click(await screen.findByLabelText("Make alice a team admin"));
  await screen.findByLabelText("Stop alice from being a team admin");
  expect(sent).toEqual([["/api/admin/teams/set-admin", { team: "North", name: "alice", admin: true }]]);
});

test("a team admin manages only their team", async () => {
  me = { user: "tina", roles: ["team_admin"] };
  start();
  expect((await screen.findAllByRole("tab")).map((t) => t.textContent)).toEqual(["Teams", "Manage devices"]);
  fireEvent.click(await screen.findByLabelText("Members of North"));
  const dialog = await screen.findByRole("dialog");
  for (const label of ["Change North", "Remove North", "Make alice a team admin", "Take tina out of the team"]) {
    expect(screen.queryByLabelText(label)).toBeNull();
  }
  const input = within(dialog).getByRole("combobox");
  input.focus();
  fireEvent.click(input);
  fireEvent.click(await screen.findByText("sam: approver"));
  fireEvent.click(within(dialog).getByText("Add"));
  await screen.findByText("sam is in the team North.");
  fireEvent.click(within(dialog).getByLabelText("Take alice out of the team"));
  await screen.findByText("alice is not in the team North any more.");
  expect(sent).toEqual([
    ["/api/admin/teams/add-member", { team: "North", name: "sam" }],
    ["/api/admin/teams/remove-member", { team: "North", name: "alice" }],
  ]);
  fireEvent.click(within(dialog).getByLabelText("Close"));

  fireEvent.click(screen.getByRole("tab", { name: "Manage devices" }));
  fireEvent.click(await screen.findByLabelText("Change router1"));
  const owner = (await screen.findAllByLabelText("Owner"))[0] as HTMLInputElement;
  expect(owner.disabled).toBe(true);
  expect(owner.value).toBe("North");
});
