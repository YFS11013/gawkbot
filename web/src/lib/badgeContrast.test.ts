import postcss from "postcss";
import { describe, expect, it } from "vitest";

import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const GLOBAL_CSS = join(HERE, "../styles/global.css");
const NEX_DARK_CSS = join(HERE, "../../public/themes/nex-dark.css");

type Rgb = readonly [number, number, number];

function declarations(
  files: readonly string[],
  selectors: readonly string[],
): Map<string, string> {
  const result = new Map<string, string>();
  for (const file of files) {
    const root = postcss.parse(readFileSync(file, "utf8"));
    root.walkRules((rule) => {
      if (!rule.selectors.some((selector) => selectors.includes(selector)))
        return;
      rule.walkDecls((declaration) => {
        result.set(declaration.prop, declaration.value);
      });
    });
  }
  return result;
}

function required(values: Map<string, string>, property: string): string {
  const value = values.get(property);
  if (!value) throw new Error(`Missing CSS declaration: ${property}`);
  return value;
}

function hexRgb(hex: string): Rgb {
  const normalized = hex.replace("#", "");
  if (!/^[0-9a-f]{6}$/i.test(normalized)) {
    throw new Error(`Unsupported hex colour: ${hex}`);
  }
  return [
    Number.parseInt(normalized.slice(0, 2), 16),
    Number.parseInt(normalized.slice(2, 4), 16),
    Number.parseInt(normalized.slice(4, 6), 16),
  ];
}

function resolveColor(value: string, variables: Map<string, string>): Rgb {
  const input = value.trim();
  const variable = /^var\((--[\w-]+)\)$/.exec(input);
  if (variable) {
    return resolveColor(required(variables, variable[1]), variables);
  }

  const mix =
    /^color-mix\(in srgb,\s*(.+?)\s+(\d+(?:\.\d+)?)%,\s*(.+?)\)$/.exec(input);
  if (mix) {
    const first = resolveColor(mix[1], variables);
    const second = resolveColor(mix[3], variables);
    const firstWeight = Number(mix[2]) / 100;
    return [
      first[0] * firstWeight + second[0] * (1 - firstWeight),
      first[1] * firstWeight + second[1] * (1 - firstWeight),
      first[2] * firstWeight + second[2] * (1 - firstWeight),
    ];
  }

  return hexRgb(input);
}

function relativeLuminance([red, green, blue]: Rgb): number {
  const linear = [red, green, blue].map((channel) => {
    const srgb = channel / 255;
    return srgb <= 0.04045 ? srgb / 12.92 : ((srgb + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2];
}

function contrastRatio(first: Rgb, second: Rgb): number {
  const luminances = [relativeLuminance(first), relativeLuminance(second)].sort(
    (a, b) => b - a,
  );
  return (luminances[0] + 0.05) / (luminances[1] + 0.05);
}

describe("badge contrast", () => {
  it("keeps the warning badge at WCAG AA in nex-dark", () => {
    const variables = declarations(
      [GLOBAL_CSS, NEX_DARK_CSS],
      [":root", 'html[data-theme="nex-dark"]'],
    );
    const badge = declarations(
      [GLOBAL_CSS, NEX_DARK_CSS],
      [".badge-yellow", 'html[data-theme="nex-dark"] .badge-yellow'],
    );

    const foreground = resolveColor(required(badge, "color"), variables);
    const background = resolveColor(required(badge, "background"), variables);
    const ratio = contrastRatio(foreground, background);

    expect(
      ratio,
      `nex-dark .badge-yellow contrast is ${ratio.toFixed(3)}:1`,
    ).toBeGreaterThanOrEqual(4.5);
  });
});
