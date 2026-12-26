<script lang="ts">
  import type { Check } from "./api";
  import Icon from "./Icon.svelte";

  let { checks }: { checks: Check[] } = $props();

  function split({ text, strong }: Check) {
    const at = strong ? text.indexOf(strong) : -1;
    if (!strong || at < 0) return [text, "", ""];
    return [text.slice(0, at), strong, text.slice(at + strong.length)];
  }
  const parts = $derived(
    checks.map((check) => ({ kind: check.kind, text: split(check) })),
  );
</script>

<div class="chips">
  {#each parts as { kind, text: [before, strong, after] }, i (i)}
    {#if i}<span class="and">and</span>{/if}
    <span class="chip about-{kind}">
      <Icon name={kind} />
      <span>{before}<b>{strong}</b>{after}</span>
    </span>
  {/each}
</div>
