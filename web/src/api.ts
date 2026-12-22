// Everything the web app asks of the Go backend.

/** The team_admin role is not given: it comes with being the admin of a team. */
export type Role = "engineer" | "approver" | "operator" | "admin" | "team_admin";

export interface Me {
  user: string;
  roles: Role[];
  must_change?: boolean; // they were given a password, and have to choose their own first
  has_password?: boolean;
}

export interface Device {
  name: string;
  vendor: string;
  site: string;
  owner: string; // the team that decides who gets access, or ""
  address?: string;
}

/** The first devices of a search. */
export interface SomeDevices {
  total: number;
  items: Device[];
}

/** The first devices of a search, those in use first. */
export interface FoundDevices {
  total: number;
  items: (Device & { access: number; connected: number })[];
}

export interface AccessRequest {
  id: number;
  requester: string;
  device: string;
  minutes: number;
  reason: string;
  created: string;
  status: "pending" | "unanswered" | "denied" | "cancelled" | "active" | "ended" | "removed";
  decided_by?: string;
  note?: string;
  ends?: string;
  removed_by?: string;
}

/** The person's own request. */
export interface MyRequest extends AccessRequest {
  owner: string; // the team that decides, or ""
}

/** A request that this approver may decide on. */
export interface PendingRequest extends AccessRequest {
  owner: string;
  owns: boolean; // false if they decide in place of the owners
}

/** Access that was given at some time, whether or not it has ended. */
export interface Given extends AccessRequest {
  at: string;
  times: number; // how often this person was given this device in all
}

export interface Grant {
  id: number;
  user: string;
  device: string;
  ends: string;
  approved_by: string;
  reason: string;
  can_remove: boolean;
}

export interface LiveSession {
  id: number;
  user: string;
  device: string;
  vendor: string;
  site: string;
  from: string;
  started: string;
  access_ends: string;
  recording: string;
}

export interface PastSession extends LiveSession {
  ended?: string; // missing if the gateway stopped before it could tell
  reason: string;
  ended_by?: string;
}

export interface Live {
  now: string;
  sessions: LiveSession[];
  history_version: number;
}

export interface History {
  version: number;
  sessions: PastSession[];
}

/** A list, with the gateway's clock for working out the time left. */
export interface List<T> {
  now: string;
  items: T[];
}

export interface Details {
  now: string;
  live: LiveSession[];
  access: Grant[];
  given: Given[];
  past: PastSession[];
  user?: string;
  roles?: Role[];
  turned_off?: boolean;
  device?: Device;
  owners?: string[]; // the approvers in the team that owns the device
}

/** What an administrator can set about a person. */
export interface PersonDetails {
  roles: Role[];
  teams: string[];
  authorized_key: string;
  company_id: string;
}

export interface Person extends PersonDetails {
  name: string;
  has_password: boolean;
  password_expires: string | null; // set until they choose their own
  turned_off: string | null;
}

export interface Team {
  name: string;
  members: string[];
  admins?: string[]; // the members who manage the team's devices and members
  all_devices?: boolean;
  devices: number; // how many it owns
}

/** What an administrator can set about a device, apart from its password. */
export interface DeviceDetails {
  vendor: string;
  site: string;
  owner: string;
  address: string;
  username: string;
  host_key: string;
}

export interface ManagedDevice extends DeviceDetails {
  name: string;
  turned_off: string | null;
}

/** What an import would do, or why it cannot be done. */
export interface ImportCheck {
  added: number;
  changed: number;
  unchanged: number;
  wrong: number; // how many problems there are; only the first are listed
  problems: { line: number; text: string }[];
}

export interface Change {
  id: number;
  at: string;
  by: string;
  action: string;
  subject: string;
  fields: { name: string; from: string; to: string }[];
}

/** Nobody is signed in any more. */
export class SignedOut extends Error {}

/** The backend refused, and says why in words for the person. */
export class Refused extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

async function request(path: string, init?: RequestInit, wait = 5000): Promise<Response> {
  const r = await fetch(path, { ...init, signal: AbortSignal.timeout(wait) });
  if (r.ok) return r;
  const text = await r.json().then((b) => b.error, () => null);
  if (r.status === 401 && path !== "/api/login") throw new SignedOut();
  throw new Refused(text ?? "Something went wrong. Try again in a moment.", r.status);
}

const get = async <T>(path: string): Promise<T> => (await request(path)).json();

const send = (path: string, body: unknown = {}, wait?: number) =>
  request(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }, wait);

const post = async (path: string, body?: unknown): Promise<void> => {
  await send(path, body);
};

export const getMe = () => get<Me>("/api/me");
export const signIn = (user: string, password: string) => post("/api/login", { user, password });
/** The company people can sign in with, or "". */
export const getCompany = async () => (await get<{ company: string }>("/api/sign-in-options")).company;
export const signOut = () => post("/api/logout");

export const getDevices = (find: string) => get<SomeDevices>(`/api/devices?find=${encodeURIComponent(find)}`);
export const getMyRequests = () => get<List<MyRequest>>("/api/requests/mine");
export const createRequest = (r: { device: string; minutes: number; reason: string }) => post("/api/requests", r);
export const cancelRequest = (id: number) => post(`/api/requests/${id}/cancel`);

interface TerminalSize {
  cols: number;
  rows: number;
}

/** Opens a session on a device. "worked" is false if the connection broke off. */
export function openTerminal(device: string, size: TerminalSize, on: { onOutput: (data: Uint8Array) => void; onClosed: (worked: boolean) => void }) {
  const url = new URL(`/api/terminal/${encodeURIComponent(device)}`, location.href);
  url.protocol = url.protocol.replace("http", "ws");
  const ws = new WebSocket(url);
  ws.binaryType = "arraybuffer";
  const send = (data: string | Uint8Array<ArrayBuffer>) => {
    if (ws.readyState === WebSocket.OPEN) ws.send(data);
  };
  ws.onopen = () => send(JSON.stringify(size));
  ws.onmessage = (e) => on.onOutput(new Uint8Array(e.data));
  ws.onclose = (e) => on.onClosed(e.code === 1000);
  return {
    type(text: string) {
      // In parts, because the gateway refuses very large messages.
      const all = new TextEncoder().encode(text);
      for (let i = 0; i < all.length; i += 16_384) send(all.slice(i, i + 16_384));
    },
    resize(to: TerminalSize) {
      size = to; // if it is not open yet
      send(JSON.stringify({ cols: to.cols, rows: to.rows }));
    },
    close() {
      ws.onmessage = ws.onclose = null;
      ws.close();
    },
  };
}

export const getPending = () => get<List<PendingRequest>>("/api/requests/pending");
export const approve = (id: number) => post(`/api/requests/${id}/approve`);
export const deny = (id: number, note: string) => post(`/api/requests/${id}/deny`, { note });

export const findDevices = (find: string) => get<FoundDevices>(`/api/access/devices?find=${encodeURIComponent(find)}`);
export const removeAccess = (user: string, device: string) => post("/api/access/remove", { user, device });
export const getDetails = (kind: "people" | "devices", name: string) => get<Details>(`/api/${kind}/${encodeURIComponent(name)}`);

export const getLive = () => get<Live>("/api/sessions");
export const getHistory = () => get<History>("/api/history");
/** A finished session's recording. If the gateway was cut off, half a line at the end is left out. */
export async function getRecording(name: string): Promise<string> {
  const text = await (await request(`/api/recordings/${encodeURIComponent(name)}`, undefined, 60_000)).text();
  return text.slice(0, text.lastIndexOf("\n") + 1);
}
export const endSession = (id: number) => post(`/api/sessions/${id}/end`);

export const changePassword = (current: string, next: string) => post("/api/password", { current, new: next });

/** The fingerprint of the SSH key the person connects with, or "". */
export const getMyKey = () => get<{ fingerprint: string }>("/api/my-key");
/** An empty key removes the one there is. */
export const changeMyKey = (key: string, password: string) => post("/api/my-key", { key, password });

const personPath = (name: string) => `/api/admin/people/${encodeURIComponent(name)}`;
export const findPeople = (find: string) => get<{ total: number; items: Person[] }>(`/api/admin/people?find=${encodeURIComponent(find)}`);
/** Resolves to their first password, or "" without one. */
export const addPerson = async (p: PersonDetails & { name: string; password: boolean }): Promise<string> =>
  (await (await send("/api/admin/people", p)).json()).password;
/** "Before" is what the form showed at first. The backend refuses if that is not true any more. */
export const changePerson = (name: string, before: PersonDetails, details: PersonDetails) => post(personPath(name), { ...details, before });
/** Resolves to the new password. */
export const resetPassword = async (name: string): Promise<string> => (await (await send(`${personPath(name)}/password`)).json()).password;
export const turnOff = (name: string) => post(`${personPath(name)}/turn-off`);
export const turnOn = (name: string) => post(`${personPath(name)}/turn-on`);

export const getTeams = () => get<List<Team>>("/api/admin/teams");
export const addTeam = (name: string, all_devices: boolean) => post("/api/admin/teams", { name, all_devices });
export const changeTeam = (name: string, new_name: string, before: boolean, all_devices: boolean) =>
  post("/api/admin/teams/change", { name, new_name, before, all_devices });
/** People who could be put in a team. */
export const findCandidates = (find: string) => get<List<{ name: string; roles: Role[] }>>(`/api/admin/teams/candidates?find=${encodeURIComponent(find)}`);
export const addMember = (team: string, name: string) => post("/api/admin/teams/add-member", { team, name });
export const removeMember = (team: string, name: string) => post("/api/admin/teams/remove-member", { team, name });
export const setTeamAdmin = (team: string, name: string, admin: boolean) => post("/api/admin/teams/set-admin", { team, name, admin });
export const removeTeam = (name: string) => post("/api/admin/teams/remove", { name });
/** The latest changes, or those of the people, teams and devices that match. */
export const getChanges = (find: string) => get<List<Change>>(`/api/admin/changes?find=${encodeURIComponent(find)}`);

const devicePath = (name: string) => `/api/admin/devices/${encodeURIComponent(name)}`;
export const findManagedDevices = (find: string) => get<{ total: number; items: ManagedDevice[] }>(`/api/admin/devices?find=${encodeURIComponent(find)}`);
export const addDevice = (name: string, details: DeviceDetails, password: string) => post("/api/admin/devices", { ...details, name, password });
/** An empty password keeps the current one. "Before" is as for changePerson. */
export const changeDevice = (name: string, before: DeviceDetails, details: DeviceDetails, password: string) =>
  post(devicePath(name), { ...details, before, password });
export const turnOffDevice = (name: string) => post(`${devicePath(name)}/turn-off`);
export const turnOnDevice = (name: string) => post(`${devicePath(name)}/turn-on`);
export const checkDevices = async (csv: string): Promise<ImportCheck> =>
  (await send("/api/admin/import-devices", { csv, check: true }, 60_000)).json();
/** Does what the check said, or nothing. */
export const importDevices = async (csv: string, { added, changed }: ImportCheck): Promise<void> => {
  await send("/api/admin/import-devices", { csv, added, changed }, 60_000);
};
