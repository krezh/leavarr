<script lang="ts">
  import { plural, type Status } from "./api";

  let { status }: { status: Status } = $props();
</script>

{#if status.progress}
  <section class="card conn progress">
    <ul>
      {#each status.progress as { label, done, views } (label)}
        <li>
          <strong>{label}</strong>
          <span class="muted num">
            {views ? `${plural(views, "view")}${done ? "" : " so far"}` : ""}
          </span>
          <span class={done ? "ok" : "muted"}>
            {done ? "Done" : "Loading…"}
          </span>
        </li>
      {/each}
    </ul>
  </section>
{/if}
