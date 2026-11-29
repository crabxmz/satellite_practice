// Distinct hues that stay readable on a dark background.
const PALETTE: [number, number, number][] = [
  [56, 189, 248], // sky
  [251, 146, 60], // orange
  [163, 230, 53], // lime
  [232, 121, 249], // fuchsia
  [250, 204, 21], // amber
  [45, 212, 191], // teal
  [248, 113, 113], // red
  [167, 139, 250], // violet
];

export type RGB = [number, number, number];

/** Stable color per satellite based on its position in the fleet list. */
export function satelliteColor(index: number): RGB {
  return PALETTE[((index % PALETTE.length) + PALETTE.length) % PALETTE.length]!;
}

export const rgb = ([r, g, b]: RGB, a = 1) => `rgba(${r}, ${g}, ${b}, ${a})`;
