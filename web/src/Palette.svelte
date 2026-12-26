<script lang="ts">
  import { blockElement, type Board, type Made } from "./board.svelte";
  import {
    fieldGroups,
    fieldLabel,
    fieldLook,
    stepLabels,
    worksFor,
  } from "./blocks";
  import Icon from "./Icon.svelte";

  let { board }: { board: Board } = $props();

  interface Entry {
    label: string;
    look: string;
    icon: string;
    made: Made;
  }

  let search = $state("");
  // Only narrow screens hide the list.
  let open = $state(false);

  const sections = $derived.by(() => {
    const { blocks, draft } = board;
    const group = (label: string, group: "any" | "none"): Entry => ({
      label,
      look: "group",
      icon: "group",
      made: { group },
    });
    const list: [string, Entry[]][] = [
      ...fieldGroups.map(([name, fields]): [string, Entry[]] => [
        name,
        fields
          .filter((field) => worksFor(blocks.fields[field]?.for, draft.for))
          .map((field) => ({
            label: fieldLabel(field),
            look: fieldLook(field),
            icon: fieldLook(field),
            made: { field },
          })),
      ]),
      [
        "Groups",
        [group("Any of these", "any"), group("None of these", "none")],
      ],
      [
        "Steps",
        Object.entries(stepLabels)
          .filter(
            ([step]) =>
              blocks.steps[step] && worksFor(blocks.steps[step], draft.for),
          )
          .map(([step, { label }]) => ({
            label,
            look: "step",
            icon: step,
            made: { step },
          })),
      ],
    ];
    const wanted = search.trim().toLowerCase();
    return list
      .map(([name, entries]): [string, Entry[]] => [
        name,
        entries.filter(({ label }) => label.toLowerCase().includes(wanted)),
      ])
      .filter(([, entries]) => entries.length);
  });

  async function add(made: Made) {
    open = false;
    const block = await blockElement(board.add(made));
    block?.scrollIntoView({ block: "center" });
    block
      ?.querySelector<HTMLElement>("select, input")
      ?.focus({ preventScroll: true });
  }
</script>

<section class={["box side palette", { open }]}>
  <h2>Blocks</h2>
  <button class="toggle" aria-expanded={open} onclick={() => (open = !open)}>
    {open ? "Close the list" : "Add a block"}
  </button>
  <p class="muted">Drag a block into the rule, or click it to add it.</p>
  <input
    type="search"
    placeholder="Find a block"
    aria-label="Find a block"
    bind:value={search}
  />
  <div>
    {#each sections as [name, entries] (name)}
      <h3>{name}</h3>
      <ul>
        {#each entries as { label, look, icon, made } (label)}
          <li>
            <button
              draggable="true"
              onclick={() => add(made)}
              ondragstart={(e) => board.start(e, made)}
              ondragend={board.stop}
            >
              <span class="about-{look}"><Icon name={icon} />{label}</span>
            </button>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="muted none">No block has that name.</p>
    {/each}
  </div>
</section>
