<script lang="ts">
  import { copy } from "./api";
  import type { Need } from "./blocks";
  import Icon from "./Icon.svelte";

  let {
    name,
    lines,
    saved,
    missing,
    valid,
  }: {
    name: string;
    lines: string[];
    // The lines of the rule in the config file, unless it is new.
    saved?: string[];
    missing: Need[];
    valid: boolean;
  } = $props();

  const yaml = $derived(lines.join("\n") + "\n");
  const ready = $derived(valid && !missing.length);
  let copied = $state("");

  $effect(() => {
    void yaml;
    copied = "";
  });

  function download() {
    const file = new Blob([`rules:\n${yaml}`], { type: "application/yaml" });
    const words = name.toLowerCase().match(/[\p{L}\p{N}]+/gu);
    const link = document.createElement("a");
    link.href = URL.createObjectURL(file);
    link.download = `${words?.join("-") ?? "rule"}.yaml`;
    link.click();
    URL.revokeObjectURL(link.href);
  }

  // Lines that are too long continue below their text.
  const indentOf = (line: string) =>
    `${(/^[ -]*/.exec(line)?.[0].length ?? 0) + 2}ch`;
</script>

<section class="box">
  <h2>YAML</h2>
  <p class="muted">
    {#if !saved}
      This follows the blocks.
    {:else if saved.join() === lines.join()}
      The same as in the config file.
    {:else}
      Green lines are different from the config file.
    {/if}
  </p>
  <div class="yaml">
    {#each lines as line, i (i)}
      <span
        class={{ new: saved && !saved.includes(line) }}
        style:--in={indentOf(line)}
      >
        {line}
      </span>
    {/each}
  </div>
  {#if missing.length}
    <h3>Still needed</h3>
    <ul class="missing">
      {#each missing as { text } (text)}
        <li><Icon name="warn" />{text}</li>
      {/each}
    </ul>
  {/if}
  <div class="out">
    <button
      class="btn main"
      disabled={!ready}
      onclick={async () => (copied = await copy(yaml))}
    >
      {copied || "Copy YAML"}
    </button>
    <button class="btn" disabled={!ready} onclick={download}>
      Download file
    </button>
  </div>
</section>
