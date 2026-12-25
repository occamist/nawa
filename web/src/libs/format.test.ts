import { describe, expect, it } from "vitest";
import { compareAddress, formatBytes, splitRepoTag } from "./format";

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

describe("compareAddress", () => {
  it.each([
    { name: "compares octets as numbers", a: "2.0.0.0/8", b: "172.17.0.0/16", want: -1 },
    { name: "compares the second octet", a: "172.9.0.0/16", b: "172.17.0.0/16", want: -1 },
    { name: "compares the last octet", a: "10.0.0.2", b: "10.0.0.10", want: -1 },
    { name: "is equal for the same subnet", a: "172.17.0.0/16", b: "172.17.0.0/16", want: 0 },
    { name: "puts a shorter prefix first", a: "10.0.0.0/8", b: "10.0.0.0/24", want: -1 },
    { name: "puts an address before the same address with a prefix", a: "10.0.0.0", b: "10.0.0.0/8", want: -1 },
    { name: "puts IPv4 before IPv6", a: "fd00::/64", b: "10.0.0.0/8", want: 1 },
    { name: "puts IPv6 after IPv4", a: "10.0.0.0/8", b: "fd00::/64", want: -1 },
  ])("$name: $a vs $b", ({ a, b, want }) => {
    expect(Math.sign(compareAddress(a, b))).toBe(want);
  });

  it("orders IPv6 as text", () => {
    expect(compareAddress("fd00::/64", "fe80::/64")).toBeLessThan(0);
  });

  it("sorts a list of subnets", () => {
    const subnets = ["172.20.0.0/16", "10.1.0.0/24", "172.9.0.0/16", "192.168.0.0/24", "10.0.0.0/8"];
    expect([...subnets].sort(compareAddress)).toEqual([
      "10.0.0.0/8",
      "10.1.0.0/24",
      "172.9.0.0/16",
      "172.20.0.0/16",
      "192.168.0.0/24",
    ]);
  });
});

describe("splitRepoTag", () => {
  it.each([
    { input: "nginx:1.27", want: ["nginx", "1.27"] },
    { input: "nginx", want: ["nginx", "latest"] },
    { input: "localhost:5000/nginx:latest", want: ["localhost:5000/nginx", "latest"] },
    { input: "localhost:5000/app:<none>", want: ["localhost:5000/app", "<none>"] },
    { input: "<none>:<none>", want: ["<none>", "<none>"] },
  ])("splits $input", ({ input, want }) => {
    expect(splitRepoTag(input)).toEqual(want);
  });
});
