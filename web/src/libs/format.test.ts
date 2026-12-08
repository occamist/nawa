import { describe, expect, it } from "vitest";
import { formatBytes } from "./format";

const KiB = 1024;
const MiB = 1024 ** 2;
const GiB = 1024 ** 3;

describe("formatBytes", () => {
  it.each([
    { name: "omits .00", bytes: 3 * GiB, want: "3 GiB" },
    { name: "shortens .50 to .5", bytes: 1.5 * KiB, want: "1.5 KiB" },
    { name: "shortens .40 to .4", bytes: 222.4 * MiB, want: "222.4 MiB" },
    { name: "keeps two decimals", bytes: 1393, want: "1.36 KiB" },
    { name: "rounds to two decimals", bytes: 14770121, want: "14.09 MiB" },
    { name: "omits decimals that round to .00", bytes: 2 * MiB + 1, want: "2 MiB" },
  ])("$name: $bytes -> $want", ({ bytes, want }) => {
    expect(formatBytes(bytes)).toBe(want);
  });

  it.each([
    { bytes: 0, want: "0 B" },
    { bytes: 300, want: "300 B" },
    { bytes: 300.6, want: "301 B" },
    { bytes: 1023, want: "1023 B" },
    { bytes: KiB, want: "1 KiB" },
    { bytes: MiB, want: "1 MiB" },
    { bytes: GiB, want: "1 GiB" },
  ])("picks the unit: $bytes -> $want", ({ bytes, want }) => {
    expect(formatBytes(bytes)).toBe(want);
  });
});
