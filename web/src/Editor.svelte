<script lang="ts">
  import * as api from "./api";
  import AmountInput from "./AmountInput.svelte";
  import { Board } from "./board.svelte";
  import { needs, periodUnits, ruleLines, toDraft, trialYaml } from "./blocks";
  import Choice from "./Choice.svelte";
  import Conditions from "./Conditions.svelte";
  import Coverage from "./Coverage.svelte";
  import Export from "./Export.svelte";
  import Icon from "./Icon.svelte";
  import Palette from "./Palette.svelte";
  import Steps from "./Steps.svelte";

  let {
    rule,
    names,
    blocks,
    titles,
    close,
  }: {
    // Without it, the rule is new.
    rule?: api.Rule;
    // The names of all rules.
    names: string[];
    blocks: api.Blocks;
    titles?: api.Titles;
    close: () => void;
  } = $props();

  const typingDelay = 400;

  // svelte-ignore state_referenced_locally
  const board = new Board(rule, blocks);
  const draft = $derived(board.draft);
  let outcome = $state.raw<api.Effect>();
  let error = $state("");

  const saved = $derived(
    rule?.source && ruleLines(toDraft(rule.source, blocks), blocks),
  );
  const missing = $derived(
    needs(
      draft,
      names.filter((name) => name !== rule?.name),
      blocks,
    ),
  );
  const trial = $derived(trialYaml(draft, missing, blocks));

  const parts = $derived(draft.for === "seasons" || draft.for === "episodes");
  const unit = $derived(draft.for ? api.units[draft.for] : "title");
  const what = $derived(
    draft.for
      ? draft.for.charAt(0).toUpperCase() + draft.for.slice(1)
      : "Titles",
  );
  const manager = $derived.by(() => {
    if (!draft.for) return "Sonarr or Radarr";
    const chosen = blocks.managers.find(({ name }) => name === draft.manager);
    return chosen?.label ?? (draft.for === "movies" ? "Radarr" : "Sonarr");
  });

  $effect(() => {
    void titles;
    const body = trial;
    error = "";
    // It belongs to the rule before the last change.
    outcome = undefined;
    if (!body) return;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      api.tryRule(rule?.name ?? "", body, controller.signal).then(
        (result) => {
          if (!controller.signal.aborted) outcome = result;
        },
        (e) => {
          if (!controller.signal.aborted) error = api.message(e);
        },
      );
    }, typingDelay);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });

  // Groups in the only way can count as several ways.
  const leavesIn = (way: number) =>
    draft.ways.length > 1 ? outcome?.ways[way] : outcome?.titles;

  type Options = [string, string][];
  const seeding = $derived(
    (
      [
        ["wait", "It stays until that is done"],
        ["remove_torrent", "The torrent is removed too"],
        ["ignore", "The torrent stays as it is"],
      ] as Options
    ).filter(
      ([id]) =>
        id === "ignore" ||
        (blocks.torrents && !(parts && id === "remove_torrent")),
    ),
  );
  const absent = $derived<Options>([
    ["skip", "It stays"],
    ...(parts
      ? []
      : ([
          ["delete_from_server", "The media server deletes it"],
        ] satisfies Options)),
  ]);
</script>

<svelte:document ondragover={board.over} ondrop={board.drop} />

{#snippet special(
  key: "missing" | "absent" | "seeding" | "returning",
  label: string,
  options: Options,
)}
  <span>{label}</span>
  <div>
    <Choice
      value={draft[key]}
      {label}
      {options}
      choose={(value) => (draft[key] = value)}
    />
  </div>
{/snippet}

{#snippet changes(list: api.Effect["added"])}
  <ul>
    {#each list as { key, name, size } (key)}
      <li>{name}<span class="num">{api.size(size)}</span></li>
    {/each}
  </ul>
{/snippet}

<div class="builder">
  <div class="naming">
    <input
      class={["name", { need: !draft.name.trim() }]}
      aria-label="Name of the rule"
      placeholder="Name of the rule"
      bind:value={draft.name}
    />
    <button class="btn" onclick={() => board.reset()}>Undo changes</button>
    <button class="btn" onclick={close}>Close</button>
  </div>
  <div class="build">
    <Palette {board} />

    <div>
      <Coverage {board} />
      <div class="down"></div>
      <section class="part">
        <h2>
          {what} leave when {draft.ways.length > 1
            ? "any of these is true"
            : "this is true"}
        </h2>
        {#each draft.ways as { id, items }, i (id)}
          {#if i}<p class="or">or</p>{/if}
          <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
          <div
            class={["path", { on: board.active === id }]}
            onclick={() => (board.active = id)}
            onfocusin={() => (board.active = id)}
          >
            <header>
              <span class="muted">
                {draft.ways.length > 1 ? `Way ${i + 1}` : "All of these"}
              </span>
              <span class="num">
                {#if outcome?.ways.length && items.length}
                  {api.plural(leavesIn(i) ?? 0, unit)}
                {/if}
              </span>
              {#if draft.ways.length > 1}
                <button
                  class="x"
                  aria-label="Remove way {i + 1}"
                  onclick={(e) => {
                    e.stopPropagation();
                    board.removeWay(id);
                  }}
                >
                  <Icon name="cross" />
                </button>
              {/if}
            </header>
            <Conditions
              {board}
              {items}
              place="way-{id}"
              join="and"
              hint="Drag a condition here, or click one in the list of blocks"
            />
          </div>
        {/each}
        <button class="btn add" onclick={() => board.addWay()}>
          Add another way
        </button>
      </section>
      <div class="down"></div>
      <section class="part">
        <h2>Then</h2>
        <p class="when">While they wait</p>
        <Steps
          {board}
          {manager}
          place="early"
          hint="Nothing. Drag a collection or the time left here"
        />
        <div class="wait">
          <Icon name="time" />Wait
          <AmountInput
            bind:n={draft.grace.n}
            bind:unit={draft.grace.unit}
            label="How long titles wait"
            units={periodUnits}
          />
        </div>
        <p class="when">When the time is up</p>
        <Steps {board} {manager} place="late" hint="Drag a step here" />
      </section>
      <div class="down"></div>
      <section class="part">
        <h2>Special cases</h2>
        <div class="fields">
          {@render special("missing", "Not known who watched it", [
            ["skip", "It stays"],
            ["count_as_unwatched", "It counts as never watched"],
          ])}
          {@render special("absent", `Not in ${manager}`, absent)}
          {@render special("seeding", "A torrent still seeds", seeding)}
          {#if draft.for === "series"}
            {@render special("returning", "More episodes are coming", [
              ["wait", "It stays"],
              ["ignore", "It can leave anyway"],
            ])}
          {/if}
        </div>
      </section>
    </div>

    <div class="side right">
      <Export
        name={draft.name}
        lines={ruleLines(draft, blocks)}
        {saved}
        {missing}
        valid={outcome?.valid ?? false}
      />
      <section class="box effect" aria-live="polite">
        <h2>What it would do now</h2>
        {#if error}<p class="problem">{error}</p>{/if}
        {#each outcome?.problems as problem, i (i)}
          <p class="problem">{problem}</p>
        {/each}
        {#if !draft.ways.some(({ items }) => items.length)}
          <p class="muted">Add a condition to see what would leave.</p>
        {:else if !trial}
          <p class="muted">Add what is still needed to see what would leave.</p>
        {:else if !outcome && !error}
          <p class="muted">Checking…</p>
        {:else if outcome?.ways.length}
          <p>
            {api.plural(outcome.titles, unit)} leaving, freeing {api.size(
              outcome.size,
            )}
          </p>
          {#if !rule}
            {@render changes(outcome.added)}
          {:else}
            {#if outcome.added.length}
              <h3 class="plus">Also leaving with your changes</h3>
              {@render changes(outcome.added)}
            {/if}
            {#if outcome.removed.length}
              <h3 class="minus">No longer leaving</h3>
              {@render changes(outcome.removed)}
            {/if}
            {#if !outcome.added.length && !outcome.removed.length}
              <p class="muted">The same titles as before.</p>
            {/if}
          {/if}
        {/if}
      </section>
    </div>
  </div>
</div>
