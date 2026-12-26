<script lang="ts">
  type Options = [string, string][];

  let {
    value,
    label,
    options,
    groups = [],
    none = "Choose…",
    choose,
  }: {
    value: string;
    label: string;
    options: Options;
    groups?: [string, Options][];
    none?: string;
    choose: (value: string) => void;
  } = $props();

  const known = $derived(
    [...options, ...groups.flatMap(([, list]) => list)].some(
      ([id]) => id === value,
    ),
  );
</script>

{#snippet list(options: Options)}
  {#each options as [id, text] (id)}<option value={id}>{text}</option>{/each}
{/snippet}

<select
  aria-label={label}
  class={{ need: !known }}
  bind:value={() => (known ? value : ""), choose}
>
  {#if !known}<option value="">{none}</option>{/if}
  {@render list(options)}
  {#each groups as [name, options] (name)}
    {#if options.length}
      <optgroup label={name}>{@render list(options)}</optgroup>
    {/if}
  {/each}
</select>
