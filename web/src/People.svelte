<script lang="ts">
  import * as api from "./api";
  import Groups from "./Groups.svelte";

  let {
    loadedAt,
    changed,
    failure,
  }: {
    loadedAt?: string;
    changed: () => void;
    failure: (e: unknown) => void;
  } = $props();

  let data = $state.raw<api.People>();
  let editing = $state("");
  let groups = $state<string[]>([]);
  let permissions = $state<api.Permission[]>([]);
  let linking = $state("");
  let other = $state("");
  let busy = $state(false);

  const people = $derived(data?.people);

  $effect(() => {
    void loadedAt;
    load().catch(failure);
  });

  async function load() {
    data = await api.getPeople();
  }

  async function change(send: () => Promise<unknown>) {
    busy = true;
    try {
      await send();
      changed();
      await load();
    } catch (e) {
      failure(e);
    } finally {
      busy = false;
    }
  }

  function choose(id: string) {
    linking = id;
    editing = other = "";
  }

  function edit(person: api.Person) {
    editing = person.id;
    linking = "";
    groups = [...person.groups];
    permissions = [...person.permissions];
  }

  function save(event: SubmitEvent) {
    event.preventDefault();
    change(async () => {
      await api.setAccess(editing, groups, permissions);
      editing = "";
    });
  }

  const access = (person: api.Person) =>
    [
      ...person.groups,
      ...api.permissions
        .filter(([permission]) => person.permissions.includes(permission))
        .map(([, label]) => label),
    ].join(", ");

  function link(event: SubmitEvent) {
    event.preventDefault();
    change(async () => {
      await api.linkPeople(linking, other);
      linking = "";
    });
  }

  const describe = (part: api.Person["parts"][number]) =>
    part.accounts
      .map(({ service, name }) => (name ? `${service} (${name})` : service))
      .join(", ");
  const isDiscord = (part: api.Person["parts"][number]) =>
    part.key.startsWith("discord:");
  const summary = (person: api.Person) => person.parts.map(describe).join(", ");
</script>

<div class="narrow">
  <h1>People</h1>
  <p class="muted">
    Everyone who watched, requested or signed in. Link accounts that belong to
    the same person, so rules see them as one.
  </p>
  {#if data}
    <Groups groups={data.groups} people={data.people} {busy} {change} />
  {/if}
  {#if people?.length}
    <section class="card people">
      <ul>
        {#each people as person (person.id)}
          <li>
            <div>
              <strong>{person.name}</strong>
              {#if access(person)}<p class="access">{access(person)}</p>{/if}
            </div>
            <div>
              {#each person.parts as part (part.key)}
                <p class="muted">
                  {describe(part)}
                  {#if isDiscord(part) || person.parts.filter((p) => !isDiscord(p)).length > 1}
                    <button
                      class="link"
                      disabled={busy}
                      aria-label="Separate {describe(part)} from {person.name}"
                      onclick={() => change(() => api.separate(part.key))}
                    >
                      Separate
                    </button>
                  {/if}
                </p>
              {/each}
            </div>
            {#if linking === person.id}
              <form onsubmit={link}>
                <select
                  bind:value={other}
                  required
                  aria-label="Same person as {person.name}"
                >
                  <option value="" disabled>Same person as…</option>
                  {#each people.filter((p) => p !== person) as p (p.id)}
                    <option value={p.id}>{p.name}: {summary(p)}</option>
                  {/each}
                </select>
                <button class="btn main" disabled={busy || !other}>Link</button>
                <button class="btn" type="button" onclick={() => choose("")}>
                  Cancel
                </button>
              </form>
            {:else if editing === person.id}
              <form onsubmit={save}>
                {#if data?.groups.length}
                  <fieldset>
                    <legend>Groups</legend>
                    {#each data.groups as { name } (name)}
                      <label>
                        <input
                          type="checkbox"
                          bind:group={groups}
                          value={name}
                        />
                        {name}
                      </label>
                    {/each}
                  </fieldset>
                {/if}
                <fieldset>
                  <legend>Can do without asking an admin</legend>
                  {#each api.permissions as [permission, label] (permission)}
                    <label>
                      <input
                        type="checkbox"
                        bind:group={permissions}
                        value={permission}
                      />
                      {label}
                    </label>
                  {/each}
                </fieldset>
                <div class="actions">
                  <button class="btn main" disabled={busy}>Save</button>
                  <button
                    class="btn"
                    type="button"
                    onclick={() => (editing = "")}
                  >
                    Cancel
                  </button>
                </div>
              </form>
            {:else}
              <div class="actions">
                <button
                  class="btn"
                  aria-label="Edit what {person.name} can do"
                  onclick={() => edit(person)}
                >
                  Edit
                </button>
                {#if people.length > 1}
                  <button
                    class="btn"
                    aria-label="Link {person.name} to someone"
                    onclick={() => choose(person.id)}
                  >
                    Link
                  </button>
                {/if}
              </div>
            {/if}
          </li>
        {/each}
      </ul>
    </section>
  {:else if people}
    <p class="empty">Nobody has watched, requested or signed in yet.</p>
  {/if}
</div>
