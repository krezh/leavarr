<script lang="ts">
  import * as api from "./api";
  import Connections from "./Connections.svelte";
  import Inbox from "./Inbox.svelte";
  import Loading from "./Loading.svelte";
  import People from "./People.svelte";
  import Preview from "./Preview.svelte";
  import Removals from "./Removals.svelte";
  import Requests from "./Requests.svelte";
  import Rules from "./Rules.svelte";
  import SignIn from "./SignIn.svelte";

  const allPages = [
    ["preview", "Titles"],
    ["requests", "Requests"],
    ["rules", "Rules"],
    ["removals", "Removals"],
    ["people", "People"],
    ["connections", "Connections"],
  ] as const;

  let session = $state.raw<api.Session>();
  let hash = $state(location.hash);
  let now = $state(Date.now());
  let status = $state.raw<api.Status>();
  let titles = $state.raw<api.Titles>();
  // Only admins see when Leavarr loads, so others ask again after a while.
  const titlesAge = 5 * 60_000;
  let titlesAt = 0;
  let rules = $state.raw<api.Rule[]>();
  let requests = $state.raw<api.Request[]>();
  let removals = $state.raw<api.Removals>();
  let inbox = $state.raw<api.Inbox>();
  // Counts visits by link, so that the same link works again.
  let visits = $state(0);
  // Which titles the rules page asked to show.
  let filter = $state.raw<{ rule: string; way: number }>();
  let error = $state("");

  const user = $derived(session?.user);
  const pages = $derived(
    allPages.filter(
      ([id]) => user?.admin || id === "preview" || id === "rules",
    ),
  );
  const page = $derived(
    pages.find(([id]) => `#${id}` === hash.split("/")[0])?.[0] ?? pages[0]?.[0],
  );
  // The title that a link in a notification points to.
  const linked = $derived(decode(hash.split("/")[1] ?? ""));
  const loadedAt = $derived(status?.loadedAt);
  const failed = $derived(status?.connections.filter((c) => !c.ok) ?? []);

  const retry = $derived.by(() => {
    if (status?.loading) return "Leavarr is trying again.";
    if (!status?.retryAt) return "";
    const minutes = Math.ceil((Date.parse(status.retryAt) - now) / 60_000);
    return `Leavarr tries again in ${api.plural(Math.max(1, minutes), "minute")}.`;
  });

  function decode(text: string) {
    try {
      return decodeURIComponent(text);
    } catch {
      return "";
    }
  }

  function failure(e: unknown) {
    if (e instanceof api.SignedOut && session?.signIn) {
      forget();
    } else {
      error = api.message(e);
    }
  }

  function forget() {
    if (session) session = { ...session, user: null };
    status = titles = rules = requests = removals = inbox = undefined;
    error = "";
  }

  async function start() {
    try {
      session = await api.getSession();
      await load();
    } catch (e) {
      failure(e);
    }
  }

  async function load() {
    if (!session) return start();
    if (!user) return;
    try {
      if (user.admin)
        [status, requests, removals] = await Promise.all([
          api.getStatus(),
          api.getRequests(),
          api.getRemovals(),
        ]);
      inbox = await api.getInbox();
      now = Date.now();
      if (!user.admin && (!titles?.ready || now - titlesAt > titlesAge))
        await loadTitles();
      rules ??= await api.getRules();
      error = "";
    } catch (e) {
      failure(e);
    }
  }

  async function seen(id: number) {
    if (inbox)
      inbox = {
        ...inbox,
        items: inbox.items.map((item) => ({ ...item, new: false })),
      };
    try {
      await api.seeInbox(id);
    } catch (e) {
      failure(e);
    }
  }

  function go(to: string) {
    visits++;
    location.hash = to;
  }

  async function signOut() {
    try {
      await api.signOut();
      forget();
    } catch (e) {
      failure(e);
    }
  }

  async function refresh() {
    try {
      await api.refresh();
      await load();
    } catch (e) {
      failure(e);
    }
  }

  start();
  $effect(() => {
    const timer = setInterval(load, status?.loading ? 2000 : 15000);
    return () => clearInterval(timer);
  });

  const lastRemoval = $derived(removals?.history[0]?.id);
  $effect(() => {
    void lastRemoval;
    if (loadedAt) loadTitles().catch(failure);
  });

  async function loadTitles() {
    // What is wrong with a rule depends on the groups.
    [titles, rules] = await Promise.all([api.getTitles(), api.getRules()]);
    titlesAt = Date.now();
  }

  function navigate() {
    if (hash === "#preview") filter = undefined;
    hash = location.hash;
    scrollTo(0, 0);
  }
</script>

<svelte:window onhashchange={navigate} />

{#if session?.signIn && !user}
  {#if error}
    <div class="alert" role="alert"><strong>{error}</strong></div>
  {/if}
  <SignIn methods={session.signIn} signedIn={start} />
{:else}
  <header class="top">
    <span class="brand"><img src="/favicon.svg" alt="" />Leavarr</span>
    <nav aria-label="Pages">
      {#each pages as [id, name] (id)}
        <a href="#{id}" aria-current={page === id ? "page" : undefined}>
          {name}
          {#if id === "requests" && requests?.length}
            <span class="count">{requests.length}</span>
          {/if}
          {#if id === "removals" && removals?.tooMany && !removals.approved}
            <span class="dot" role="img" aria-label="Waiting for you"></span>
          {/if}
          {#if id === "connections" && failed.length}
            <span class="dot" role="img" aria-label="Something failed"></span>
          {/if}
        </a>
      {/each}
    </nav>
    <span class="fresh">
      {#if status?.loading}Loading…{:else if loadedAt}Loaded {api.ago(
          loadedAt,
          now,
        )}{/if}
    </span>
    {#if inbox?.enabled}
      <Inbox
        items={inbox.items}
        discord={inbox.discord}
        {now}
        first={!user?.admin}
        {seen}
        {go}
        reload={load}
      />
    {/if}
    {#if session?.signIn && user}
      <span class="who">{user.name}</span>
      <button class="btn" onclick={signOut}>Sign out</button>
    {/if}
  </header>
  {#if error}
    <div class="alert" role="alert"><strong>{error}</strong></div>
  {:else if failed.length}
    <div class="alert" role="alert">
      <span>
        <strong>
          {failed.map((c) => c.label).join(" and ")}
          {failed.length > 1 ? "aren't" : "isn't"} working.
        </strong>
        There is no preview until this is fixed, because titles could look unwatched.
        {retry}
      </span>
      <a href="#connections">Show connections</a>
    </div>
  {/if}
  <main>
    {#if page === "rules"}
      <Rules
        {rules}
        {titles}
        editable={user?.admin ?? false}
        show={(rule, way) => {
          filter = { rule, way };
          location.hash = "#preview";
        }}
        {failure}
      />
    {:else if page === "requests"}
      <Requests
        {requests}
        changed={async () => {
          await loadTitles();
          requests = await api.getRequests();
        }}
        {failure}
      />
    {:else if page === "removals"}
      {#if removals}
        <Removals
          {removals}
          {now}
          loading={status?.loading ?? false}
          changed={async () => {
            await load();
            await loadTitles();
          }}
          {failure}
        />
      {/if}
    {:else if page === "people"}
      <People
        {loadedAt}
        changed={() => loadTitles().catch(failure)}
        {failure}
      />
    {:else if page === "connections"}
      <Connections {status} {now} {refresh} {failure} />
    {:else if failed.length}
      <h1>No preview right now</h1>
      <p class="muted">
        Leavarr doesn't guess, because titles could look unwatched.
      </p>
    {:else if titles?.ready && rules}
      {#key `${linked} ${visits}`}
        <Preview
          {titles}
          {now}
          {filter}
          {linked}
          {rules}
          admin={user?.admin ?? false}
          changed={loadTitles}
        />
      {/key}
    {:else if titles && !user?.admin}
      <h1>No titles right now</h1>
      <p class="muted">Leavarr is loading or can't reach a server.</p>
    {:else if status?.loading}
      <h1>Loading your titles</h1>
      <p class="muted">
        The first time can take a few minutes, because it fetches everyone's
        whole watch history. If you stop Leavarr, it continues from there next
        time.
      </p>
      <div class="narrow"><Loading {status} /></div>
    {/if}
  </main>
{/if}
