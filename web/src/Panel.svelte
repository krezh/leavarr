<script lang="ts">
  import * as api from "./api";
  import Icon from "./Icon.svelte";
  import Poster from "./Poster.svelte";
  import Protect from "./Protect.svelte";
  import Seasons from "./Seasons.svelte";
  import Trace from "./Trace.svelte";
  import Vote from "./Vote.svelte";

  let {
    title,
    titles,
    admin,
    now,
    changed,
    close,
  }: {
    title: api.Title;
    titles: api.Titles;
    admin: boolean;
    now: number;
    changed: () => Promise<void>;
    close: () => void;
  } = $props();

  let loaded = $state.raw<{
    key: string;
    detail?: api.Detail;
    error: string;
  }>();

  const key = $derived(`${title.key} ${title.identity}`);
  // What belongs to another title must not be shown here.
  const current = $derived(loaded?.key === key ? loaded : undefined);
  const detail = $derived(current?.detail);
  const error = $derived(current?.error);
  const best = $derived(title.results[0]);
  const decisive = $derived(detail?.rules.find((r) => r.rule === best.rule));
  const plan = $derived(decisive?.plan ?? []);

  $effect(() => {
    // Ask again after the connections have loaded again.
    void titles;
    const controller = new AbortController();
    const asked = key;
    const name = title.key;
    api.getDetail(name, controller.signal).then(
      (detail) => {
        if (!controller.signal.aborted)
          loaded = { key: `${name} ${detail.identity}`, detail, error: "" };
      },
      (e) => {
        if (!controller.signal.aborted)
          loaded = { key: asked, error: api.message(e) };
      },
    );
    return () => controller.abort();
  });

  const lower = (text: string) => text.charAt(0).toLowerCase() + text.slice(1);
  const waysOf = (trace: api.Trace) =>
    trace.group === "any" ? (trace.children ?? []) : [trace];
  const reasons = $derived(
    [best.why, best.detail, best.kept]
      .filter(Boolean)
      .map((text) => `${text}.`),
  );
</script>

<aside aria-label={title.name}>
  <div class="head">
    <Poster {title} big />
    <div>
      <h2>{title.name}</h2>
      <p class="muted">
        {[title.year, title.libraries.join(", ")].filter(Boolean).join(", ")}
      </p>
      {#if title.size}
        <p class="num">{api.size(title.total ?? title.size)}</p>
      {/if}
    </div>
    <button class="close" aria-label="Close" onclick={close}>×</button>
  </div>
  <div class="verdict {best.state}">
    {#if best.state === "leaving"}
      {#if best.unit}
        <strong>{best.what} {best.count === 1 ? "is" : "are"} leaving</strong>
        {best.rest
          ? `The series stays, with ${best.rest}.`
          : "The series itself stays."}
        {#if best.kept}{best.kept}.{/if}
        <p>That frees {api.size(best.size)}.</p>
      {:else}
        <strong>Leaving</strong>
        {reasons.join(" ")}
      {/if}
      {#if best.leaves && !best.unit}
        <p>
          {api.leavesText(best.leaves, now)}, {Date.parse(best.leaves) > now
            ? "on"
            : "since"}
          {api.day(best.leaves)}.
        </p>
      {/if}
      {#if decisive?.collections}
        <p>
          In the collection {decisive.collections.join(" and ")} until then.
        </p>
      {/if}
      {#if plan.length}
        <p class="muted">What happens then</p>
        <ol>
          {#each plan as { kind, text }, i (i)}
            <li><Icon name={kind} />{text}</li>
          {/each}
        </ol>
      {/if}
    {:else if best.state === "leftOut"}
      <strong>Left out: {lower(best.reason ?? "")}</strong>
      {#if best.unit}
        {#if best.what}{best.what} would be leaving otherwise.{/if}
      {:else if best.why}
        It would be leaving otherwise. {best.why}.
      {:else if admin}
        Leavarr can't tell whether the rule matches.
      {/if}
    {:else}
      <strong>Stays</strong>
      {best.rule
        ? `Nothing in the rule ${best.rule} matches.`
        : "No rule covers this title."}
    {/if}
  </div>
  {#if error}<p class="problem">{error}</p>{/if}
  {#if detail}
    {#key key}
      {#if detail.states.length}<Seasons states={detail.states} />{/if}
      <Protect {title} {titles} seasons={detail.seasons} {admin} {changed} />
      <Vote {title} {changed} />
    {/key}
    <dl>
      {#each detail.facts as { label, value } (label)}
        <dt>{label}</dt>
        <dd>{value}</dd>
      {/each}
    </dl>
    {#each detail.rules as { rule, trace } (rule)}
      {#if trace}<details>
          <summary>Full check of {rule}</summary>
          {#if waysOf(trace).length > 1}<p class="muted">
              One of these is enough.
            </p>{/if}
          {#each waysOf(trace) as way, i (i)}
            <div class={["way", { no: way.result !== "yes" }]}>
              <p>{way.text}</p>
              <ul>
                {#if way.group === "all"}
                  {#each way.children as child, j (j)}<Trace
                      trace={child}
                    />{/each}
                {:else}
                  <Trace trace={way} />
                {/if}
              </ul>
            </div>
          {/each}
        </details>{/if}
    {/each}
  {/if}
</aside>
