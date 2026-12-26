<script lang="ts">
  import * as api from "./api";

  let { states }: { states: api.SeasonState[] } = $props();

  const text = ({ state, leaves, reason }: api.PartState) =>
    state === "leaving"
      ? `Leaves ${api.shortDay(leaves!)}`
      : state === "leftOut"
        ? reason
        : "Stays";

  // summary says how many episodes leave, and when the first one does.
  function summary(episodes: api.PartState[]) {
    const leaving = episodes.filter((e) => e.state === "leaving");
    const rest = episodes.length - leaving.length;
    if (!leaving.length) {
      const [{ state, reason }] = episodes;
      return episodes.every((e) => e.state === "leftOut" && e.reason === reason)
        ? { state, text: reason, why: "" }
        : { state: "stays", text: "Stays", why: "" };
    }
    const first = leaving.reduce((a, b) =>
      Date.parse(a.leaves!) <= Date.parse(b.leaves!) ? a : b,
    );
    return {
      state: "leaving",
      text:
        `${leaving.length} ${leaving.length === 1 ? "leaves" : "leave"}` +
        (rest ? `, ${rest} ${rest === 1 ? "stays" : "stay"}` : ""),
      why: `The first one leaves ${api.shortDay(first.leaves!)}`,
    };
  }

  const rows = $derived(
    states.map((season) => ({
      ...season,
      row: season.episodes
        ? summary(season.episodes)
        : {
            state: season.state,
            text: text(season),
            why: [season.why, season.kept].filter(Boolean).join(". "),
          },
    })),
  );
</script>

<section class="parts">
  <h3>Seasons</h3>
  <ul>
    {#each rows as { season, size, episodes, row } (season)}
      <li>
        <div class="line">
          <b>{api.seasonName(season)}</b>
          <span class="state {row.state}">{row.text}</span>
          <small>{row.why}</small>
          <small class="num">{api.size(size)}</small>
        </div>
        {#if episodes}
          <details>
            <summary>Show {api.plural(episodes.length, "episode")}</summary>
            <ul>
              {#each episodes as episode (episode.episode)}
                <li>
                  <span>Episode {episode.episode}</span>
                  <span class={episode.state === "leaving" ? "fail" : "muted"}>
                    {text(episode)}
                  </span>
                </li>
              {/each}
            </ul>
          </details>
        {/if}
      </li>
    {/each}
  </ul>
</section>
