<script lang="ts">
  import type { Snippet } from "svelte";
  import type { Title } from "./api";

  let {
    title,
    big = false,
    children,
  }: {
    title: Pick<Title, "name" | "poster">;
    big?: boolean;
    children?: Snippet;
  } = $props();

  // The poster that couldn't be loaded. Another one still can be.
  let broken = $state<string>();

  // Without a poster, each title gets a colour of its own.
  const hue = $derived(
    [...title.name].reduce((h, c) => (h * 31 + c.charCodeAt(0)) % 360, 7),
  );
</script>

<span class={["poster", { big }]} style:--h={hue}>
  <span class="name" aria-hidden="true">{title.name}</span>
  {#if title.poster && title.poster !== broken}
    <!-- Without .jpg, CrowdSec sees many posters at once as a crawler. -->
    <img
      src="/api/posters/{title.poster}.jpg"
      alt=""
      loading="lazy"
      decoding="async"
      fetchpriority="low"
      onerror={() => (broken = title.poster)}
    />
  {/if}
  {@render children?.()}
</span>
