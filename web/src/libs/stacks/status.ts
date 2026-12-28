import type { ActionName } from "./actions";
import type { StackState, StackStatus } from "./api";

export type Badge = { label: string; tone: "good" | "warn" | "off" }; // tone picks the colour

// what to call a stack's containers. There is none for a stack without any, or one Docker didn't tell of
export function stateBadge(state: StackState): Badge | undefined {
  if (state === "running") return { label: "Running", tone: "good" };
  if (state === "partial") return { label: "Partly running", tone: "warn" };
  if (state === "stopped") return { label: "Stopped", tone: "off" };
}

// the state of a stack that was asked for
export function statusBadge(status: StackStatus): Badge {
  return stateBadge(status.state) ?? { label: "Not deployed", tone: "off" };
}

// Whether to say that a deploy would change something. Without containers there is nothing for the
// changes to differ from, and null means that the server couldn't compare them.
export function hasUndeployedChanges(status: StackStatus): boolean {
  return stateBadge(status.state) !== undefined && status.undeployed === true;
}

// Whether an action has anything to act on. Without a status, the server is left to decide.
export function canRun(action: ActionName, state: StackState | undefined): boolean {
  if (action === "deploy" || !state) return true;
  if (action === "stop") return state === "running" || state === "partial";
  return state !== "none";
}
