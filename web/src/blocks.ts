import type { Blocks, Condition, FieldType, RuleKind, Source } from "./api";

export type Look = "who" | "view" | "time" | "other";

export interface Amount {
  n: string;
  unit: string;
}

export interface Comparison extends Amount {
  id: number;
  field: string;
  op: string;
  // What it is compared with, unless that is an amount. Groups of people start
  // with @.
  text: string;
}

export interface Nest {
  id: number;
  group: "any" | "all" | "none";
  items: Node[];
}

export type Node = Comparison | Nest;

export interface Step {
  id: number;
  step: string;
  value: string;
}

export interface Way {
  id: number;
  items: Node[];
}

export interface Draft {
  name: string;
  for: RuleKind | "";
  servers: string[];
  mode: "" | "all" | "include" | "exclude" | "both";
  include: string[];
  exclude: string[];
  manager: string;
  grace: Amount;
  missing: string;
  absent: string;
  seeding: string;
  returning: string;
  ways: Way[];
  steps: Step[];
}

let lastId = 0;
export const newId = () => ++lastId;

export const isNest = (node: Node): node is Nest => "group" in node;

const labels: Record<string, [string, Look]> = {
  last_watched: ["Last watched", "view"],
  watched_by: ["Watched by", "view"],
  watched_every_episode: ["Every episode watched by", "view"],
  episodes_watched: ["Episodes watched", "view"],
  play_count: ["Times watched", "view"],
  percent_watched: ["Percent watched", "view"],
  requested: ["Requested", "who"],
  requested_by: ["Requested by", "who"],
  request_date: ["Request date", "who"],
  votes: ["Votes to remove it", "who"],
  voted_by: ["Voted out by", "who"],
  downloaded: ["Downloaded", "time"],
  added: ["Added", "time"],
  last_episode_added: ["Last episode added", "time"],
  release_date: ["Release date", "time"],
  newer_seasons: ["Newer seasons", "time"],
  newer_episodes: ["Newer episodes", "time"],
  size: ["Size", "other"],
  genre: ["Genre", "other"],
  rating: ["Rating", "other"],
  year: ["Year", "other"],
  resolution: ["Resolution", "other"],
  collections: ["Collections", "other"],
  labels: ["Labels", "other"],
  tags: ["Tags", "other"],
  quality_profile: ["Quality profile", "other"],
  monitored: ["Monitored", "other"],
  series_status: ["Series status", "other"],
  seeding: ["Still seeding", "other"],
  seed_time: ["Days seeded", "other"],
  ratio: ["Ratio", "other"],
};

export const fieldLabel = (field: string) => labels[field]?.[0] ?? field;
export const fieldLook = (field: string) => labels[field]?.[1] ?? "other";

export const fieldGroups: [string, string[]][] = [
  [
    "Watching",
    [
      "last_watched",
      "watched_by",
      "watched_every_episode",
      "episodes_watched",
      "play_count",
      "percent_watched",
    ],
  ],
  [
    "Requests and votes",
    ["requested", "requested_by", "request_date", "votes", "voted_by"],
  ],
  [
    "Dates and age",
    [
      "downloaded",
      "added",
      "last_episode_added",
      "release_date",
      "newer_seasons",
      "newer_episodes",
    ],
  ],
  [
    "About the title",
    [
      "size",
      "genre",
      "rating",
      "year",
      "resolution",
      "collections",
      "labels",
      "tags",
      "quality_profile",
      "monitored",
      "series_status",
    ],
  ],
  ["Torrents", ["seeding", "seed_time", "ratio"]],
];

// Steps with a value have a placeholder for it.
export const stepLabels: Record<string, { label: string; value?: string }> = {
  add_to_collection: {
    label: "Show in the collection",
    value: "Name of the collection",
  },
  tag_while_waiting: { label: "Add a tag with the name of this rule" },
  show_time_left: { label: "Show the time left on the poster" },
  delete: { label: "Delete it with its files" },
  remove_from_seerr: { label: "Remove it from Seerr" },
  add_import_exclusion: { label: "Keep import lists from adding it again" },
  set_quality_profile: {
    label: "Change the quality profile to",
    value: "Profile",
  },
  add_tag: { label: "Add the tag", value: "Tag" },
};

// Whether a step happens while the titles wait.
export const isEarly = (step: string) =>
  ["add_to_collection", "tag_while_waiting", "show_time_left"].includes(step);

type Operand =
  | "none"
  | "period"
  | "size"
  | "number"
  | "date"
  | "text"
  | "list"
  | "people"
  | "field"
  | "yes"
  | "no";

export interface Op {
  id: string;
  text: string;
  is: string;
  not?: boolean;
  with: Operand;
  // Only offered if the rule already has it.
  rare?: boolean;
}

const op = (
  id: string,
  text: string,
  is: string,
  operand: Operand,
  more?: Partial<Op>,
): Op => ({ id, text, is, with: operand, ...more });
const rare = { rare: true };

export const ops: Record<FieldType, Op[]> = {
  date: [
    op("over", "longer ago than", "older_than", "period"),
    op("not_in", "not in the last", "newer_than", "period", { not: true }),
    op("in", "in the last", "newer_than", "period"),
    op("empty", "never", "empty", "none"),
    op("not_empty", "at some point", "not_empty", "none"),
    op("before", "before the date", "before", "date"),
    op("after", "after the date", "after", "date"),
    op("before_field", "before another date", "before", "field"),
    op("after_field", "after another date", "after", "field"),
  ],
  people: [
    op("any", "any of", "contains_any", "people"),
    op("all", "all of", "contains_all", "people"),
    op("none", "none of", "contains_any", "people", { not: true }),
    op("empty", "nobody", "empty", "none"),
    op("not_empty", "anyone", "not_empty", "none"),
  ],
  number: [
    op("more", "more than", "more_than", "number"),
    op("less", "less than", "less_than", "number"),
    op("is", "exactly", "equals", "number"),
    op("not", "anything but", "not_equals", "number"),
    op("empty", "is empty", "empty", "none", rare),
    op("not_empty", "isn't empty", "not_empty", "none", rare),
    op("more_field", "more than another number", "more_than", "field"),
    op("less_field", "less than another number", "less_than", "field"),
    op("is_field", "the same as another number", "equals", "field", rare),
    op("not_field", "not the same as another", "not_equals", "field", rare),
  ],
  size: [
    op("more", "more than", "more_than", "size"),
    op("less", "less than", "less_than", "size"),
    op("is", "exactly", "equals", "size", rare),
    op("not", "anything but", "not_equals", "size", rare),
    op("more_field", "more than another size", "more_than", "field", rare),
    op("less_field", "less than another size", "less_than", "field", rare),
    op("is_field", "the same as another size", "equals", "field", rare),
    op("not_field", "not the same as another", "not_equals", "field", rare),
  ],
  text: [
    op("is", "is", "equals", "text"),
    op("not", "isn't", "not_equals", "text"),
    op("is_field", "the same as", "equals", "field", rare),
    op("not_field", "not the same as", "not_equals", "field", rare),
  ],
  "yes/no": [
    op("yes", "yes", "equals", "yes"),
    op("no", "no", "equals", "no"),
    op("is_field", "the same as", "equals", "field", rare),
    op("not_field", "not the same as", "not_equals", "field", rare),
  ],
  list: [
    op("any", "has any of", "contains_any", "list"),
    op("all", "has all of", "contains_all", "list"),
    op("none", "has none of", "contains_any", "list", { not: true }),
    op("empty", "is empty", "empty", "none"),
    op("not_empty", "isn't empty", "not_empty", "none"),
    op("any_field", "has any of another", "contains_any", "field", rare),
    op("all_field", "has all of another", "contains_all", "field", rare),
    op("none_field", "has none of another", "contains_any", "field", {
      not: true,
      rare: true,
    }),
  ],
};

export const periodUnits: [string, string][] = [
  ["h", "hours"],
  ["d", "days"],
  ["w", "weeks"],
  ["mo", "months"],
  ["y", "years"],
];
export const sizeUnits: [string, string][] = [
  ["MB", "MB"],
  ["GB", "GB"],
  ["TB", "TB"],
];

const peopleLabels: Record<string, string> = {
  requested_by: "its requesters",
  watched_by: "its viewers",
  voted_by: "its voters",
  watched_every_episode: "those who watched every episode",
};

// peopleOf returns who the people of a field can be compared with.
export function peopleOf(
  comparison: Comparison,
  blocks: Blocks,
): [string, [string, string][]][] {
  const fields = Object.keys(peopleLabels).filter(
    (name) =>
      name === comparison.text ||
      (name !== comparison.field && name !== "watched_every_episode"),
  );
  const names = [...blocks.groups];
  const current = comparison.text.slice(1);
  if (comparison.text.startsWith("@") && !names.includes(current))
    names.push(current);
  return [
    ["Of this title", fields.map((name) => [name, peopleLabels[name] ?? name])],
    ["Your groups", names.map((name) => [`@${name}`, name])],
  ];
}

export const opOf = (
  { field, op }: Comparison,
  blocks: Blocks,
): Op | undefined =>
  ops[blocks.fields[field]?.type ?? "text"].find(({ id }) => id === op);

export const worksFor = (kinds: string[] | undefined, kind: Draft["for"]) =>
  !kind || (kinds ?? []).includes(kind);

// othersOf returns the fields that a field can be compared with.
export const othersOf = (
  field: string,
  kind: Draft["for"],
  blocks: Blocks,
): [string, string][] =>
  Object.keys(labels)
    .filter(
      (name) =>
        name !== field &&
        blocks.fields[name]?.type === blocks.fields[field]?.type &&
        worksFor(blocks.fields[name]?.for, kind || "movies"),
    )
    .map((name) => [name, fieldLabel(name)]);

const pair = /\s*"((?:[^"]|"")*)"\s*(?=,|$)|[^,]+/g;

// splitList reads "a, b". Texts with a comma are in double quotes.
export const splitList = (text: string) =>
  [...text.matchAll(pair)]
    .map(([all, quoted]) =>
      quoted === undefined ? all.trim() : quoted.replaceAll('""', '"'),
    )
    .filter(Boolean);

const joinList = (list: string[]) =>
  list
    .map((text) =>
      /[",]|^\s|\s$/.test(text) ? `"${text.replaceAll('"', '""')}"` : text,
    )
    .join(", ");

function amount(text: string): Amount {
  const [, n = "", unit = ""] = /^([\d.]+) ?(\D+)$/.exec(text) ?? [];
  return { n, unit };
}

export const newComparison = (field: string): Comparison => ({
  id: newId(),
  field,
  op: "",
  text: "",
  n: "",
  unit: "",
});
export const newNest = (group: Nest["group"], items: Node[] = []): Nest => ({
  id: newId(),
  group,
  items,
});
export const newStep = (step: string, value = ""): Step => ({
  id: newId(),
  step,
  value,
});
export const newWay = (items: Node[] = []): Way => ({ id: newId(), items });

export const newDraft = (): Draft => ({
  name: "",
  for: "",
  servers: [],
  mode: "",
  include: [],
  exclude: [],
  manager: "",
  grace: { n: "", unit: "" },
  missing: "",
  absent: "",
  seeding: "",
  returning: "",
  ways: [newWay()],
  steps: [],
});

// comparisonNode returns nothing if no block can show the comparison.
function comparisonNode(
  c: Condition,
  not: boolean,
  blocks: Blocks,
): Comparison | undefined {
  const node = newComparison(c.field ?? "");
  const type = blocks.fields[node.field]?.type ?? "text";
  let { is } = c;
  let value = c.value;
  if (typeof value === "boolean" && is === "not_equals") {
    is = "equals";
    value = !value;
  }
  let operand = (o: Op) => o.with !== "field";
  if (c.other && type !== "people") operand = (o) => o.with === "field";
  if (typeof value === "boolean")
    operand = (o) => o.with === (value ? "yes" : "no");
  const found = ops[type].find(
    (o) => o.is === is && (o.not ?? false) === not && operand(o),
  );
  if (!found) return undefined;
  node.op = found.id;
  if (found.with === "period" || found.with === "size")
    Object.assign(node, amount(String(value)));
  else if (c.group) node.text = `@${c.group}`;
  else if (c.other) node.text = c.other;
  else if (found.with === "date") node.text = String(value).slice(0, 10);
  else if (found.with === "list")
    node.text = joinList(Array.isArray(value) ? value : [String(value)]);
  else if (found.with === "text" || found.with === "number")
    node.text = String(value);
  return node;
}

function toNode(c: Condition, blocks: Blocks): Node {
  const nodes = (list: Condition[]) => list.map((c) => toNode(c, blocks));
  if (c.all) return newNest("all", nodes(c.all));
  if (c.any) return newNest("any", nodes(c.any));
  if (!c.not) return comparisonNode(c, false, blocks) ?? newComparison("");
  if (c.not.any) return newNest("none", nodes(c.not.any));
  const negated = c.not.field && comparisonNode(c.not, true, blocks);
  return negated || newNest("none", [toNode(c.not, blocks)]);
}

// toDraft shows a rule of the config file as blocks.
export function toDraft(source: Source, blocks: Blocks): Draft {
  const { include = [], exclude = [] } = source.libraries;
  const everything = !include.length || include.includes("*");
  let mode: Draft["mode"] = everything ? "all" : "include";
  if (exclude.length) mode = everything ? "exclude" : "both";
  return {
    name: source.name,
    for: source.for,
    servers: source.servers,
    mode,
    include: everything ? [] : include,
    exclude,
    manager: source.manager,
    grace: amount(source.gracePeriod),
    missing: source.missingWatchData,
    absent: source.notInManager,
    seeding: source.stillSeeding,
    returning: source.returningSeries,
    ways: (source.when.any ?? [source.when]).map((c) =>
      newWay(c.all ? c.all.map((c) => toNode(c, blocks)) : [toNode(c, blocks)]),
    ),
    steps: source.steps.map(({ name, value }) => newStep(name, value)),
  };
}

const word = /^[A-Za-z][\w ./-]*$/;
const reserved = /^(true|false|null|yes|no|on|off|y|n)$/i;
const yamlText = (text: string) =>
  word.test(text) && !reserved.test(text) && !/\s$/.test(text)
    ? text
    : JSON.stringify(text);
const yamlList = (list: string[]) => `[${list.map(yamlText).join(", ")}]`;

const periodText = ({ n, unit }: Amount) =>
  /^\d{1,4}$/.test(n) && unit ? n + unit : "";
const sizeText = ({ n, unit }: Amount) =>
  /^\d+(\.\d+)?$/.test(n) && unit ? `${n} ${unit}` : "";

// operandYaml returns nothing if the comparison isn't finished.
function operandYaml(c: Comparison, op: Op, blocks: Blocks) {
  const text = c.text.trim();
  const value = (yaml: string) => yaml && `, value: ${yaml}`;
  switch (op.with) {
    case "none":
      return "";
    case "period":
      return value(periodText(c));
    case "size":
      return value(sizeText(c));
    case "yes":
      return value("true");
    case "no":
      return value("false");
    case "list": {
      const list = splitList(text);
      return value(list.length ? yamlList(list) : "");
    }
    case "text":
      return value(text && yamlText(text));
    case "number":
      return value(text && String(Number(text)));
    case "date":
      return value(text);
    default:
      if (text.startsWith("@")) return `, group: ${yamlText(text.slice(1))}`;
      return blocks.fields[text] ? `, other: ${text}` : "";
  }
}

function comparisonYaml(c: Comparison, blocks: Blocks) {
  const op = opOf(c, blocks);
  if (!op) return { text: `{ field: ${c.field}, is: ? }`, done: false };
  const operand = operandYaml(c, op, blocks);
  const done = op.with === "none" || operand !== "";
  const text = `{ field: ${c.field}, is: ${op.is}${done ? operand : ", value: ?"} }`;
  return { text: op.not ? `{ not: ${text} }` : text, done };
}

const indent = (lines: string[]) => lines.map((line) => "  " + line);

function nodeYaml(node: Node, blocks: Blocks): string[] {
  if (!isNest(node)) return [comparisonYaml(node, blocks).text];
  const items = node.items.flatMap((item) =>
    nodeYaml(item, blocks).map((line, i) => (i ? "  " : "- ") + line),
  );
  return node.group === "none"
    ? ["not:", ...indent(["any:", ...indent(items)])]
    : [`${node.group}:`, ...indent(items)];
}

function librariesYaml({ mode, include, exclude }: Draft) {
  const only = `include: ${yamlList(include)}`;
  const except = `exclude: ${yamlList(exclude)}`;
  switch (mode) {
    case "":
      return "?";
    case "all":
      return '{ include: ["*"] }';
    case "include":
      return `{ ${only} }`;
    case "exclude":
      return `{ ${except} }`;
    case "both":
      return `{ ${only}, ${except} }`;
  }
}

// ruleLines writes the rule as an item of the rules list in the config file.
export function ruleLines(draft: Draft, blocks: Blocks): string[] {
  const name = draft.name.trim();
  const steps = [
    ...draft.steps.filter(({ step }) => isEarly(step)),
    ...draft.steps.filter(({ step }) => !isEarly(step)),
  ].map(({ step, value }) => {
    if (!stepLabels[step]?.value) return step;
    return `{ ${step}: ${value.trim() ? yamlText(value.trim()) : "?"} }`;
  });
  const lines = [
    `name: ${name ? yamlText(name) : "?"}`,
    `for: ${draft.for || "?"}`,
    `servers: ${draft.servers.length ? yamlList(draft.servers) : "?"}`,
    `libraries: ${librariesYaml(draft)}`,
    `manager: ${draft.manager ? yamlText(draft.manager) : "?"}`,
    `grace_period: ${periodText(draft.grace) || "?"}`,
    `missing_watch_data: ${draft.missing || "?"}`,
    `not_in_manager: ${draft.absent || "?"}`,
    `still_seeding: ${draft.seeding || "?"}`,
  ];
  if (draft.for === "series")
    lines.push(`returning_series: ${draft.returning || "?"}`);
  lines.push(`steps: ${steps.length ? `[${steps.join(", ")}]` : "?"}`);

  const ways = draft.ways
    .filter(({ items }) => items.length)
    .map(({ items }) =>
      items.length === 1 && items[0] ? items[0] : newNest("all", items),
    );
  const root = ways.length > 1 ? newNest("any", ways) : ways[0];
  if (!root) lines.push("when: ?");
  else if (isNest(root)) lines.push("when:", ...indent(nodeYaml(root, blocks)));
  else lines.push(`when: ${nodeYaml(root, blocks)[0]}`);
  return lines.map((line, i) => (i ? "    " : "  - ") + line);
}

export interface Need {
  text: string;
  // Whether it decides which titles leave.
  decides: boolean;
}

// needs returns what is missing before the config file can have the rule. Taken
// has the names of the other rules.
export function needs(draft: Draft, taken: string[], blocks: Blocks): Need[] {
  const list: Need[] = [];
  const need = (missing: boolean, text: string, decides = false) => {
    if (missing) list.push({ text, decides });
  };
  const kind = draft.for;
  const name = draft.name.trim();
  need(!name, "A name");
  need(taken.includes(name), "A name that no other rule has");
  need(!kind, "What the rule is for", true);
  need(!draft.servers.length, "A media server", true);
  const { mode, include, exclude } = draft;
  need(
    !mode ||
      ((mode === "include" || mode === "both") && !include.length) ||
      ((mode === "exclude" || mode === "both") && !exclude.length),
    "Which libraries it covers",
    true,
  );
  need(!draft.manager, "The Sonarr or Radarr that has the titles", true);

  let empty = 0;
  let open = 0;
  let wrong = 0;
  const works = (field: string) => worksFor(blocks.fields[field]?.for, kind);
  const walk = (node: Node) => {
    if (isNest(node)) {
      if (!node.items.length) empty++;
      node.items.forEach(walk);
    } else if (
      !works(node.field) ||
      (blocks.fields[node.text] &&
        ["field", "people"].includes(opOf(node, blocks)?.with ?? "") &&
        !works(node.text))
    ) {
      wrong++;
    } else if (!comparisonYaml(node, blocks).done) {
      open++;
    }
  };
  draft.ways.forEach(({ items }) => items.forEach(walk));
  const used = draft.ways.filter(({ items }) => items.length).length;
  need(!used, "At least one condition", true);
  need(used > 0 && used < draft.ways.length, "A condition in every way", true);
  need(
    open > 0,
    open === 1 ? "The rest of one condition" : `The rest of ${open} conditions`,
    true,
  );
  need(empty > 0, "A condition in every group", true);
  need(
    wrong > 0,
    `Another condition instead of ${wrong === 1 ? "the one that doesn't" : "those that don't"} work for ${kind}`,
    true,
  );

  const has = (...names: string[]) =>
    draft.steps.filter(({ step }) => names.includes(step));
  need(!periodText(draft.grace), "How long titles wait");
  need(!draft.steps.length, "What happens to the titles");
  need(
    draft.steps.some(
      ({ step, value }) => stepLabels[step]?.value && !value.trim(),
    ),
    "The rest of a step",
  );
  need(
    has("add_tag").some(({ value }) => /[^a-z0-9-]/.test(value.trim())),
    "A tag with only lowercase letters, numbers and -",
  );
  need(
    has("tag_while_waiting").length > 0 &&
      name !== "" &&
      !/[a-z0-9]/i.test(name.normalize("NFD")),
    "A name with letters from a to z or numbers, which the tag gets",
  );
  need(
    new Set(has("set_quality_profile").map(({ value }) => value.trim())).size >
      1,
    "Only one quality profile",
  );
  need(
    draft.steps.some(({ step }) => !worksFor(blocks.steps[step], kind)),
    `Only steps that work for ${kind}`,
  );
  need(
    has("delete").length > 0 &&
      has("set_quality_profile", "add_tag").length > 0,
    "Either deleting, or a tag or quality profile. Nothing is left to change after deleting",
  );
  need(
    !has("delete").length &&
      (draft.absent === "delete_from_server" ||
        draft.seeding === "remove_torrent"),
    "The step that deletes, since a special case deletes too",
  );
  need(
    !draft.missing ||
      !draft.absent ||
      !draft.seeding ||
      (kind === "series" && !draft.returning),
    "What to do in special cases",
    true,
  );
  return list;
}

// trialYaml writes the rule for the preview, which works without a name, a
// wait and steps. It returns nothing if something that decides is missing.
export function trialYaml(draft: Draft, missing: Need[], blocks: Blocks) {
  if (missing.some(({ decides }) => decides)) return "";
  const complete = missing.length
    ? {
        ...draft,
        name: "This rule",
        grace: { n: "0", unit: "d" },
        steps: [newStep("delete")],
      }
    : draft;
  return ruleLines(complete, blocks)
    .map((line) => line.slice(4))
    .join("\n");
}
