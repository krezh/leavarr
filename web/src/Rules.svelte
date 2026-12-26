<script lang="ts">
  import {
    getBlocks,
    leavesIn,
    plural,
    totalSize,
    units,
    type Blocks,
    type Rule,
    type Titles,
  } from "./api";
  import Editor from "./Editor.svelte";
  import Icon from "./Icon.svelte";
  import Way from "./Way.svelte";

  let {
    rules,
    titles,
    editable,
    show,
    failure,
  }: {
    rules?: Rule[];
    titles?: Titles;
    editable: boolean;
    // Shows the titles that leave in one way.
    show: (rule: string, way: number) => void;
    failure: (e: unknown) => void;
  } = $props();

  // A new rule isn't one of the rules yet.
  let editing = $state.raw<{ rule?: Rule; blocks: Blocks }>();

  async function edit(rule?: Rule) {
    try {
      editing = { rule, blocks: await getBlocks() };
      scrollTo(0, 0);
    } catch (e) {
      failure(e);
    }
  }

  // waysOf also counts the titles that leave in each way.
  const waysOf = (rule: Rule) =>
    rule.ways.map((checks, i) => ({
      checks,
      count: resultsOf(rule).reduce((n, r) => n + leavesIn(r, i + 1), 0),
    }));

  const resultsOf = (rule: Rule) =>
    titles?.titles.flatMap((t) =>
      t.results.filter((r) => r.rule === rule.name && r.state === "leaving"),
    ) ?? [];

  function summary(rule: Rule) {
    const list = resultsOf(rule);
    const count = list.reduce((n, r) => n + (r.count ?? 1), 0);
    return `${plural(count, units[rule.for])} leaving, ${totalSize(list)}`;
  }
</script>

{#if editing}
  <Editor
    {...editing}
    names={rules?.map(({ name }) => name) ?? []}
    {titles}
    close={() => (editing = undefined)}
  />
{:else}
  <div class="heading">
    <h1>Rules</h1>
    {#if editable}
      <button class="btn" onclick={() => edit()}>New rule</button>
    {/if}
  </div>
  <p class="muted">
    {#if editable}
      These come from the config file. Edit a rule here to try changes, then
      copy it back to the file.
    {:else}
      These decide which titles leave.
    {/if}
  </p>
  {#if rules && !rules.length}
    <p class="empty">The config file has no rules.</p>
  {/if}
  <div class="rules">
    {#each rules as rule (rule.name)}
      <section class="card">
        <header>
          <h2>{rule.name}</h2>
          {#if titles?.ready}
            <span class="muted">{summary(rule)}</span>
          {/if}
          {#if editable}
            <button class="btn" onclick={() => edit(rule)}>Edit</button>
          {/if}
        </header>
        {#each rule.problems as problem (problem)}
          <p class="problem">This rule does nothing: {problem}.</p>
        {/each}
        <h3>
          {rule.for.charAt(0).toUpperCase() + rule.for.slice(1)} leave when {rule
            .ways.length > 1
            ? "any of these"
            : "this"} is true
        </h3>
        <ul class="ways">
          {#each waysOf(rule) as { checks, count }, i (i)}
            <li>
              <Way {checks} />
              {#if editable && titles?.ready}
                {#if count}
                  <button
                    class="link num"
                    onclick={() => show(rule.name, i + 1)}
                  >
                    {plural(count, units[rule.for])}
                  </button>
                {:else}
                  <span class="muted num">{plural(0, units[rule.for])}</span>
                {/if}
              {/if}
            </li>
          {/each}
        </ul>
        <div class="then">
          {#each rule.before ?? [] as { kind, text }, i (i)}
            <span class="step"><Icon name={kind} />{text}</span>
            <span class="and"><Icon name="next" /></span>
          {/each}
          <span class="step"><Icon name="time" />Wait {rule.wait}</span>
          <span class="and"><Icon name="next" /></span>
          {#each rule.steps as { kind, text }, i (i)}
            {#if i}<span class="and">and</span>{/if}
            <span class="step"><Icon name={kind} />{text}</span>
          {/each}
        </div>
        <dl class="notes">
          {#each rule.notes as { label, value } (label)}
            <dt>{label}</dt>
            <dd>{value}</dd>
          {/each}
        </dl>
      </section>
    {/each}
  </div>
{/if}
