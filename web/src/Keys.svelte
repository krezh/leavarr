<script lang="ts">
  import * as api from "./api";

  let { now, failure }: { now: number; failure: (e: unknown) => void } =
    $props();

  let keys = $state.raw<api.Key[]>();
  let name = $state("");
  let problem = $state("");
  let deleting = $state(0);
  let busy = $state(false);
  // The new key, which is only shown until someone leaves the page.
  let made = $state.raw<{ name: string; key: string }>();
  let copied = $state("");

  change(async () => {});

  async function change(send: () => Promise<unknown>) {
    busy = true;
    try {
      await send();
      keys = await api.getKeys();
    } catch (e) {
      failure(e);
    } finally {
      busy = false;
    }
  }

  function create(event: SubmitEvent) {
    event.preventDefault();
    change(async () => {
      const result = await api.createKey(name);
      problem = result.problem ?? "";
      if (!result.key) return;
      made = { name: name.trim(), key: result.key };
      name = copied = "";
    });
  }

  function remove(key: api.Key) {
    change(async () => {
      await api.deleteKey(key.id);
      if (made?.name === key.name) made = undefined;
      deleting = 0;
    });
  }

  async function copy() {
    if (made) copied = await api.copy(made.key);
  }
</script>

{#if keys}
  <section class="card people">
    <h2>API keys</h2>
    <p class="muted">
      Other programs can read what is leaving soon with a key.
    </p>
    {#if keys.length}
      <ul>
        {#each keys as key (key.id)}
          <li>
            <strong>{key.name}</strong>
            <span class="muted">
              {key.usedAt
                ? `Last used ${api.ago(key.usedAt, now)}`
                : "Never used"}
            </span>
            {#if deleting === key.id}
              <div class="actions">
                <button
                  class="btn danger"
                  disabled={busy}
                  onclick={() => remove(key)}
                >
                  Delete {key.name}
                </button>
                <button class="btn" onclick={() => (deleting = 0)}>Keep</button>
              </div>
            {:else}
              <button
                class="btn"
                aria-label="Delete {key.name}"
                onclick={() => (deleting = key.id)}
              >
                Delete
              </button>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
    {#if made}
      <div class="made" role="status">
        <p>
          <strong>{made.name}</strong> can use this key. Copy it now, it isn't shown
          again.
        </p>
        <div class="key">
          <code>{made.key}</code>
          <button class="btn" onclick={copy}>
            {copied || "Copy"}
          </button>
          <button class="btn" onclick={() => (made = undefined)}>Done</button>
        </div>
      </div>
    {/if}
    <form onsubmit={create}>
      <input
        bind:value={name}
        required
        maxlength="50"
        placeholder="What the key is for"
        aria-label="What the key is for"
      />
      <button class="btn" disabled={busy || !name.trim()}>Create key</button>
      {#if problem}<p class="problem" role="alert">{problem}</p>{/if}
    </form>
  </section>
{/if}
