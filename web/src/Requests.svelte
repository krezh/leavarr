<script lang="ts">
  import * as api from "./api";
  import Poster from "./Poster.svelte";

  let {
    requests,
    changed,
    failure,
  }: {
    requests?: api.Request[];
    changed: () => Promise<void>;
    failure: (e: unknown) => void;
  } = $props();

  let denying = $state(0);
  let reason = $state("");
  let busy = $state(false);
  let gone = $state("");

  async function decide(request: api.Request, approve: boolean) {
    busy = true;
    gone = "";
    try {
      if (!(await api.decide(request.id, approve, reason)))
        gone = `The request for ${request.name} was withdrawn or already decided.`;
      denying = 0;
      await changed();
    } catch (e) {
      failure(e);
    } finally {
      busy = false;
    }
  }

  function deny(id: number) {
    denying = id;
    reason = "";
  }
</script>

<div class="narrow">
  <h1>Requests</h1>
  <p class="muted">
    People who want to protect a title. It stays until you decide.
  </p>
  {#if gone}<p class="warnings" role="status">{gone}</p>{/if}
  {#if requests?.length}
    <section class="card people requests">
      <ul>
        {#each requests as request (request.id)}
          <li>
            <Poster
              title={{ name: request.name, poster: request.title?.poster }}
            />
            <div>
              <strong>{request.name}</strong>
              {#if request.title?.year}
                <span class="year">{request.title.year}</span>
              {/if}
              <p>
                {[api.partName(request), request.duration]
                  .filter(Boolean)
                  .join(", ")}
              </p>
              <p class="muted">
                {request.by}{#if !request.title}, not in any library now{/if}
              </p>
            </div>
            {#if denying === request.id}
              <form
                onsubmit={(event) => {
                  event.preventDefault();
                  decide(request, false);
                }}
              >
                <input
                  bind:value={reason}
                  maxlength="300"
                  placeholder="Reason, if you want to give one"
                  aria-label="Reason for {request.by}"
                />
                <button class="btn danger" disabled={busy}>Deny</button>
                <button class="btn" type="button" onclick={() => deny(0)}>
                  Cancel
                </button>
              </form>
            {:else}
              <div class="actions">
                <button
                  class="btn main"
                  disabled={busy}
                  aria-label="Approve {request.name} for {request.by}"
                  onclick={() => {
                    reason = "";
                    decide(request, true);
                  }}
                >
                  Approve
                </button>
                <button
                  class="btn"
                  aria-label="Deny {request.name} for {request.by}"
                  onclick={() => deny(request.id)}
                >
                  Deny
                </button>
              </div>
            {/if}
          </li>
        {/each}
      </ul>
    </section>
  {:else if requests}
    <p class="empty">Nothing is waiting for you.</p>
  {/if}
</div>
