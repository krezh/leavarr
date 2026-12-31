export interface Connection {
  name: string;
  label: string;
  ok: boolean;
  version?: string;
  error?: string;
  summary?: string;
  warnings?: string[];
}

export interface Progress {
  label: string;
  done: boolean;
  views?: number;
}

export interface Status {
  loading: boolean;
  progress?: Progress[];
  loadedAt?: string;
  connections: Connection[];
  unplacedPlays: number;
  // When the connections that failed load again.
  retryAt?: string;
}

export type State = "leaving" | "stays" | "leftOut";

export interface Result {
  rule: string;
  state: State;
  reason?: string;
  why?: string;
  detail?: string;
  kept?: string;
  leaves?: string;
  // What gets free if it leaves, and otherwise its whole size.
  size: number;
  // The number of the first way that matched, from 1. Only admins get it.
  way?: number;
  // Only if the rule is about parts of series: how many of them leave, how many
  // in each way, and which leave and stay.
  unit?: "season" | "episode";
  count?: number;
  ways?: number[];
  what?: string;
  rest?: string;
}

export interface Protection {
  id: number;
  season?: number;
  episode?: number;
  until?: string;
  by?: string;
  decidedBy?: string;
  mine: boolean;
  state: "approved" | "pending" | "denied";
  duration: string;
  reason?: string;
  // True if it could be for another title, with the name of the one it was for.
  unsure?: boolean;
  of?: string;
  // True if it is surely for another title. It only ends there.
  elsewhere?: boolean;
}

// Votes to remove a title. Only admins get who voted.
export interface Votes {
  count: number;
  mine: boolean;
  by?: string[];
}

export interface Request {
  id: number;
  name: string;
  season?: number;
  episode?: number;
  duration: string;
  by: string;
  title?: { year?: number; poster?: string };
}

export interface Title {
  key: string;
  // Changes if the key becomes that of another title.
  identity: string;
  name: string;
  year?: number;
  kind: "movie" | "series";
  // What gets free if it leaves. The total is there if that is less.
  size: number;
  total?: number;
  libraries: string[];
  poster?: string;
  lastWatched?: string;
  results: Result[];
  protections?: Protection[];
  votes?: Votes;
}

export interface Titles {
  ready: boolean;
  titles: Title[];
  warnings: string[];
  // How long a title can be protected for, and whether an admin must approve.
  durations: { value: string; label: string; ask: boolean }[];
  // Whether titles are really removed.
  removal: "off" | "paused" | "on";
}

export interface Removals {
  enabled: boolean;
  paused: boolean;
  running: boolean;
  // An approval waits for the next run.
  approved: boolean;
  // More is due than one run may remove.
  tooMany: boolean;
  limit: { titles: number; size: number };
  due: {
    key: string;
    name: string;
    year?: number;
    poster?: string;
    rule: string;
    // The parts of a series, if only those are due.
    what?: string;
    size: number;
    // False if the size of some of its files isn't known.
    sizeKnown: boolean;
    // False if the rule only does something else, such as add a tag.
    deletes: boolean;
    // Which parts stay because of a protection.
    kept?: string;
    // What happens, in order.
    steps: string[];
  }[];
  skipped: { name: string; reason: string }[];
  problems: string[];
  history: {
    id: number;
    name: string;
    year?: number;
    rule: string;
    why?: string;
    size: number;
    steps: string[];
    error?: string;
    at: string;
    canRequest: boolean;
    requestedAgain: boolean;
    // Leavarr still has to remove it from Seerr.
    inSeerr: boolean;
  }[];
}

export interface InboxItem {
  id: number;
  kind:
    | "leaving"
    | "ending"
    | "approved"
    | "denied"
    | "requested"
    | "limit"
    | "removal"
    | "connection";
  heading: string;
  text: string;
  // The key of the title that it is about.
  title?: string;
  at: string;
  // When it was over, such as when a connection worked again.
  settledAt?: string;
  new: boolean;
}

export interface Inbox {
  // Whether the config shows notifications in Leavarr.
  enabled: boolean;
  items: InboxItem[];
  // Missing if nobody can connect Discord.
  discord?: Discord;
}

export interface Discord {
  connected: boolean;
  name?: string;
  // Whether Discord doesn't let Leavarr message them.
  refused?: boolean;
}

export interface Trace {
  result: "yes" | "no" | "unknown";
  group?: "all" | "any" | "not";
  text: string;
  actual?: string;
  children?: Trace[];
}

export interface Setting {
  label: string;
  value: string;
}

// What happens to a season or an episode.
export interface PartState {
  state: State;
  leaves?: string;
  reason?: string;
  why?: string;
  kept?: string;
}

export interface SeasonState extends PartState {
  season: number;
  size: number;
  // Only there if a rule is about episodes.
  episodes?: (PartState & { episode: number })[];
}

export interface Detail {
  identity: string;
  facts: Setting[];
  // The plan has what happens when the title leaves.
  rules: (Result & {
    trace?: Trace;
    plan?: { kind: string; text: string }[];
    // The collections that show the title until then.
    collections?: string[];
  })[];
  seasons: { season: number; episodes: number[] }[];
  // Empty if no rule is about parts of the title.
  states: SeasonState[];
}

export interface Check {
  kind: "who" | "view" | "time" | "other";
  text: string;
  strong?: string;
}

export type RuleKind = "movies" | "series" | "seasons" | "episodes";

// A condition as the config file has it.
export interface Condition {
  all?: Condition[];
  any?: Condition[];
  not?: Condition;
  field?: string;
  is?: string;
  value?: string | number | boolean | string[];
  other?: string;
  group?: string;
}

// A rule as the config file has it.
export interface Source {
  name: string;
  for: RuleKind;
  servers: string[];
  libraries: { include?: string[]; exclude?: string[] };
  manager: string;
  gracePeriod: string;
  missingWatchData: string;
  notInManager: string;
  stillSeeding: string;
  returningSeries: string;
  steps: { name: string; value?: string }[];
  when: Condition;
}

export type FieldType =
  "date" | "number" | "size" | "text" | "yes/no" | "list" | "people";

// What a rule can be made of.
export interface Blocks {
  servers: {
    name: string;
    label: string;
    // The names of the libraries.
    movies: string[];
    series: string[];
  }[];
  managers: { name: string; label: string; kind: "sonarr" | "radarr" }[];
  groups: string[];
  // The kinds of rules that can use each field and step.
  fields: Record<string, { type: FieldType; for: RuleKind[] }>;
  steps: Record<string, RuleKind[]>;
  // Whether there is a qBittorrent connection.
  torrents: boolean;
}

export interface Rule {
  name: string;
  for: RuleKind;
  // Only admins get it.
  source?: Source;
  ways: Check[][];
  wait: string;
  // What happens while a title still waits.
  before?: { kind: string; text: string }[];
  steps: { kind: string; text: string }[];
  notes: Setting[];
  // Why the rule does nothing.
  problems?: string[];
}

interface Change {
  key: string;
  name: string;
  size: number;
}

export interface Effect {
  // False if the config file can't have the rule.
  valid: boolean;
  problems: string[];
  titles: number;
  size: number;
  // How many leave in each way.
  ways: number[];
  added: Change[];
  removed: Change[];
}

export interface Person {
  id: string;
  name: string;
  // More than one part means that they were linked by hand.
  parts: {
    key: string;
    accounts: { service: string; name?: string; removed?: string }[];
  }[];
  groups: string[];
  permissions: Permission[];
  // When the last of their accounts was removed.
  removed?: string;
}

export type Permission = "protect_limited" | "protect_forever";

// What people can be allowed to do without asking an admin.
export const permissions: [Permission, string][] = [
  ["protect_limited", "Protect for a limited time"],
  ["protect_forever", "Protect forever"],
];

// Key is what another program reads with.
export interface Key {
  id: number;
  name: string;
  usedAt?: string;
}

export interface Group {
  name: string;
  permissions: Permission[];
}

export interface People {
  people: Person[];
  groups: Group[];
}

export interface SignInMethods {
  url: string;
  sso: string;
  plex: boolean;
  jellyfin: { name: string; label: string }[];
}

export interface Session {
  user: { name: string; admin: boolean } | null;
  signIn: SignInMethods | null;
}

export class SignedOut extends Error {
  constructor() {
    super("You are signed out.");
  }
}

async function send(path: string, init?: RequestInit): Promise<Response> {
  return check(await fetch(path, init));
}

function check(response: Response): Response {
  if (response.status === 401) throw new SignedOut();
  if (!response.ok)
    throw new Error(`Leavarr answered with HTTP ${response.status}`);
  return response;
}

const post = (path: string, body: unknown) =>
  send(path, { method: "POST", body: JSON.stringify(body) });

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  return (await (await send(path, init)).json()) as T;
}

export const getSession = () => request<Session>("/api/session");
export const signOut = () => send("/api/sign-out", { method: "POST" });

// signInJellyfin returns why it didn't work, or nothing if it did.
export async function signInJellyfin(
  server: string,
  username: string,
  password: string,
): Promise<string> {
  const response = await fetch("/api/sign-in/jellyfin", {
    method: "POST",
    body: JSON.stringify({ server, username, password }),
  });
  return response.ok ? "" : (await response.text()).trim();
}

export const getStatus = () => request<Status>("/api/status");
export const getTitles = () => request<Titles>("/api/titles");
export const getRules = () => request<Rule[]>("/api/rules");
export const getDetail = (key: string, signal: AbortSignal) =>
  request<Detail>(`/api/title?key=${encodeURIComponent(key)}`, { signal });
export const getBlocks = () => request<Blocks>("/api/rules/blocks");
// tryRule compares it with a saved rule, or with nothing without its name.
export const tryRule = (rule: string, text: string, signal: AbortSignal) =>
  request<Effect>(`/api/rules/try?rule=${encodeURIComponent(rule)}`, {
    method: "POST",
    body: text,
    signal,
  });
export const getPeople = () => request<People>("/api/people");
export const linkPeople = (a: string, b: string) =>
  post("/api/people/link", { a, b });
export const separate = (key: string) => post("/api/people/separate", { key });
export const setAccess = (
  key: string,
  groups: string[],
  permissions: Permission[],
) => post("/api/people/access", { key, groups, permissions });
export const setGroupPermissions = (name: string, permissions: Permission[]) =>
  post("/api/groups/permissions", { name, permissions });
export const deleteGroup = (name: string) =>
  post("/api/groups/delete", { name });

// attempt also returns why Leavarr refused, or nothing if it didn't.
async function attempt(path: string, body: unknown) {
  const response = await fetch(path, {
    method: "POST",
    body: JSON.stringify(body),
  });
  if (response.status === 409)
    return { response, problem: (await response.text()).trim() };
  check(response);
  return { response, problem: "" };
}

// createGroup returns why it didn't work, or nothing if it did.
export const createGroup = async (name: string) =>
  (await attempt("/api/groups/create", { name })).problem;
export async function protect(
  { key, identity }: Title,
  duration: string,
  season?: number,
  episode?: number,
) {
  const body = { key, identity, duration, season, episode };
  const { problem } = await attempt("/api/protections/add", body);
  if (problem) throw new Error(problem);
}
export async function endProtection({ id, unsure }: Protection) {
  const { problem } = await attempt("/api/protections/end", { id, unsure });
  if (problem) throw new Error(problem);
}
export async function vote({ key, identity }: Title, vote: boolean) {
  const { problem } = await attempt("/api/votes", { key, identity, vote });
  if (problem) throw new Error(problem);
}
export const getRequests = () => request<Request[]>("/api/requests");
// decide returns false if the request isn't there any more.
export async function decide(
  id: number,
  approve: boolean,
  reason = "",
): Promise<boolean> {
  const response = await fetch("/api/requests/decide", {
    method: "POST",
    body: JSON.stringify({ id, approve, reason }),
  });
  if (response.status === 404) return false;
  check(response);
  return true;
}
export const getRemovals = () => request<Removals>("/api/removals");
export const pauseRemovals = (paused: boolean) =>
  post("/api/removals/pause", { paused });
export const approveRemovals = (keys: string[]) =>
  post("/api/removals/approve", { keys });
// requestAgain returns why it didn't work, or nothing if it did.
export const requestAgain = async (id: number) =>
  (await attempt("/api/removals/request", { id })).problem;
export const getInbox = () => request<Inbox>("/api/inbox");
export const seeInbox = (id: number) => post("/api/inbox/seen", { id });
export const changeDiscord = (action: "test" | "disconnect") =>
  send(`/api/discord/${action}`, { method: "POST" });
export const getKeys = () => request<Key[]>("/api/keys");
export const deleteKey = (id: number) => post("/api/keys/delete", { id });

// createKey returns the key, or why it didn't work.
export async function createKey(
  name: string,
): Promise<{ key?: string; problem?: string }> {
  const { response, problem } = await attempt("/api/keys/create", { name });
  return problem ? { problem } : ((await response.json()) as { key: string });
}

// copy returns what the button that copies says after it.
export async function copy(text: string): Promise<string> {
  try {
    await navigator.clipboard.writeText(text);
    return "Copied";
  } catch {
    return "Select the text to copy";
  }
}
export const refresh = () => send("/api/refresh", { method: "POST" });

export const message = (e: unknown) =>
  e instanceof Error ? e.message : String(e);

export function size(bytes: number): string {
  return bytes >= 1e12
    ? `${(bytes / 1e12).toFixed(2)} TB`
    : `${(bytes / 1e9).toFixed(1)} GB`;
}

export function totalSize(
  list: { size: number; sizeKnown?: boolean }[],
): string {
  const sum = list.reduce((sum, { size }) => sum + size, 0);
  if (list.every(({ sizeKnown }) => sizeKnown !== false)) return size(sum);
  return sum ? `at least ${size(sum)}` : "unknown size";
}

// What the titles of a rule are counted in.
export const units: Record<RuleKind, string> = {
  movies: "title",
  series: "title",
  seasons: "season",
  episodes: "episode",
};

export const plural = (n: number, word: string) =>
  `${n.toLocaleString("en")} ${word}${n === 1 ? "" : "s"}`;

// joinWords writes a list as "a, b and c".
export const joinWords = (list: string[]) =>
  list.length < 2
    ? list.join("")
    : `${list.slice(0, -1).join(", ")} and ${list[list.length - 1]}`;

// countText counts what leaves, such as "1 title and 3 seasons".
export function countText(list: Result[]) {
  const counts = { title: 0, season: 0, episode: 0 };
  for (const { unit, count } of list) counts[unit ?? "title"] += count ?? 1;
  const parts = Object.entries(counts).filter(([, n]) => n);
  return parts.length
    ? joinWords(parts.map(([word, n]) => plural(n, word)))
    : plural(0, "title");
}

// leavesIn returns how many titles or parts leave in one way.
export const leavesIn = ({ way, ways }: Result, number: number) =>
  ways ? (ways[number - 1] ?? 0) : Number(way === number);

export const shortDay = (iso: string) =>
  new Date(iso).toLocaleDateString("en-GB", { day: "numeric", month: "short" });

export const day = (iso: string) =>
  new Date(iso).toLocaleDateString("en-GB", {
    day: "numeric",
    month: "long",
    year: "numeric",
  });

export const seasonName = (season: number) =>
  season ? `Season ${season}` : "Specials";

function daysUntil(iso: string, now: number) {
  const midnight = (time: number) => new Date(time).setHours(0, 0, 0, 0);
  const left = midnight(Date.parse(iso)) - midnight(now);
  // Rounded, because a day isn't 24 hours when the clocks change.
  return Math.round(left / 86_400_000);
}

// timeLeft is short enough to fit on a poster.
export function timeLeft(iso: string, now: number) {
  if (Date.parse(iso) <= now) return "Time is up";
  const days = daysUntil(iso, now);
  return days === 0 ? "Last day" : `${plural(days, "day")} left`;
}

// leavesText says how many days from now a title leaves.
export function leavesText(iso: string, now: number) {
  const days = daysUntil(iso, now);
  if (Date.parse(iso) <= now) return "Grace period is over";
  if (days === 0) return "Leaves today";
  if (days === 1) return "Leaves tomorrow";
  return `Leaves in ${plural(days, "day")}`;
}

// partName returns nothing for a whole title.
export function partName({ season, episode }: Protection | Request) {
  if (season === undefined) return "";
  return (
    seasonName(season) + (episode === undefined ? "" : ` episode ${episode}`)
  );
}

export function protectionText(protection: Protection) {
  const { state, duration, until, of } = protection;
  const part = [of, partName(protection)].filter(Boolean).join(", ");
  if (state !== "approved") {
    const what = [part, duration.toLowerCase()].filter(Boolean).join(", ");
    return `${state === "pending" ? "Waiting for approval" : "Request denied"} (${what})`;
  }
  const end = until ? `until ${day(until)}` : "forever";
  return part ? `${part} protected ${end}` : `Protected ${end}`;
}

export const votesText = ({ count }: Votes) =>
  `${plural(count, "vote")} to remove it`;

// agoDay says "Yesterday" instead of counting hours past midnight.
export function agoDay(iso: string, now: number) {
  const days = -daysUntil(iso, now);
  if (days < 1) return ago(iso, now);
  return days === 1 ? "Yesterday" : `${days} days ago`;
}

export function ago(iso: string, now: number): string {
  const minutes = Math.floor((now - Date.parse(iso)) / 60_000);
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${plural(minutes, "minute")} ago`;
  const hours = Math.floor(minutes / 60);
  return hours < 48
    ? `${plural(hours, "hour")} ago`
    : `${plural(Math.floor(hours / 24), "day")} ago`;
}
