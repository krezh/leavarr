<script lang="ts">
  import * as api from "./api";

  let {
    title,
    titles,
    seasons,
    admin,
    changed,
  }: {
    title: api.Title;
    titles: api.Titles;
    seasons: api.Detail["seasons"];
    admin: boolean;
    changed: () => Promise<void>;
  } = $props();

  // Empty means the whole series or the whole season.
  let season = $state("");
  let episode = $state("");
  let duration = $state("");
  let busy = $state(false);
  let error = $state("");

  const episodes = $derived(
    seasons.find((s) => String(s.season) === season)?.episodes ?? [],
  );

  async function change(send: () => Promise<unknown>) {
    busy = true;
    error = "";
    try {
      await send();
      await changed();
    } catch (e) {
      error = api.message(e);
    } finally {
      busy = false;
    }
  }

  const ask = $derived(
    titles.durations
      .filter((d) => !duration || d.value === duration)
      .every((d) => d.ask),
  );
  const endings = { approved: "End", pending: "Withdraw", denied: "Dismiss" };

  const number = (text: string) => (text ? Number(text) : undefined);

  function protect(event: SubmitEvent) {
    event.preventDefault();
    change(() => api.protect(title, duration, number(season), number(episode)));
  }
</script>

<section class="protect">
  <h3>Protection</h3>
  <ul>
    {#each title.protections as protection (protection.id)}
      <li>
        <span>
          {api.protectionText(protection)}{#if protection.mine}, by you
          {:else if protection.by}, by {protection.by}{/if}{#if protection.state === "approved" && protection.decidedBy},
            approved by {protection.decidedBy}{/if}
          {#if protection.reason}
            <small class="muted">Reason: {protection.reason}</small>
          {/if}
          {#if protection.elsewhere}
            <small class="muted">
              This protects another title, but it could be this one too. You can
              only end it at the other title.
            </small>
          {:else if protection.unsure}
            <small class="muted">
              This could be for another title. If you end it, it ends for both.
            </small>
          {/if}
        </span>
        {#if (admin || protection.mine) && !protection.elsewhere}
          <button
            class="link"
            disabled={busy}
            aria-label="{endings[protection.state]}: {api.protectionText(
              protection,
            )}"
            onclick={() => change(() => api.endProtection(protection))}
          >
            {endings[protection.state]}
          </button>
        {/if}
      </li>
    {/each}
  </ul>
  <form onsubmit={protect}>
    {#if seasons.length}
      <select
        aria-label="What to protect"
        bind:value={season}
        onchange={() => (episode = "")}
      >
        <option value="">Whole series</option>
        {#each seasons as s (s.season)}
          <option value={String(s.season)}>{api.seasonName(s.season)}</option>
        {/each}
      </select>
      {#if season}
        <select aria-label="Episode" bind:value={episode}>
          <option value="">All episodes</option>
          {#each episodes as e (e)}
            <option value={String(e)}>Episode {e}</option>
          {/each}
        </select>
      {/if}
    {/if}
    <select aria-label="How long" bind:value={duration} required>
      <option value="" disabled>How long…</option>
      {#each titles.durations as { value, label } (value)}
        <option {value}>{label}</option>
      {/each}
    </select>
    <button class="btn main" disabled={busy || !duration}>
      {ask ? "Ask an admin" : "Protect"}
    </button>
  </form>
  {#if ask}
    <p class="muted">It stays until an admin has decided.</p>
  {/if}
  {#if error}<p class="problem" role="alert">{error}</p>{/if}
</section>
