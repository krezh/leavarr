<script lang="ts">
  import { tick } from "svelte";
  import {
    countText,
    leavesIn,
    protectionText,
    size,
    timeLeft,
    totalSize,
    votesText,
    type Result,
    type Rule,
    type Title,
    type Titles,
  } from "./api";
  import Panel from "./Panel.svelte";
  import Poster from "./Poster.svelte";
  import Way from "./Way.svelte";

  let {
    titles,
    rules,
    admin,
    now,
    filter,
    linked,
    changed,
  }: {
    titles: Titles;
    rules: Rule[];
    admin: boolean;
    now: number;
    filter?: { rule: string; way: number };
    linked: string;
    changed: () => Promise<void>;
  } = $props();

  const pageSize = 120;
  const allTabs = [
    ["leaving", "Leaving"],
    ["protected", "Protected"],
    ["leftOut", "Left out"],
    ["all", "All titles"],
  ] as const;

  const tabs = $derived(allTabs.filter(([id]) => admin || id !== "leftOut"));

  let search = $state("");
  // svelte-ignore state_referenced_locally
  let rule = $state(filter?.rule ?? "");
  // Only the titles that leave in this way, if it isn't 0.
  // svelte-ignore state_referenced_locally
  let way = $state(filter?.way ?? 0);
  let library = $state("");
  let sort = $state("size");
  // svelte-ignore state_referenced_locally
  let tab = $state<(typeof allTabs)[number][0]>(linked ? "all" : "leaving");
  // svelte-ignore state_referenced_locally
  let open = $state(linked);
  // The identity of the open title. The key can become that of another one.
  let identity = $state("");
  let limit = $state(pageSize);

  // Posters fill the width while the panel is closed, and keep that size when
  // it opens. These match the grid in app.css.
  const smallestTile = 13;
  const gap = 1.5;
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize);
  let width = $state(0);
  const tile = $derived.by(() => {
    const available = width / rem + gap;
    const columns = Math.max(1, Math.floor(available / (smallestTile + gap)));
    return Math.floor((available / columns - gap) * 1000) / 1000;
  });

  interface Entry {
    title: Title;
    result: Result;
  }

  const bySize = (a: Entry, b: Entry) => b.result.size - a.result.size;
  // Titles that nobody watched come first.
  const time = (at?: string) => (at ? Date.parse(at) : 0);
  // Titles that don't leave come last.
  const day = (leaves?: string) =>
    leaves ? new Date(leaves).setHours(0, 0, 0, 0) : Number.MAX_SAFE_INTEGER;
  const sorts: Record<string, (a: Entry, b: Entry) => number> = {
    size: bySize,
    leaves: (a, b) =>
      day(a.result.leaves) - day(b.result.leaves) || bySize(a, b),
    watched: (a, b) =>
      time(a.title.lastWatched) - time(b.title.lastWatched) || bySize(a, b),
    votes: (a, b) =>
      (b.title.votes?.count ?? 0) - (a.title.votes?.count ?? 0) || bySize(a, b),
    name: (a, b) => a.title.name.localeCompare(b.title.name),
  };

  const leaving = $derived(
    titles.titles.filter((t) => t.results[0].state === "leaving"),
  );
  const libraries = $derived(
    [...new Set(titles.titles.flatMap((t) => t.libraries))].sort((a, b) =>
      a.localeCompare(b),
    ),
  );
  const found = $derived.by(() => {
    const text = search.trim().toLowerCase();
    const list: Entry[] = [];
    for (const title of titles.titles) {
      const result = rule
        ? title.results.find((r) => r.rule === rule)
        : title.results[0];
      if (!result || (way && !leavesIn(result, way))) continue;
      if (text && !title.name.toLowerCase().includes(text)) continue;
      if (library && !title.libraries.includes(library)) continue;
      list.push({ title, result });
    }
    return list.sort(sorts[sort]);
  });
  const lists = $derived({
    leaving: found.filter((e) => e.result.state === "leaving"),
    protected: found.filter((e) =>
      e.title.protections?.some((p) => p.state !== "denied"),
    ),
    leftOut: found.filter((e) => e.result.state === "leftOut"),
    all: found,
  });
  const shown = $derived(lists[tab]);
  const groups = $derived.by((): [string, Entry[]][] => {
    if (tab !== "leftOut") return [["", shown.slice(0, limit)]];
    const reasons = [...new Set(shown.map((e) => e.result.reason ?? ""))];
    return reasons.map((reason) => [
      reason,
      shown.filter((e) => e.result.reason === reason),
    ]);
  });
  const checks = $derived(
    way ? rules.find((r) => r.name === rule)?.ways[way - 1] : undefined,
  );
  const notice = $derived(
    !rules.length
      ? "The config file has no rules, so nothing leaves."
      : {
          off: "This is only a preview. The config file doesn't let Leavarr remove anything.",
          paused: "Removal is paused, so nothing is removed right now.",
          on: "Leavarr removes a title when its time is up.",
        }[titles.removal],
  );
  const named = $derived(titles.titles.find((t) => t.key === open));
  const opened = $derived(
    !identity || named?.identity === identity ? named : undefined,
  );

  $effect(() => {
    if (opened) identity = opened.identity;
    else if (named) open = identity = "";
  });

  $effect(() => {
    void [search, rule, way, library, sort, tab];
    limit = pageSize;
  });

  const tileOf = (key: string) =>
    document.querySelector<HTMLElement>(`[data-key="${CSS.escape(key)}"]`);

  async function toggle(key: string) {
    open = open === key ? "" : key;
    identity = "";
    await tick();
    if (open)
      document
        .querySelector<HTMLElement>("aside .close")
        ?.focus({ preventScroll: true });
    tileOf(key)?.scrollIntoView({ block: "nearest" });
  }

  async function close() {
    const key = open;
    open = identity = "";
    await tick();
    tileOf(key)?.focus();
  }

  function more(node: HTMLElement) {
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting) limit += pageSize;
      },
      { rootMargin: "1000px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }

  function describe({ state, reason }: Result) {
    if (state === "leaving") return "Leaving";
    if (state === "stays") return "Stays";
    const text = reason ?? "";
    return `Left out, ${text.charAt(0).toLowerCase()}${text.slice(1)}`;
  }
</script>

<svelte:window
  onkeydown={(e) => {
    if (e.key === "Escape" && open) close();
  }}
/>

<h1>
  {countText(leaving.map((t) => t.results[0]))} leaving, freeing {totalSize(
    leaving,
  )}
</h1>
<p class="muted">{notice}</p>
{#each titles.warnings as warning, i (i)}
  <p class="warnings">{warning}</p>
{/each}
<div class="filters">
  <input
    type="search"
    placeholder="Search all titles"
    aria-label="Search all titles"
    bind:value={search}
  />
  <select aria-label="Rule" bind:value={rule} onchange={() => (way = 0)}>
    <option value="">All rules</option>
    {#each rules as { name } (name)}<option value={name}>{name}</option>{/each}
  </select>
  <select aria-label="Library" bind:value={library}>
    <option value="">All libraries</option>
    {#each libraries as name (name)}<option value={name}>{name}</option>{/each}
  </select>
  <select aria-label="Sort by" bind:value={sort}>
    <option value="size">Largest first</option>
    <option value="leaves">Leaving soonest</option>
    {#if admin}<option value="watched">Longest unwatched first</option>{/if}
    <option value="votes">Most votes first</option>
    <option value="name">By name</option>
  </select>
</div>

{#if checks}
  <div class="only">
    <span class="muted">Only</span>
    <Way {checks} />
    <button class="link" onclick={() => (way = 0)}>Show all of {rule}</button>
  </div>
{/if}

<div class="tabs" role="tablist">
  {#each tabs as [id, name] (id)}
    <button role="tab" aria-selected={tab === id} onclick={() => (tab = id)}>
      {name}<span>{lists[id].length.toLocaleString("en")}</span>
    </button>
  {/each}
</div>
<div
  class={["layout", { open: opened }]}
  bind:clientWidth={width}
  style:--tile="{tile}rem"
>
  <div>
    {#each groups as [reason, entries] (reason)}
      {#if reason}
        <h2 class="group">{reason} <span>{entries.length}</span></h2>
      {/if}
      <ul class="grid">
        {#each entries as { title, result } (title.key)}
          <li>
            <button
              class="tile"
              data-key={title.key}
              aria-pressed={open === title.key}
              onclick={() => toggle(title.key)}
            >
              <Poster {title}>
                <span class="badges num">
                  {#if result.leaves}
                    <span class="left">{timeLeft(result.leaves, now)}</span>
                  {/if}
                  {#if result.size}
                    <span class="size">{size(result.size)}</span>
                  {/if}
                </span>
              </Poster>
              <span class="t">
                {title.name}
                {#if title.year}<span class="year">{title.year}</span>{/if}
              </span>
              {#if tab === "all" || tab === "protected"}
                <span class="state {result.state}">{describe(result)}</span>
              {/if}
              {#each title.protections as protection (protection.id)}
                <small>{protectionText(protection)}</small>
              {/each}
              {#if title.votes}<small>{votesText(title.votes)}</small>{/if}
              {#if result.why}<span class="why">{result.why}</span>{/if}
              {#if result.detail}<small>{result.detail}</small>{/if}
              {#if result.state === "stays"}
                <small>
                  {result.rule
                    ? "Nothing in the rule matches"
                    : "No rule covers it"}
                </small>
              {/if}
            </button>
          </li>
        {/each}
      </ul>
    {/each}
    {#if !shown.length}
      <p class="empty">
        {search && found.length
          ? "Found under All titles, not here."
          : "No titles here."}
      </p>
    {:else if tab !== "leftOut" && shown.length > limit}
      {#key limit}<div class="more" {@attach more}></div>{/key}
    {/if}
  </div>
  {#if opened}
    <Panel title={opened} {titles} {admin} {now} {changed} {close} />
  {/if}
</div>
