// The page's own stylesheet as one text, for the tests that read a rule from it: index.css is the
// list of its parts (styles/*.css), in the order the page applies them.
import { readFileSync } from "node:fs";

const src = new URL("../", import.meta.url);
const read = (file) => readFileSync(new URL(file, src), "utf8");

export const indexCss = read("index.css").replace(
  /@import "\.\/(styles\/[\w-]+\.css)";/g,
  (_, part) => read(part),
);
