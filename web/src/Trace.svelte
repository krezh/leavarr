<script lang="ts">
  import type { Trace as TraceData } from "./api";
  import Trace from "./Trace.svelte";

  let { trace }: { trace: TraceData } = $props();

  const marks = { yes: "✓", no: "✗", unknown: "?" };
  const groups = { all: "All of these", any: "Any of these", not: "Not this" };
</script>

<li class={trace.result}>
  <b role="img" aria-label={trace.result}>{marks[trace.result]}</b>
  {#if trace.group}
    <span>{groups[trace.group]}</span>
    <ul>
      {#each trace.children as child, i (i)}<Trace trace={child} />{/each}
    </ul>
  {:else}
    <span>{trace.text} <span>({trace.actual})</span></span>
  {/if}
</li>
