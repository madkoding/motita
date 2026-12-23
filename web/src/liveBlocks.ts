// The blocks of a message that is still being written, kept in the page as it grows.
//
// Each snapshot of a live answer used to replace the whole message: every paragraph already read,
// every coloured block and every formula was thrown away and built again, several times a second,
// and the browser worked out the style and the layout of all of it to add a few words at the end.
// Measured with a 20 KB answer, that was most of the page's work while it was being written. A
// message only grows at its end, so the blocks before the first one that differs stay as they are.

// Block is a top-level block as it was drawn: the HTML it came from and its nodes in the page.
export interface Block {
  html: string;
  nodes: ChildNode[];
}

// patchBlocks makes `body`, which ends in the `drawn` blocks, end in the `next` ones, and answers
// how it was drawn. Only what follows the first difference is touched; `build` makes the nodes of
// one block from its HTML.
export function patchBlocks(
  body: HTMLElement,
  drawn: Block[],
  next: string[],
  build: (html: string) => DocumentFragment,
): Block[] {
  const differs = next.findIndex((html, i) => drawn[i]?.html !== html);
  const same = differs < 0 ? next.length : differs;
  for (const block of drawn.slice(same)) {
    for (const node of block.nodes) {
      node.remove();
    }
  }
  const added = next.slice(same).map((html) => {
    const frag = build(html);
    const nodes = Array.from(frag.childNodes);
    body.append(frag);
    return { html, nodes };
  });
  return [...drawn.slice(0, same), ...added];
}
