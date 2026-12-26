<script lang="ts">
  import Block from "./Block.svelte";
  import type { Board } from "./board.svelte";
  import {
    fieldLabel,
    fieldLook,
    isNest,
    opOf,
    ops,
    othersOf,
    peopleOf,
    periodUnits,
    sizeUnits,
    worksFor,
    type Comparison,
    type Nest,
    type Node,
  } from "./blocks";
  import AmountInput from "./AmountInput.svelte";
  import Choice from "./Choice.svelte";
  import Conditions from "./Conditions.svelte";
  import Drop from "./Drop.svelte";

  let {
    board,
    items,
    place,
    join,
    hint,
  }: {
    board: Board;
    items: Node[];
    place: string;
    join: "and" | "or";
    hint: string;
  } = $props();

  const blocks = $derived(board.blocks);
  const kind = $derived(board.draft.for);
  const examples: Record<string, string> = {
    resolution: "1080p",
    series_status: "ended",
  };

  function choicesOf(c: Comparison) {
    const all = ops[blocks.fields[c.field]?.type ?? "text"].filter(
      ({ id, rare }) => !rare || id === c.op,
    );
    const pairs = (list: typeof all) =>
      list.map(({ id, text }): [string, string] => [id, text]);
    const others = all.filter((op) => op.with === "field");
    const possible = othersOf(c.field, kind, blocks).length > 0;
    return {
      options: pairs(all.filter((op) => op.with !== "field")),
      groups: [
        [
          "Compared with something else",
          pairs(others.filter(({ id }) => possible || id === c.op)),
        ],
      ] as [string, [string, string][]][],
    };
  }

  function chooseOp(c: Comparison, op: string) {
    const before = opOf(c, blocks)?.with;
    c.op = op;
    if (opOf(c, blocks)?.with !== before) c.text = c.n = c.unit = "";
  }

  // The field itself is only offered if the rule already has it.
  function fieldsFor(c: Comparison) {
    const list = othersOf(c.field, kind, blocks);
    if (c.text === c.field) list.push([c.field, fieldLabel(c.field)]);
    return list;
  }
</script>

{#snippet text(c: Comparison, label: string, type: string, placeholder = "")}
  <input
    {type}
    {placeholder}
    min={type === "number" ? 0 : undefined}
    step={type === "number" ? "any" : undefined}
    aria-label={label}
    class={{ need: !c.text.trim() }}
    value={c.text}
    oninput={(e) => (c.text = e.currentTarget.value)}
  />
{/snippet}

{#snippet comparison(c: Comparison)}
  {const label = $derived(fieldLabel(c.field))}
  {const operand = $derived(opOf(c, blocks)?.with)}
  <Block
    {board}
    id={c.id}
    name={label}
    icon={fieldLook(c.field)}
    look={fieldLook(c.field)}
  >
    <b>{label}</b>
    <Choice
      value={c.op}
      label="How {label} is compared"
      {...choicesOf(c)}
      choose={(op) => chooseOp(c, op)}
    />
    {#if operand === "period"}
      <AmountInput
        bind:n={c.n}
        bind:unit={c.unit}
        label="How long"
        units={periodUnits}
      />
    {:else if operand === "size"}
      <AmountInput
        bind:n={c.n}
        bind:unit={c.unit}
        label="Size"
        units={sizeUnits}
      />
    {:else if operand === "number"}
      {@render text(c, "Number", "number")}
    {:else if operand === "date"}
      {@render text(c, "Date", "date")}
    {:else if operand === "text"}
      {@render text(c, "Value", "text", examples[c.field])}
    {:else if operand === "list"}
      {@render text(c, "Values", "text", "Separate with commas")}
    {:else if operand === "field"}
      <Choice
        value={c.text}
        label="Compared with"
        options={fieldsFor(c)}
        choose={(field) => (c.text = field)}
      />
    {:else if operand === "people"}
      <Choice
        value={c.text}
        label="Who"
        options={[]}
        groups={peopleOf(c, blocks)}
        choose={(who) => (c.text = who)}
      />
    {/if}
    {#if !worksFor(blocks.fields[c.field]?.for, kind)}
      <span class="problem">doesn't work for {kind}</span>
    {/if}
  </Block>
{/snippet}

{#snippet nest(n: Nest)}
  <Block {board} id={n.id} name="group">
    <Choice
      value={n.group}
      label="Kind of group"
      options={[
        ["any", "Any of these"],
        ["all", "All of these"],
        ["none", "None of these"],
      ]}
      choose={(group) => (n.group = group as Nest["group"])}
    />
    {#snippet inside()}
      <Conditions
        {board}
        items={n.items}
        place="nest-{n.id}"
        join={n.group === "all" ? "and" : "or"}
        hint="Drag blocks into this group"
      />
    {/snippet}
  </Block>
{/snippet}

<Drop {board} {items} {place} {join} {hint}>
  {#snippet block(node)}
    {#if isNest(node)}{@render nest(node)}{:else}{@render comparison(node)}{/if}
  {/snippet}
</Drop>
