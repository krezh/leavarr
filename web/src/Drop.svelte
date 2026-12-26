<script lang="ts" generics="T extends { id: number }">
  import type { Snippet } from "svelte";
  import type { Board } from "./board.svelte";

  let {
    board,
    items,
    place,
    join,
    hint,
    block,
  }: {
    board: Board;
    items: T[];
    place: string;
    join: string;
    hint: string;
    block: Snippet<[T]>;
  } = $props();

  const mark = $derived(board.mark?.place === place ? board.mark.index : -1);
</script>

<div class="drop" data-place={place}>
  {#each items as item, i (item.id)}
    {#if i}<span class="join">{join}</span>{/if}
    {#if mark === i}<div class="mark"></div>{/if}
    {@render block(item)}
  {:else}
    <div class="hint">{hint}</div>
  {/each}
  {#if mark === items.length}<div class="mark"></div>{/if}
</div>
