<script lang="ts">
  import type { Snippet } from "svelte";
  import { blockElement, type Board } from "./board.svelte";
  import Icon from "./Icon.svelte";

  let {
    board,
    id,
    name,
    icon,
    look,
    children,
    inside,
  }: {
    board: Board;
    id: number;
    name: string;
    // A group has other blocks inside, and no icon.
    icon?: string;
    look?: string;
    children: Snippet;
    inside?: Snippet;
  } = $props();

  async function key(event: KeyboardEvent) {
    const by = { ArrowUp: -1, ArrowDown: 1 }[event.key];
    if (!by) return;
    event.preventDefault();
    board.move(id, by === 1 ? 1 : -1);
    const block = await blockElement(id);
    block?.querySelector<HTMLElement>(".grip")?.focus();
  }
</script>

{#snippet parts()}
  <button
    class="grip"
    aria-label="Move {name}, use the arrow keys"
    title="Drag to move"
    onpointerdown={() => (board.held = id)}
    onpointerup={board.stop}
    onkeydown={key}
  >
    <svg viewBox="0 0 24 36" aria-hidden="true">
      {#each [13, 18, 23] as y (y)}
        <circle cx="9" cy={y} r="1.4" /><circle cx="15" cy={y} r="1.4" />
      {/each}
    </svg>
  </button>
  {#if icon}<Icon name={icon} />{/if}
  <div class="row">{@render children()}</div>
  <button class="x" aria-label="Remove {name}" onclick={() => board.remove(id)}>
    <Icon name="cross" />
  </button>
{/snippet}

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class={[
    inside ? "nest" : "block",
    look && `about-${look}`,
    { drag: board.dragged === id },
  ]}
  data-block={id}
  draggable={board.held === id}
  ondragstart={(e) => board.start(e, id)}
  ondragend={board.stop}
>
  {#if inside}
    <div class="kind">{@render parts()}</div>
    {@render inside()}
  {:else}
    {@render parts()}
  {/if}
</div>
