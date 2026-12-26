<script lang="ts">
  import { plural, type Status } from "./api";
  import Keys from "./Keys.svelte";
  import Loading from "./Loading.svelte";

  let {
    status,
    now,
    refresh,
    failure,
  }: {
    status?: Status;
    now: number;
    refresh: () => void;
    failure: (e: unknown) => void;
  } = $props();
</script>

<div class="narrow">
  <div class="heading">
    <h1>Connections</h1>
    <button class="btn" onclick={refresh} disabled={!status || status.loading}>
      {status?.loading ? "Loading…" : "Load again"}
    </button>
  </div>
  {#if status?.connections.length}
    <section class="card conn">
      <ul>
        {#each status.connections as connection (connection.name)}
          <li>
            <strong>{connection.label}</strong>
            <span class={connection.ok ? "muted" : "fail"}>
              {connection.ok ? connection.summary : connection.error}
            </span>
            <span class={connection.ok ? "ok" : "fail"}>
              {connection.ok ? "Works" : "Failed"}
              <span class="muted num">{connection.version}</span>
            </span>
            {#each connection.warnings ?? [] as warning, i (i)}
              <span class="warning">{warning}</span>
            {/each}
          </li>
        {/each}
      </ul>
    </section>
    {#if status.unplacedPlays}
      <p class="muted note">
        {plural(status.unplacedPlays, "view")} left out, because the title isn't in
        any library.
      </p>
    {/if}
  {:else if status?.loading}
    <Loading {status} />
  {:else if status}
    <p class="empty">The config has no connections.</p>
  {/if}
  <Keys {now} {failure} />
</div>
