import { describe, expect, it } from "vitest";
import { actionBlocked, actionShown, countChangedLines, historyEntries, revision, sameYAML } from "./history";

const version = (id: string, restoredFrom = "") => ({
  version: id,
  created_at: "2026-12-30T10:00:00Z",
  restored_from: restoredFrom,
});

it("names a version by its first five characters", () => {
  expect(revision("9f86d081884c")).toBe("rev:9f86d");
});

describe("historyEntries", () => {
  const versions = [version("ccccccc", "aaaaaaa"), version("bbbbbbb"), version("aaaaaaa")];

  it.each([
    { title: "never deployed", deployed: "", want: [["Current"], [], []] },
    { title: "an older one deployed", deployed: "bbbbbbb", want: [["Current"], ["Deployed"], []] },
    { title: "the current one deployed", deployed: "ccccccc", want: [["Current", "Deployed"], [], []] },
  ])("$title", ({ deployed, want }) => {
    expect(historyEntries(versions, deployed).map((entry) => entry.badges)).toEqual(want);
  });

  it("says which version a rollback copied", () => {
    expect(historyEntries(versions, "").map((entry) => entry.note)).toEqual(["Restored from rev:aaaaa", "", ""]);
  });

  it("gives the time that a version was saved", () => {
    expect(historyEntries(versions, "")[0].savedAt).toContain("2026");
  });
});

it.each([
  { a: "a: 1\nb: 2\n", b: "a: 1\r\nb: 2\r\n", want: true },
  { a: "a: 1\n", b: "a: 2\n", want: false },
  { a: "a: 1\n", b: "a: 1", want: false },
])("sameYAML($a, $b) is $want", ({ a, b, want }) => {
  expect(sameYAML(a, b)).toBe(want);
});

it.each([
  { title: "no change", current: "a\nb\n", target: "a\nb\n", want: { added: 0, removed: 0 } },
  { title: "line ends only", current: "a\nb\n", target: "a\r\nb\r\n", want: { added: 0, removed: 0 } },
  { title: "a line changed", current: "a\nb\nc\n", target: "a\nx\nc\n", want: { added: 1, removed: 1 } },
  { title: "lines added", current: "a\nd\n", target: "a\nb\nc\nd\n", want: { added: 2, removed: 0 } },
  { title: "lines removed", current: "a\nb\nc\nd\n", target: "a\nd\n", want: { added: 0, removed: 2 } },
  { title: "two places", current: "a\nb\nc\nd\n", target: "x\nb\nc\ny\nz\n", want: { added: 3, removed: 2 } },
])("countChangedLines: $title", ({ current, target, want }) => {
  expect(countChangedLines(current, target)).toEqual(want);
});

const deploy = "Select the Current revision to deploy";
const other = "Select the Current or Deployed revision";

it.each([
  { selected: "current", badges: ["Current" as const], want: ["", "", "", ""] },
  { selected: "current and deployed", badges: ["Current" as const, "Deployed" as const], want: ["", "", "", ""] },
  { selected: "deployed", badges: ["Deployed" as const], want: [deploy, "", "", ""] },
  { selected: "an older one", badges: [], want: [deploy, other, other, other] },
])("actionBlocked: $selected selected", ({ badges, want }) => {
  const actions = ["deploy", "restart", "stop", "teardown"] as const;
  expect(actions.map((action) => actionBlocked(action, badges))).toEqual(want);
});

it.each([
  { selected: "current, not deployed", badges: ["Current" as const], want: ["deploy"] },
  { selected: "current and deployed", badges: ["Current" as const, "Deployed" as const], want: undefined },
  { selected: "deployed", badges: ["Deployed" as const], want: undefined },
  { selected: "an older one", badges: [], want: undefined },
])("actionShown: $selected selected", ({ badges, want }) => {
  const actions = ["deploy", "restart", "stop", "teardown"] as const;
  expect(actions.filter((action) => actionShown(action, badges))).toEqual(want ?? actions);
});
