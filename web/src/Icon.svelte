<script lang="ts" module>
  const shapes: Record<string, string[]> = {
    who: ["M8 8a4 4 0 1 0 8 0a4 4 0 1 0-8 0", "M4 21c0-4 4-6 8-6s8 2 8 6"],
    view: [
      "M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12z",
      "M9 12a3 3 0 1 0 6 0a3 3 0 1 0-6 0",
    ],
    time: ["M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0", "M12 7v5l3 2"],
    other: ["M4 4h8l9 9-8 8-9-9z", "M8 8h.01"],
    bell: ["M6 16V11a6 6 0 0 1 12 0v5l2 2H4z", "M10 21h4"],
    message: ["M4 5h16v11H10l-5 4v-4H4z"],
    check: ["M5 13l4 4L19 7"],
    cross: ["M6 6l12 12M18 6L6 18"],
    shield: ["M12 3l8 3v6c0 5-3.5 8-8 9c-4.5-1-8-4-8-9V6z"],
    warn: ["M12 4l9 16H3z", "M12 10v4M12 17h.01"],
    next: ["M5 12h14M13 6l6 6-6 6"],
    group: ["M4 5h16v14H4z", "M8 9h8M8 13h8"],
    delete: ["M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13"],
    delete_files: ["M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13"],
    unmonitor: [
      "M5 5l14 14",
      "M4 12a8 8 0 0 1 2-5M20 12a8 8 0 0 0-10-8M9 20a8 8 0 0 0 8-2",
    ],
    add_import_exclusion: ["M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0", "M6 6l12 12"],
    remove_from_seerr: ["M6 6l12 12M18 6L6 18"],
    delete_from_server: ["M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13"],
    set_quality_profile: [
      "M4 7h9M17 7h3M4 17h3M11 17h9",
      "M13 7a2 2 0 1 0 4 0a2 2 0 1 0-4 0",
      "M7 17a2 2 0 1 0 4 0a2 2 0 1 0-4 0",
    ],
    add_tag: ["M4 4h8l9 9-8 8-9-9z", "M8 8h.01"],
    tag_while_waiting: ["M4 4h8l9 9-8 8-9-9z", "M8 8h.01"],
    add_to_collection: ["M4 8h16v12H4z", "M6 4h12"],
    show_time_left: ["M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0", "M12 7v5l3 2"],
    remove_torrent: ["M12 4v12M7 11l5 5 5-5M5 20h14"],
  };
</script>

<script lang="ts">
  let { name }: { name: string } = $props();
</script>

<svg class="icon" viewBox="0 0 24 24" aria-hidden="true">
  {#each shapes[name] as d (d)}<path {d} />{/each}
</svg>
