<script lang="ts">
  import * as api from "./api";

  let {
    methods,
    signedIn,
  }: { methods: api.SignInMethods; signedIn: () => unknown } = $props();

  const reasons: Record<string, string> = {
    denied:
      "This account can't use Leavarr. Sign in with one that has access to the media server, or that is in the admin group.",
    expired: "That took too long or wasn't finished. Try again.",
    unapproved: "Plex didn't approve the sign-in. Try again.",
    limited: "Too many wrong passwords. Try again in a few minutes.",
    password: "The username or password is wrong.",
    failed: "Signing in didn't work. Leavarr's log says why.",
  };
  const query = new URLSearchParams(location.search).get("sign-in");
  if (query) history.replaceState(null, "", location.pathname);

  let problem = $state(query ?? "");
  // svelte-ignore state_referenced_locally
  let server = $state(methods.jellyfin[0]?.name ?? "");
  let username = $state("");
  let password = $state("");
  let busy = $state(false);

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    busy = true;
    problem = "";
    try {
      problem = await api.signInJellyfin(server, username, password);
      if (!problem) await signedIn();
    } catch {
      problem = "failed";
    } finally {
      password = "";
      busy = false;
    }
  }
</script>

<main class="sign-in">
  <h1>Sign in to Leavarr</h1>
  {#if problem}
    <p class="problem" role="alert">{reasons[problem] ?? reasons.failed}</p>
  {/if}
  <section class="card">
    {#if methods.plex}
      <a class="btn main" href="{methods.url}/api/sign-in/plex">
        Sign in with Plex
      </a>
    {/if}
    {#if methods.jellyfin.length}
      <form onsubmit={submit}>
        <h2>
          Sign in with {methods.jellyfin.length > 1
            ? "Jellyfin"
            : methods.jellyfin[0].label}
        </h2>
        {#if methods.jellyfin.length > 1}
          <label>
            Server
            <select bind:value={server}>
              {#each methods.jellyfin as { name, label } (name)}
                <option value={name}>{label}</option>
              {/each}
            </select>
          </label>
        {/if}
        <label>
          Username
          <input
            bind:value={username}
            autocomplete="username"
            autocapitalize="none"
            spellcheck="false"
            required
          />
        </label>
        <label>
          Password
          <input
            type="password"
            bind:value={password}
            autocomplete="current-password"
          />
        </label>
        <button class="btn" disabled={busy}>
          {busy ? "Signing in…" : "Sign in"}
        </button>
      </form>
    {/if}
    <a class="btn" href="{methods.url}/api/sign-in/sso">
      Admins: sign in with {methods.sso}
    </a>
  </section>
</main>
