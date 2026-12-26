<script lang="ts">
  import * as api from "./api";
  import Poster from "./Poster.svelte";

  let {
    removals,
    loading,
    now,
    changed,
    failure,
  }: {
    removals: api.Removals;
    loading: boolean;
    now: number;
    changed: () => Promise<void>;
    failure: (e: unknown) => void;
  } = $props();

  let busy = $state(false);
  // What the admin is asked about. It stays the same if a load finishes
  // meanwhile, so they approve exactly what they see.
  let asked = $state.raw<api.Removals["due"]>();
  let refused = $state.raw<{ id: number; reason: string }>();

  const { history, limit } = $derived(removals);
  const due = $derived(asked ?? removals.due);
  const waiting = $derived(removals.tooMany && !removals.approved);
  const askable = $derived(waiting && !removals.paused);

  $effect(() => {
    if (!askable) asked = undefined;
  });
  const titles = $derived(api.plural(due.length, "title"));
  const deleted = $derived(due.filter((t) => t.deletes));
  const others = $derived(due.length - deleted.length);
  const button = $derived(
    !deleted.length
      ? `change ${titles}`
      : others
        ? `remove ${deleted.length} and change ${others}`
        : `remove ${titles}`,
  );
  const overLimit = $derived(
    due.length > limit.titles ||
      deleted.reduce((sum, t) => sum + t.size, 0) > limit.size,
  );

  async function run(action: () => Promise<unknown>) {
    busy = true;
    try {
      await action();
      asked = undefined;
      await changed();
    } catch (e) {
      failure(e);
    } finally {
      busy = false;
    }
  }

  const again = (id: number) =>
    run(async () => {
      const reason = await api.requestAgain(id);
      refused = reason ? { id, reason } : undefined;
    });

  const status = $derived.by(() => {
    if (removals.paused)
      return "Paused. Nothing is removed until you continue.";
    if (removals.running) return "Leavarr is removing titles now.";
    if (removals.approved)
      return "Approved. Leavarr loads everything again first, to be sure.";
    if (removals.tooMany)
      return overLimit
        ? "Waiting for you, because more is due than one run may remove."
        : "Waiting for you, because the size of some files isn't known.";
    if (due.length)
      return deleted.length
        ? "These titles are removed after the next load."
        : "The rules change these titles after the next load. No files are deleted.";
    return "Nothing is due right now.";
  });
</script>

<div class="narrow removals">
  <h1>Removals</h1>
  {#if !removals.enabled}
    <p class="muted">
      Removal is off. To switch it on, add a removal section with max_titles and
      max_size to the config file.
    </p>
  {:else}
    <p class="muted">
      One run removes at most {api.plural(limit.titles, "title")} or {api.size(
        limit.size,
      )}.
    </p>
    <section class="card people">
      <header>
        <h2>{due.length ? `${titles} due` : "Due"}</h2>
        {#if deleted.length}
          <span class="muted">{api.totalSize(deleted)}</span>
        {/if}
        <button
          class={["btn", { main: removals.paused }]}
          disabled={busy}
          onclick={() => run(() => api.pauseRemovals(!removals.paused))}
        >
          {removals.paused ? "Continue removing" : "Pause all removals"}
        </button>
      </header>
      <p class={removals.paused || waiting ? "warnings" : "note"} role="status">
        {status}
      </p>
      {#if due.length}
        <ul>
          {#each due as title (title.key)}
            <li>
              <Poster {title} />
              <div>
                <strong>{title.name}</strong>
                {#if title.year}<span class="year">{title.year}</span>{/if}
                <p class="muted">
                  {[title.rule, title.what, title.kept]
                    .filter(Boolean)
                    .join(". ")}
                </p>
                <p>{title.steps.join(". ")}.</p>
              </div>
              <span class={title.deletes ? "num" : "muted"}>
                {title.deletes ? api.totalSize([title]) : "Files stay"}
              </span>
            </li>
          {/each}
        </ul>
        {#if askable}
          <div class="approve">
            {#if asked}
              <p>
                {#if deleted.length}
                  This deletes the files of {api.plural(
                    deleted.length,
                    "title",
                  )} for good ({api.totalSize(deleted)}).
                  {#if others}
                    The files of {api.plural(others, "other title")} stay.
                  {/if}
                {:else}
                  This only does the other steps of the rules. No files are
                  deleted.
                {/if}
                {#if due.some((t) => t.what)}
                  Of a series that stays, only the parts in this list leave.
                {/if}
              </p>
              <button
                class="btn danger"
                disabled={busy || loading}
                onclick={() =>
                  run(() => api.approveRemovals(due.map((t) => t.key)))}
              >
                Yes, {button}
              </button>
              <button class="btn" onclick={() => (asked = undefined)}>
                Cancel
              </button>
            {:else}
              <button
                class="btn danger"
                disabled={busy || loading}
                onclick={() => (asked = removals.due)}
              >
                {button.charAt(0).toUpperCase() + button.slice(1)}
              </button>
            {/if}
          </div>
        {/if}
      {/if}
      {#each removals.problems as problem, i (i)}
        <p class="note problem">{problem}.</p>
      {/each}
      {#if removals.skipped.length}
        <h3>Left alone last time</h3>
        {#each removals.skipped as { name, reason }, i (i)}
          <p class="note"><strong>{name}</strong>. {reason}.</p>
        {/each}
      {/if}
    </section>

    <section class="card people">
      <h2>History</h2>
      {#if history.length}
        <ul>
          {#each history as entry (entry.id)}
            <li class="past">
              <div>
                <strong>{entry.name}</strong>
                {#if entry.year}<span class="year">{entry.year}</span>{/if}
                <p class="muted">
                  {[entry.rule, entry.why].filter(Boolean).join(". ")}
                </p>
                {#if entry.steps.length}<p>{entry.steps.join(". ")}.</p>{/if}
                {#if refused?.id === entry.id}
                  <p class="warnings" role="status">{refused.reason}</p>
                {/if}
                {#if entry.error}
                  <p class="problem">Stopped. {entry.error}</p>
                {/if}
                {#if entry.inSeerr}
                  <p>
                    {#if removals.paused}
                      Seerr still has it until you continue removing.
                    {:else if entry.error}
                      Leavarr tries Seerr again after the next load.
                    {:else}
                      Leavarr removes it from Seerr once a load shows that every
                      copy is gone.
                    {/if}
                  </p>
                {/if}
              </div>
              <div class="when">
                {#if entry.size}<strong class="num">
                    {api.size(entry.size)}
                  </strong>{/if}
                <p class="muted">{api.ago(entry.at, now)}</p>
                {#if entry.requestedAgain}
                  <p class="muted">Requested again</p>
                {:else if entry.canRequest}
                  <button
                    class="link"
                    disabled={busy}
                    aria-label="Request {entry.name} again"
                    onclick={() => again(entry.id)}
                  >
                    Request again
                  </button>
                {/if}
              </div>
            </li>
          {/each}
        </ul>
      {:else}
        <p class="empty">Nothing has been removed yet.</p>
      {/if}
    </section>
  {/if}
</div>
