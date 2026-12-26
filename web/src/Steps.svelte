<script lang="ts">
  import * as api from "./api";
  import Block from "./Block.svelte";
  import type { Board } from "./board.svelte";
  import { isEarly, stepLabels, worksFor, type Step } from "./blocks";
  import Drop from "./Drop.svelte";

  let {
    board,
    manager,
    place,
    hint,
  }: {
    board: Board;
    // The Sonarr or Radarr that has the titles.
    manager: string;
    // Whether the steps happen while the titles wait.
    place: "early" | "late";
    hint: string;
  } = $props();

  const kind = $derived(board.draft.for);

  function labelOf(step: string) {
    if (step !== "delete") return stepLabels[step]?.label ?? step;
    return kind === "seasons" || kind === "episodes"
      ? `Delete the ${api.units[kind]} in ${manager} with its files`
      : `Delete it from ${manager} with its files`;
  }
</script>

<Drop
  {board}
  items={board.draft.steps.filter(
    ({ step }) => isEarly(step) === (place === "early"),
  )}
  {place}
  join="and"
  {hint}
>
  {#snippet block(item: Step)}
    {const label = $derived(labelOf(item.step))}
    {const placeholder = $derived(stepLabels[item.step]?.value)}
    <Block {board} id={item.id} name={label} icon={item.step} look="step">
      <b>{label}</b>
      {#if placeholder}
        <input
          {placeholder}
          aria-label={label}
          class={{ need: !item.value.trim() }}
          bind:value={item.value}
        />
      {/if}
      {#if !worksFor(board.blocks.steps[item.step], kind)}
        <span class="problem">doesn't work for {kind}</span>
      {/if}
    </Block>
  {/snippet}
</Drop>
