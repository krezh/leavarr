<script lang="ts">
  import * as api from "./api";

  let {
    groups,
    people,
    busy,
    change,
  }: {
    groups: api.Group[];
    people: api.Person[];
    busy: boolean;
    change: (send: () => Promise<unknown>) => Promise<void>;
  } = $props();

  let name = $state("");
  let problem = $state("");
  let deleting = $state("");

  const members = (group: string) =>
    people.filter((p) => p.groups.includes(group)).length;

  function create(event: SubmitEvent) {
    event.preventDefault();
    change(async () => {
      problem = await api.createGroup(name);
      if (!problem) name = "";
    });
  }

  function toggle(group: api.Group, permission: api.Permission, on: boolean) {
    const kept = group.permissions.filter((p) => p !== permission);
    change(() =>
      api.setGroupPermissions(group.name, on ? [...kept, permission] : kept),
    );
  }
</script>

<section class="card people">
  <h2>Groups</h2>
  <p class="muted">
    Everyone in a group can do what is ticked without asking an admin.
  </p>
  <ul>
    {#each groups as group (group.name)}
      <li>
        <div>
          <strong>{group.name}</strong>
          <p class="muted">
            {members(group.name) === 1
              ? "1 person"
              : `${members(group.name)} people`}
          </p>
        </div>
        <div class="checks">
          {#each api.permissions as [permission, label] (permission)}
            <label>
              <input
                type="checkbox"
                disabled={busy}
                bind:checked={
                  () => group.permissions.includes(permission),
                  (on) => toggle(group, permission, on)
                }
              />
              {label}
            </label>
          {/each}
        </div>
        {#if deleting === group.name}
          <div class="actions">
            <button
              class="btn danger"
              disabled={busy}
              onclick={() => change(() => api.deleteGroup(group.name))}
            >
              Delete {group.name}
            </button>
            <button class="btn" onclick={() => (deleting = "")}>Keep</button>
          </div>
        {:else}
          <button
            class="btn"
            aria-label="Delete {group.name}"
            onclick={() => (deleting = group.name)}
          >
            Delete
          </button>
        {/if}
      </li>
    {/each}
  </ul>
  <form onsubmit={create}>
    <input
      bind:value={name}
      required
      maxlength="50"
      placeholder="Name of a new group"
      aria-label="Name of a new group"
    />
    <button class="btn" disabled={busy || !name.trim()}>Add group</button>
    {#if problem}<p class="problem" role="alert">{problem}</p>{/if}
  </form>
</section>
