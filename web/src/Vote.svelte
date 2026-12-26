<script lang="ts">
  import * as api from "./api";

  let { title, changed }: { title: api.Title; changed: () => Promise<void> } =
    $props();

  let busy = $state(false);
  let error = $state("");

  const mine = $derived(title.votes?.mine ?? false);

  async function toggle() {
    busy = true;
    error = "";
    try {
      await api.vote(title, !mine);
      await changed();
    } catch (e) {
      error = api.message(e);
    } finally {
      busy = false;
    }
  }
</script>

<section class="protect">
  <h3>Votes</h3>
  <div class="vote">
    <span>
      {title.votes ? api.votesText(title.votes) : "No votes to remove it"}
      {#if title.votes?.by}
        <small class="muted">{title.votes.by.join(", ")}</small>
      {:else if mine}
        <small class="muted">
          {title.votes?.count === 1 ? "It is yours" : "One of them is yours"}
        </small>
      {/if}
    </span>
    <button class="btn" disabled={busy} onclick={toggle}>
      {mine ? "Take back your vote" : "Vote to remove"}
    </button>
  </div>
  <p class="muted">
    A vote removes nothing by itself. It only counts if a rule uses it.
  </p>
  {#if error}<p class="problem" role="alert">{error}</p>{/if}
</section>
