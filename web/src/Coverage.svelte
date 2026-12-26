<script lang="ts">
  import type { RuleKind } from "./api";
  import type { Board } from "./board.svelte";
  import Choice from "./Choice.svelte";

  let { board }: { board: Board } = $props();

  const draft = $derived(board.draft);
  const kinds: [RuleKind, string][] = [
    ["movies", "Movies"],
    ["series", "Whole series"],
    ["seasons", "Seasons"],
    ["episodes", "Episodes"],
  ];

  const managersOf = (kind: RuleKind) =>
    board.blocks.managers.filter(
      (m) => (m.kind === "radarr") === (kind === "movies"),
    );

  function chooseKind(kind: RuleKind) {
    draft.for = kind;
    if (!managersOf(kind).some(({ name }) => name === draft.manager)) {
      draft.manager = "";
      draft.include = [];
      draft.exclude = [];
    }
    if (kind !== "series") draft.returning = "";
    if (kind === "seasons" || kind === "episodes") {
      if (draft.absent === "delete_from_server") draft.absent = "";
      if (draft.seeding === "remove_torrent") draft.seeding = "";
    }
  }

  const same = (a: string) => (b: string) =>
    a.toLowerCase() === b.toLowerCase();

  // What the servers have, and the names and patterns that they don't.
  function librariesFor(chosen: string[]) {
    const { servers } = board.blocks;
    const kind = draft.for === "movies" ? "movies" : "series";
    const known = !draft.for
      ? []
      : servers
          .filter(
            ({ name }) => !draft.servers.length || draft.servers.includes(name),
          )
          .flatMap((server) => server[kind]);
    return [
      ...new Set([
        ...known,
        ...chosen.filter((name) => !known.some(same(name))),
      ]),
    ];
  }

  const toggle = (list: string[], name: string, on: boolean) =>
    on ? [...list, name] : list.filter((other) => !same(name)(other));

  function chooseMode(mode: string) {
    const chosen = draft.include.length ? draft.include : draft.exclude;
    if (mode === "both") return;
    draft.mode = mode as typeof draft.mode;
    draft.include = mode === "include" ? chosen : [];
    draft.exclude = mode === "exclude" ? chosen : [];
  }

  function addPattern(input: HTMLInputElement, list: "include" | "exclude") {
    const pattern = input.value.trim();
    if (pattern && !draft[list].some(same(pattern)))
      draft[list] = [...draft[list], pattern];
    input.value = "";
  }
</script>

{#snippet libraries(list: "include" | "exclude")}
  {#each librariesFor(draft[list]) as name (name)}
    <label class="pick">
      <input
        type="checkbox"
        checked={draft[list].some(same(name))}
        onchange={(e) =>
          (draft[list] = toggle(draft[list], name, e.currentTarget.checked))}
      />
      {name}
    </label>
  {/each}
  <input
    aria-label="Another name or pattern"
    placeholder="Another name or pattern"
    onchange={(e) => addPattern(e.currentTarget, list)}
  />
{/snippet}

<section class="part">
  <h2>What it covers</h2>
  <div class="fields">
    <span>Rule for</span>
    <div class="row kinds">
      {#each kinds as [kind, label] (kind)}
        <label class="pick">
          <input
            type="radio"
            name="for"
            checked={draft.for === kind}
            onchange={() => chooseKind(kind)}
          />
          {label}
        </label>
      {/each}
    </div>
    <span>On</span>
    <div class="row">
      {#each board.blocks.servers as { name, label } (name)}
        <label class="pick">
          <input
            type="checkbox"
            checked={draft.servers.includes(name)}
            onchange={(e) =>
              (draft.servers = toggle(
                draft.servers,
                name,
                e.currentTarget.checked,
              ))}
          />
          {label}
        </label>
      {/each}
    </div>
    <span>Libraries</span>
    <div class="row">
      <Choice
        value={draft.mode}
        label="Libraries"
        options={[
          ["all", "All of them"],
          ["include", "Only these"],
          ["exclude", "All except these"],
          ...(draft.mode === "both"
            ? [["both", "Only these, with exceptions"] as [string, string]]
            : []),
        ]}
        choose={chooseMode}
      />
      {#if draft.mode === "include" || draft.mode === "both"}
        {@render libraries("include")}
      {/if}
      {#if draft.mode === "both"}<span class="muted">except</span>{/if}
      {#if draft.mode === "exclude" || draft.mode === "both"}
        {@render libraries("exclude")}
      {/if}
    </div>
    <span>Files are in</span>
    <div class="row">
      {#if draft.for}
        <Choice
          value={draft.manager}
          label="Sonarr or Radarr"
          options={managersOf(draft.for).map(({ name, label }) => [
            name,
            label,
          ])}
          choose={(manager) => (draft.manager = manager)}
        />
      {:else}
        <span class="muted">Choose what the rule is for first</span>
      {/if}
    </div>
  </div>
</section>
