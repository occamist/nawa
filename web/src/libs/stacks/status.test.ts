import { describe, expect, it } from "vitest";
import type { StackState, StackStatus } from "./api";
import { canRun, hasUndeployedChanges, stateBadge, statusBadge } from "./status";

const status = (state: StackState, undeployed: boolean | null): StackStatus => ({
  state,
  undeployed,
  containers: [],
  deployed_version: "",
  deployed_at: null,
});

describe("status", () => {
  it.each([
    { state: "running", undeployed: false, label: "Running", changes: false },
    { state: "running", undeployed: true, label: "Running", changes: true },
    { state: "partial", undeployed: null, label: "Partly running", changes: false },
    { state: "stopped", undeployed: true, label: "Stopped", changes: true },
    { state: "none", undeployed: true, label: "Not deployed", changes: false },
  ] as const)("$state, undeployed $undeployed", ({ state, undeployed, label, changes }) => {
    expect(statusBadge(status(state, undeployed)).label).toBe(label);
    expect(hasUndeployedChanges(status(state, undeployed))).toBe(changes);
  });

  it("has no badge for the list when there are no containers or no answer", () => {
    expect(stateBadge("none")).toBeUndefined();
    expect(stateBadge("")).toBeUndefined();
  });
});

describe("canRun", () => {
  it.each([
    { state: "none", want: ["deploy"] },
    { state: "running", want: ["deploy", "stop", "restart", "teardown"] },
    { state: "partial", want: ["deploy", "stop", "restart", "teardown"] },
    { state: "stopped", want: ["deploy", "restart", "teardown"] },
    { state: undefined, want: ["deploy", "stop", "restart", "teardown"] },
  ] as const)("$state", ({ state, want }) => {
    const actions = ["deploy", "stop", "restart", "teardown"] as const;
    expect(actions.filter((action) => canRun(action, state))).toEqual(want);
  });
});
