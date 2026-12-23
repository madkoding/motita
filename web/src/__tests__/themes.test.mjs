// The colour themes (themes.css): every scheme defines the same tokens in both modes, the text and
// accent colours clear WCAG AA (4.5:1) on every surface of their palette, the picker's names are
// translated, and the script that applies the saved theme before the first paint agrees with
// theme.ts. Run with: node --test web/src/__tests__/themes.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { JSDOM } from "jsdom";
import { indexCss } from "./styles.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const read = (...p) => readFileSync(join(here, "..", "..", ...p), "utf8");
const themes = read("src", "themes.css");
const index = indexCss;
const themeTs = read("src", "theme.ts");

const AA = 4.5;
const TOKENS = [
  "--color-accent",
  "--accent-rgb",
  "--neon-cyan",
  "--neon-rgb",
  "--s0",
  "--s1",
  "--s2",
  "--s3",
  "--bg-rgb",
  "--ov-rgb",
  "--t1",
  "--t2",
  "--t3",
  "--t4",
  "--c-red",
  "--c-green",
  "--c-amber",
  "--c-violet",
  "--c-sky",
  "--color-danger",
  "--color-warning",
  "--color-surface-solid",
  "--color-surface-opaque",
  "--veil",
  "--well-k",
  "--on-accent",
];
const SCHEMES = [
  "motita",
  "violet",
  "forest",
  "amber",
  "rose",
  "graphite",
  "slate",
  "midnight",
  "dusk",
  "coffee",
  "ember",
  "olive",
  "sand",
];

// palettes returns, per "mode/scheme", the declarations of its block.
function palettes() {
  const out = {};
  const re = /\/\* (\w+), (dark|light) \*\/\n:is\([^{]*\{([^}]*)\}/g;
  for (const [, scheme, mode, body] of themes.matchAll(re)) {
    out[`${mode}/${scheme}`] = Object.fromEntries(
      [...body.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map((m) => [
        m[1],
        m[2].trim(),
      ]),
    );
  }
  return out;
}
const P = palettes();

function luminance(hex) {
  const [r, g, b] = [1, 3, 5]
    .map((i) => parseInt(hex.slice(i, i + 2), 16) / 255)
    .map((s) => (s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
const contrast = (a, b) => {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
};

test("every scheme has a dark and a light palette, each defining every token", () => {
  assert.deepEqual(
    Object.keys(P).sort(),
    SCHEMES.flatMap((s) => [`dark/${s}`, `light/${s}`]).sort(),
  );
  for (const [name, decl] of Object.entries(P)) {
    assert.deepEqual(Object.keys(decl).sort(), [...TOKENS].sort(), name);
  }
  // The default, before any attribute is set, is the original dark Motita palette.
  const root = /:root \{([^}]*)\}/.exec(themes)[1];
  for (const t of TOKENS) {
    assert.ok(root.includes(`${t}:`), `:root defines ${t}`);
  }
  assert.equal(
    /--color-accent:\s*([^;]+);/.exec(root)[1],
    P["dark/motita"]["--color-accent"],
  );
});

test("text, signal colours and the accent clear AA on every surface of every palette", () => {
  for (const [name, d] of Object.entries(P)) {
    for (const surface of ["--s0", "--s1", "--s2", "--s3"]) {
      for (const fg of [
        "--t1",
        "--t2",
        "--t3",
        "--t4",
        "--c-red",
        "--c-green",
        "--c-amber",
        "--c-violet",
        "--c-sky",
        "--color-accent",
      ]) {
        const ratio = contrast(d[fg], d[surface]);
        assert.ok(
          ratio >= AA,
          `${name}: ${fg} ${d[fg]} on ${surface} ${d[surface]} is ${ratio.toFixed(2)}:1`,
        );
      }
    }
    const onDanger = contrast(d["--on-accent"], d["--color-danger"]);
    assert.ok(onDanger >= AA, `${name}: on the red ${onDanger.toFixed(2)}:1`);
    const onAccent = contrast(d["--on-accent"], d["--color-accent"]);
    if (name !== "dark/motita") {
      assert.ok(
        onAccent >= AA,
        `${name}: text on the accent is ${onAccent.toFixed(2)}:1`,
      );
    }
  }
});

// Audit F186: a filled button wrote white on the bright accents of the dark palettes (2.5:1 and
// less), and the chosen provider wrote the accent's near black on a dark tile.
test("text on the accent takes the colour made for it, and only there", () => {
  const rules = [...index.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({
    name: m[1].trim().split("\n").pop(),
    accent: /background(-color)?:\s*var\(--color-accent\);/.test(m[2]),
    color: /(?:^|[\s;])color:\s*([^;]+);/.exec(m[2])?.[1],
  }));
  assert.match(
    themes,
    /\.bg-danger\.text-white,\s*\.connection-banner,[^{]*\{\s*color: var\(--on-accent\)/,
  );
  const filled = rules.filter((r) => r.accent && r.color);
  assert.ok(filled.length >= 4, "the scan finds the filled buttons");
  for (const r of filled) {
    assert.equal(r.color, "var(--on-accent)", r.name);
  }
  for (const r of rules.filter((x) => x.color === "var(--on-accent)")) {
    assert.ok(r.accent, `${r.name}: --on-accent without the accent under it`);
  }
});

test("light palettes are light and dark ones are dark", () => {
  for (const [name, d] of Object.entries(P)) {
    const l = luminance(d["--s1"]);
    if (name.startsWith("light/")) {
      assert.ok(l > 0.5, name);
      assert.equal(d["--ov-rgb"], "0 0 0");
    } else {
      assert.ok(l < 0.05, name);
      if (/\/(slate|midnight|dusk|coffee|ember|olive|sand)$/.test(name)) {
        assert.ok(
          l > 0.015,
          `${name} is a mid-dark, lighter than the dark default`,
        );
      }
      assert.equal(d["--ov-rgb"], "255 255 255");
    }
  }
});

test("the dark pale-text colours index.css spells out each have a light tone, and code and terminals reset them", () => {
  const used = [
    ...new Set(
      [...index.matchAll(/var\((--k-[0-9a-f]{6}),/g)].map((m) => m[1]),
    ),
  ];
  assert.ok(used.length > 10);
  const light = /html\[data-mode="light"\] \{([^}]*)\}/.exec(themes)[1];
  const reset = /term-drawer\) \{([^}]*)\}/.exec(themes)[1];
  for (const k of used) {
    const line = light.split("\n").find((l) => l.trim().startsWith(`${k}:`));
    assert.ok(line, `${k} has a light tone`);
    const tone = line.split(":")[1].replace(";", "").trim();
    assert.ok(
      contrast(tone, "#dee1e6") >= AA,
      `${k} ${tone} is readable on a light surface`,
    );
    assert.ok(
      reset.includes(`${k}: initial;`),
      `${k} goes back inside code and terminals`,
    );
  }
});

// varsIn returns the custom properties a CSS block declares.
const varsIn = (body) =>
  Object.fromEntries(
    [...body.matchAll(/(--[\w-]+):\s*([^;]+);/g)].map((m) => [
      m[1],
      m[2].trim(),
    ]),
  );

// Audit F149: the block kept its colours for a dark ground, and its ground was a tint of 6 % black
// over a light card. The contrast is measured against the ground the block really has.
test("code clears AA on the ground of its own block, in every palette", () => {
  // resolve reads a colour through the variables of the block; one set to initial is its fallback.
  const resolve = (value, vars) => {
    const m = /^var\((--[\w-]+)(?:,\s*([^)]+))?\)$/.exec(value);
    if (!m) {
      return value;
    }
    const set = vars[m[1]];
    return resolve(set && set !== "initial" ? set : m[2], vars);
  };
  const rgb = (hex) =>
    [1, 3, 5].map((i) => Number.parseInt(hex.slice(i, i + 2), 16));
  // over puts black at `alpha` over an opaque colour.
  const over = (alpha, hex) =>
    "#" +
    rgb(hex)
      .map((v) =>
        Math.round(v * (1 - alpha))
          .toString(16)
          .padStart(2, "0"),
      )
      .join("");
  const colours = [
    /\.markdown-body pre code \{[^}]*\n {2}color: ([^;]+);/.exec(index)[1],
    ...[...index.matchAll(/\.markdown-body \.hljs-[^{]*\{([^}]*)\}/g)]
      .map((m) => /color: ([^;]+);/.exec(m[1])?.[1])
      .filter(Boolean),
  ];
  assert.ok(colours.length >= 8, "the highlight colours were found");
  const k = Number(
    /\.markdown-body pre \{[^}]*rgb\(0 0 0 \/ calc\(([\d.]+) \* var\(--well-k\)\)\)/.exec(
      index,
    )[1],
  );
  const shared =
    /html\[data-mode="light"\] :is\(\.markdown-body pre[^{]*\{([^}]*)\}/;
  const own = /html\[data-mode="light"\] \.markdown-body pre \{([^}]*)\}/.exec(
    themes,
  )[1];
  for (const [name, d] of Object.entries(P)) {
    let vars = d;
    let grounds = ["--s0", "--s1", "--s2", "--s3"].map((s) =>
      over(k * Number(d["--well-k"]), d[s]),
    );
    if (name.startsWith("light/")) {
      vars = { ...d, ...varsIn(shared.exec(themes)[1]), ...varsIn(own) };
      grounds = [resolve(/background: ([^;]+);/.exec(own)[1], vars)];
      assert.match(grounds[0], /^#[0-9a-f]{6}$/, "the block is opaque");
    }
    for (const ground of grounds) {
      for (const c of colours) {
        const ratio = contrast(resolve(c, vars), ground);
        assert.ok(
          ratio >= AA,
          `${name}: ${c} on ${ground} is ${ratio.toFixed(2)}:1`,
        );
      }
    }
  }
});

test("the page loads theme-init.js before anything paints, and the two theme lists agree", () => {
  const html = read("index.html");
  assert.match(html, /src="\/theme-init\.js"/);
  assert.ok(
    html.indexOf("theme-init.js") < html.indexOf("/src/main.tsx"),
    "a blocking script ahead of the bundle",
  );
  const init = read("public", "theme-init.js");
  const listed = /\^\(([\w|]+)\)\$/.exec(init)[1].split("|");
  const ts = /SCHEMES: Scheme\[\] = \[([^\]]*)\]/
    .exec(themeTs)[1]
    .match(/"(\w+)"/g)
    .map((s) => s.slice(1, -1));
  assert.deepEqual(listed, ts);
  assert.deepEqual(ts, SCHEMES);
});

// run executes theme-init.js on a bare page, with what the browser would hold.
function run({ saved, wallpaper, prefersLight = false, broken = false }) {
  const dom = new JSDOM(
    '<!doctype html><html style="color-scheme: dark"><head><meta name="color-scheme" content="dark"><meta name="theme-color" content="#0f1012"></head></html>',
    { url: "http://localhost/", runScripts: "dangerously" },
  );
  const w = dom.window;
  w.matchMedia = () => ({ matches: prefersLight });
  if (saved !== undefined) {
    w.localStorage.setItem("motita.ui.theme", saved);
  }
  if (wallpaper !== undefined) {
    w.localStorage.setItem("motita.ui.wallpaper", wallpaper);
  }
  if (broken) {
    Object.defineProperty(w, "localStorage", {
      get() {
        throw new Error("denied");
      },
    });
  }
  const script = w.document.createElement("script");
  script.textContent = read("public", "theme-init.js");
  w.document.head.append(script);
  const root = w.document.documentElement;
  return {
    mode: root.dataset.mode,
    scheme: root.dataset.scheme,
    wallpaper: root.dataset.wallpaper,
    scheme_hint: root.style.colorScheme,
    meta: w.document
      .querySelector('meta[name="color-scheme"]')
      .getAttribute("content"),
    bar: w.document
      .querySelector('meta[name="theme-color"]')
      .getAttribute("content"),
  };
}

test("theme-init.js applies the saved theme before the first paint, like theme.ts", () => {
  assert.deepEqual(run({}), {
    mode: "dark",
    scheme: "motita",
    wallpaper: "off",
    scheme_hint: "dark",
    meta: "dark",
    bar: "#0f1012",
  });
  const light = run({
    saved: JSON.stringify({ mode: "light", scheme: "rose" }),
  });
  assert.deepEqual(light, {
    mode: "light",
    scheme: "rose",
    wallpaper: "off",
    scheme_hint: "light",
    meta: "light",
    bar: "#f6f7f9",
  });
  assert.equal(
    run({
      saved: JSON.stringify({ mode: "dark", scheme: "amber" }),
      prefersLight: true,
    }).mode,
    "dark",
  );
  assert.equal(
    run({ saved: JSON.stringify({ mode: "system" }), prefersLight: true }).mode,
    "light",
  );
  assert.equal(
    run({ prefersLight: true }).mode,
    "light",
    "no choice follows the system",
  );
  assert.equal(run({ prefersLight: false }).mode, "dark");
  assert.equal(
    run({ wallpaper: "on" }).wallpaper,
    "on",
    "the background image is drawn from the first paint when it was switched on",
  );
  assert.equal(run({ wallpaper: "yes" }).wallpaper, "off");
  const odd = run({ saved: JSON.stringify({ mode: "sepia", scheme: "neon" }) });
  assert.deepEqual(
    [odd.mode, odd.scheme],
    ["dark", "motita"],
    "unknown values fall back",
  );
  assert.deepEqual(run({ saved: "{not json" }).scheme, "motita");
  assert.equal(
    run({ broken: true, prefersLight: true }).mode,
    "light",
    "storage that throws is no reason to fail",
  );
});

test("the names the picker shows are translated", () => {
  const es = read("src", "i18n.es.ts");
  for (const key of [
    "Themes",
    "Mode",
    "Color scheme",
    "Follow the system",
    "Light",
    "Dark",
    "Violet",
    "Forest",
    "Amber",
    "Rose",
    "Graphite",
    "Slate",
    "Midnight",
    "Dusk",
    "Coffee",
    "Ember",
    "Olive",
    "Sand",
  ]) {
    assert.ok(es.includes(`  ${key}: "`) || es.includes(`  "${key}": "`), key);
  }
});

// Audit U10: the folded usage panel's summary row was near-white text, a ghost line on a light
// sidebar. Its text colours follow the theme's tokens now.
test("the provider usage panel takes its text colours from the theme", () => {
  const start = index.indexOf(".provider-usage-toggle {");
  const end = index.indexOf("}", index.indexOf(".provider-summary-window {"));
  const block = index.slice(start, end);
  assert.ok(start > 0 && end > start);
  assert.doesNotMatch(block, /color: #[0-9a-f]{6};/i);
  assert.match(block, /\.provider-summary \{[^}]*color: var\(--t1\);/);
});
