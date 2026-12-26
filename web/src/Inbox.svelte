<script lang="ts">
  import { SvelteSet } from "svelte/reactivity";
  import * as api from "./api";
  import Icon from "./Icon.svelte";

  let {
    items,
    discord,
    now,
    first,
    seen,
    go,
    reload,
  }: {
    items: api.InboxItem[];
    discord?: api.Discord;
    reload: () => Promise<void>;
    now: number;
    // Whether nothing in the header is to the left of it.
    first: boolean;
    seen: (id: number) => void;
    go: (hash: string) => void;
  } = $props();

  // The icon, the colour and the link of each kind.
  const kinds: Record<
    api.InboxItem["kind"],
    [icon: string, look: string, link?: string, hash?: string]
  > = {
    leaving: ["time", "bad", "Protect it"],
    ending: ["shield", "warn", "Protect it for longer"],
    approved: ["check", "good"],
    denied: ["cross", "bad"],
    requested: ["who", "", "Answer the request", "#requests"],
    limit: ["warn", "warn", "Show removals", "#removals"],
    removal: ["warn", "bad", "Show removals", "#removals"],
    connection: ["warn", "bad", "Show connections", "#connections"],
  };

  // How connecting ended, when someone comes back from Discord.
  const back = new URLSearchParams(location.search).get("discord");
  if (back) history.replaceState(null, "", location.pathname + location.hash);

  let open = $state(!!back);
  let problem = $state(
    back === "failed" ? "Discord couldn't be connected. Try again later." : "",
  );
  let busy = $state(false);
  let bell = $state<HTMLButtonElement>();
  let box = $state<HTMLElement>();
  // What was new when it opened stays marked until it closes.
  const marked = new SvelteSet<number>();

  const fresh = $derived(items.filter((item) => item.new));

  $effect(() => {
    if (!open || !fresh.length) return;
    for (const { id } of fresh) marked.add(id);
    seen(items[0].id);
  });

  function show(value: boolean) {
    open = value;
    if (value) return;
    marked.clear();
    problem = "";
  }

  async function change(action: "test" | "disconnect") {
    busy = true;
    problem = "";
    try {
      await api.changeDiscord(action);
      await reload();
    } catch {
      problem = "That didn't work. Try again later.";
    }
    busy = false;
  }

  function away(event: MouseEvent) {
    const target = event.target as Node;
    if (open && !box?.contains(target) && !bell?.contains(target)) show(false);
  }

  function escape(event: KeyboardEvent) {
    if (event.key !== "Escape" || !open) return;
    show(false);
    bell?.focus();
  }

  function follow({ kind, title }: api.InboxItem) {
    show(false);
    go(kinds[kind][3] ?? `#preview/${encodeURIComponent(title ?? "")}`);
  }

  // What was asked of someone needs no link once it is over.
  const hasLink = ({ kind, settledAt }: api.InboxItem) =>
    kinds[kind][2] && !(settledAt && /leaving|requested/.test(kind));

  function outcome({ kind, settledAt }: api.InboxItem) {
    if (!settledAt)
      return kind === "removal"
        ? "Leavarr tries again after the next load."
        : "";
    if (kind === "leaving") return "Your request has left.";
    const at = new Date(settledAt);
    const time = at.toLocaleTimeString("en-GB", {
      hour: "2-digit",
      minute: "2-digit",
    });
    const today = at.toDateString() === new Date(now).toDateString();
    const when = today ? time : `${time} on ${api.day(settledAt)}`;
    if (kind === "connection") return `It has worked again since ${when}.`;
    if (kind === "removal") return `It worked at ${when}.`;
    if (kind === "requested") return "It isn't waiting any more.";
    return kind === "limit" ? "It isn't waiting any more." : "";
  }
  const textOf = (item: api.InboxItem) =>
    item.kind === "leaving" && item.settledAt
      ? outcome(item)
      : `${item.text} ${outcome(item)}`;
</script>

<svelte:window onclick={away} onkeydown={escape} />

<button
  bind:this={bell}
  class={["bell", { first }]}
  aria-haspopup="dialog"
  aria-expanded={open}
  aria-label={fresh.length
    ? `Notifications, ${fresh.length} new`
    : "Notifications"}
  onclick={() => show(!open)}
>
  <Icon name="bell" />
  {#if fresh.length}<span class="count">{fresh.length}</span>{/if}
</button>

{#if open}
  <div bind:this={box} class="inbox" role="dialog" aria-label="Notifications">
    <header>
      <h2>Notifications</h2>
      <button
        class="close"
        aria-label="Close"
        onclick={() => {
          show(false);
          bell?.focus();
        }}
      >
        ×
      </button>
    </header>
    {#if items.length}
      <ul>
        {#each items as item (item.id)}
          <li
            class={[
              kinds[item.kind][1],
              { new: item.new || marked.has(item.id) },
            ]}
          >
            <Icon name={kinds[item.kind][0]} />
            <div>
              <div class="line">
                <strong>{item.heading}</strong>
                <span class="muted">{api.agoDay(item.at, now)}</span>
              </div>
              <p>{textOf(item)}</p>
              {#if hasLink(item)}
                <button class="link" onclick={() => follow(item)}>
                  {kinds[item.kind][2]}
                </button>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="empty">
        Nothing yet. You hear here when something you requested is about to
        leave.
      </p>
    {/if}
    {#if discord}
      {#snippet disconnect()}
        <button
          class="link"
          disabled={busy}
          onclick={() => change("disconnect")}
        >
          Disconnect
        </button>
      {/snippet}
      <div
        class={[
          "also",
          discord.connected && (discord.refused ? "warn" : "good"),
        ]}
      >
        {#if !discord.connected}
          <Icon name="message" />
          <span>Get these on Discord too</span>
          <a class="btn" href="/api/discord/connect">Connect Discord</a>
        {:else if discord.refused}
          <Icon name="warn" />
          <span>
            Discord doesn't let Leavarr message <strong>{discord.name}</strong>.
            Join a Discord server that the bot is in, and allow messages from
            its members.
          </span>
          <div class="buttons">
            <button class="btn" disabled={busy} onclick={() => change("test")}>
              Try again
            </button>
            {@render disconnect()}
          </div>
        {:else}
          <Icon name="check" />
          <span>Also sent to <strong>{discord.name}</strong> on Discord</span>
          {@render disconnect()}
        {/if}
        {#if problem}
          <p class="problem" role="alert">{problem}</p>
        {/if}
      </div>
    {/if}
  </div>
{/if}
