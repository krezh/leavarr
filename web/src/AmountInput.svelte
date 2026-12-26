<script lang="ts">
  import Choice from "./Choice.svelte";

  let {
    n = $bindable(),
    unit = $bindable(),
    label,
    units,
  }: {
    n: string;
    unit: string;
    label: string;
    units: [string, string][];
  } = $props();
</script>

<input
  type="number"
  min="0"
  step="any"
  aria-label={label}
  class={{ need: !n }}
  value={n}
  oninput={(e) => (n = e.currentTarget.value)}
/>
<Choice
  value={unit}
  label="Unit"
  none="Unit"
  options={units}
  choose={(chosen) => (unit = chosen)}
/>
