export type Vec = readonly [number, number];

export type ArrowVariant = "works" | "decided" | "idea" | "slate" | "amber";

export const ARROW_STYLES: Record<
  ArrowVariant,
  { color: string; dash?: readonly [number, number]; head: number; half: number }
> = {
  works: { color: "#0f766e", head: 8, half: 4 },
  decided: { color: "#0f766e", dash: [4, 3], head: 8, half: 4 },
  idea: { color: "#94a3b8", dash: [2.6, 2.4], head: 6.5, half: 3.25 },
  slate: { color: "#52606d", head: 8, half: 4 },
  amber: { color: "#b45309", head: 8, half: 4 },
};

export const unit = (v: Vec): Vec => {
  const l = Math.hypot(v[0], v[1]);
  return [v[0] / l, v[1] / l];
};
export const add = (a: Vec, b: Vec, s = 1): Vec => [a[0] + b[0] * s, a[1] + b[1] * s];
export const sub = (a: Vec, b: Vec): Vec => [a[0] - b[0], a[1] - b[1]];
export const dist = (a: Vec, b: Vec) => Math.hypot(b[0] - a[0], b[1] - a[1]);
export const fmt = (v: Vec) => `${+v[0].toFixed(2)} ${+v[1].toFixed(2)}`;

/** Polygon points of an arrowhead whose tip sits at `tip`, pointing along unit `dir`. */
export function headPoints(tip: Vec, dir: Vec, variant: ArrowVariant): string {
  const { head, half } = ARROW_STYLES[variant];
  const base = add(tip, dir, -head);
  const n: Vec = [-dir[1], dir[0]];
  return [tip, add(base, n, half), add(base, n, -half)].map(fmt).join(" ");
}

/** Path length the dash pattern should assume so a stroke of true `length` starts and ends on a dash. */
export function fittedPathLength(length: number, variant: ArrowVariant): number | undefined {
  const dash = ARROW_STYLES[variant].dash;
  if (!dash) return undefined;
  const [on, off] = dash;
  const periods = Math.max(1, Math.round((length - on) / (on + off)));
  return +(periods * (on + off) + on).toFixed(3);
}

/** Length of a cubic Bézier, by sampling. */
export function bezierLength(p0: Vec, c0: Vec, c1: Vec, p1: Vec): number {
  let length = 0;
  let prev = p0;
  for (let i = 1; i <= 96; i++) {
    const t = i / 96;
    const m = 1 - t;
    const pt: Vec = [
      m * m * m * p0[0] + 3 * m * m * t * c0[0] + 3 * m * t * t * c1[0] + t * t * t * p1[0],
      m * m * m * p0[1] + 3 * m * m * t * c0[1] + 3 * m * t * t * c1[1] + t * t * t * p1[1],
    ];
    length += dist(prev, pt);
    prev = pt;
  }
  return length;
}
