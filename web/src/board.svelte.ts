import { tick } from "svelte";
import type { Blocks, Rule } from "./api";
import {
  isEarly,
  isNest,
  newComparison,
  newDraft,
  newNest,
  newStep,
  newWay,
  toDraft,
  type Draft,
  type Nest,
  type Node,
  type Step,
} from "./blocks";

// What a block in the list makes.
export type Made =
  { field: string } | { group: Nest["group"] } | { step: string };

type Block = Node | Step;

const isStep = (block: Block): block is Step => "step" in block;

function make(made: Made): Block {
  if ("field" in made) return newComparison(made.field);
  if ("group" in made) return newNest(made.group);
  return newStep(made.step);
}

// Board has the blocks of the rule that is edited, and moves them. A place is
// "early", "late", "way-" with the ID of a way or "nest-" with that of a group.
export class Board {
  readonly saved: Rule | undefined;
  readonly blocks: Blocks;
  draft = $state<Draft>(newDraft());
  // The way that gets the blocks that are clicked.
  active = $state(0);
  // The block that can be dragged, because its grip is held.
  held = $state(0);
  dragged = $state(0);
  // Where the dragged block would go.
  mark = $state.raw<{ place: string; index: number }>();
  #made: Made | undefined;

  constructor(saved: Rule | undefined, blocks: Blocks) {
    this.saved = saved;
    this.blocks = blocks;
    this.reset();
  }

  reset() {
    this.draft = this.saved?.source
      ? toDraft(this.saved.source, this.blocks)
      : newDraft();
    this.active = this.draft.ways[0]?.id ?? 0;
  }

  addWay() {
    const way = newWay();
    this.draft.ways.push(way);
    this.active = way.id;
  }

  removeWay(id: number) {
    this.draft.ways = this.draft.ways.filter((way) => way.id !== id);
    if (this.active === id) this.active = this.draft.ways.at(-1)?.id ?? 0;
  }

  #find(id: number) {
    const look = (
      list: Block[],
    ): { list: Block[]; index: number } | undefined => {
      const index = list.findIndex((block) => block.id === id);
      if (index >= 0) return { list, index };
      for (const block of list) {
        const found =
          !isStep(block) && isNest(block) ? look(block.items) : undefined;
        if (found) return found;
      }
      return undefined;
    };
    for (const list of [
      ...this.draft.ways.map(({ items }) => items),
      this.draft.steps,
    ]) {
      const found = look(list);
      if (found) return found;
    }
    return undefined;
  }

  #get(id: number) {
    const found = this.#find(id);
    return found?.list[found.index];
  }

  remove(id: number) {
    const found = this.#find(id);
    found?.list.splice(found.index, 1);
  }

  #sameTime = (step: Step) =>
    this.draft.steps.filter((s) => isEarly(s.step) === isEarly(step.step));

  #put(block: Block, place: string, index: number) {
    if (isStep(block)) {
      const next = this.#sameTime(block)[index];
      const { steps } = this.draft;
      steps.splice(next ? steps.indexOf(next) : steps.length, 0, block);
      return;
    }
    const id = Number(place.split("-")[1]);
    const way = this.draft.ways.find((way) => way.id === id);
    if (way) {
      way.items.splice(index, 0, block);
      this.active = id;
      return;
    }
    const nest = this.#get(id);
    if (nest && !isStep(nest) && isNest(nest))
      nest.items.splice(index, 0, block);
  }

  // add puts a new block at the end and returns its ID.
  add(made: Made) {
    const block = make(made);
    this.#put(block, `way-${this.active}`, Infinity);
    return block.id;
  }

  // move goes one place up or down, also into the next way.
  move(id: number, by: 1 | -1) {
    const found = this.#find(id);
    const block = this.#get(id);
    if (!found || !block) return;
    const { list, index } = found;
    if (isStep(block)) {
      const same = this.#sameTime(block);
      const other = same[same.findIndex((s) => s.id === id) + by];
      if (!other) return;
      const at = list.findIndex((s) => s.id === other.id);
      [list[index], list[at]] = [other, block];
    } else if (list[index + by]) {
      list.splice(index, 1);
      list.splice(index + by, 0, block);
    } else {
      const { ways } = this.draft;
      const at = ways.findIndex(({ items }) => items[index]?.id === id);
      const next = at < 0 ? undefined : ways[at + by];
      if (!next) return;
      list.splice(index, 1);
      next.items.splice(by > 0 ? 0 : next.items.length, 0, block);
    }
  }

  start(event: DragEvent, dragged: Made | number) {
    event.stopPropagation();
    event.dataTransfer?.setData("text/plain", "");
    if (event.dataTransfer) event.dataTransfer.effectAllowed = "move";
    if (typeof dragged !== "number") {
      this.#made = dragged;
      return;
    }
    // The browser first has to take the picture that follows the pointer.
    setTimeout(() => {
      if (this.held === dragged) this.dragged = dragged;
    });
  }

  stop = () => {
    this.#made = this.mark = undefined;
    this.held = this.dragged = 0;
  };

  #step() {
    if (this.#made) return "step" in this.#made ? this.#made.step : undefined;
    const block = this.#get(this.held);
    return block && isStep(block) ? block.step : undefined;
  }

  over = (event: DragEvent) => {
    this.mark = this.#spot(event);
    if (this.mark) event.preventDefault();
  };

  #spot({ target, clientY }: DragEvent) {
    if (!(target instanceof Element) || !(this.#made || this.held)) return;
    const zone =
      target.closest<HTMLElement>(".drop") ??
      target.closest(".path, .nest")?.querySelector<HTMLElement>(".drop");
    const place = zone?.dataset.place;
    if (!zone || !place) return;
    const step = this.#step();
    const wanted = step && (isEarly(step) ? "early" : "late");
    if (wanted ? place !== wanted : place === "early" || place === "late")
      return;
    if (this.held && zone.closest(`[data-block="${this.held}"]`)) return;
    const blocks = [...zone.children].filter(
      (child) => child instanceof HTMLElement && child.dataset.block,
    );
    const index = blocks.findIndex((block) => {
      const { top, height } = block.getBoundingClientRect();
      return clientY < top + height / 2;
    });
    return { place, index: index < 0 ? blocks.length : index };
  }

  drop = (event: DragEvent) => {
    const spot = this.#spot(event);
    if (!spot) return this.stop();
    event.preventDefault();
    let { index } = spot;
    let block = this.#made && make(this.#made);
    if (!block) {
      const found = this.#find(this.held);
      block = this.#get(this.held);
      if (!found || !block) return this.stop();
      const siblings = isStep(block) ? this.#sameTime(block) : found.list;
      const here = isStep(block) || this.#placeOf(found.list) === spot.place;
      if (here && siblings.findIndex((s) => s.id === block?.id) < index)
        index--;
      found.list.splice(found.index, 1);
    }
    this.#put(block, spot.place, index);
    this.stop();
  };

  #placeOf(list: Block[]) {
    const way = this.draft.ways.find(({ items }) => items === list);
    if (way) return `way-${way.id}`;
    const nests = (nodes: Node[]): Nest[] =>
      nodes.filter(isNest).flatMap((nest) => [nest, ...nests(nest.items)]);
    const nest = this.draft.ways
      .flatMap(({ items }) => nests(items))
      .find(({ items }) => items === list);
    return nest && `nest-${nest.id}`;
  }
}

// blockElement waits until the page shows a block.
export async function blockElement(id: number) {
  await tick();
  return document.querySelector<HTMLElement>(`[data-block="${id}"]`);
}
