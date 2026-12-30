import { Chunk } from "@codemirror/merge";
import { Text } from "@codemirror/state";
import { formatDate } from "../format";
import type { ActionName } from "./actions";
import type { StackVersionSummary } from "./api";

// how a version of a stack is named, so that it isn't taken for a container ID
export const revision = (version: string) => `rev:${version.slice(0, 5)}`;

export type HistoryEntry = {
  version: string;
  label: string; // e.g. rev:9f86d
  savedAt: string;
  note: string; // "" unless it was made by a rollback
  badges: ("Current" | "Deployed")[];
};

// versions are newest first, as the server lists them. deployed is "" if the stack never was
export function historyEntries(versions: StackVersionSummary[], deployed: string): HistoryEntry[] {
  return versions.map((v, i) => {
    const badges: HistoryEntry["badges"] = [];
    if (i === 0) badges.push("Current");
    if (v.version === deployed) badges.push("Deployed");
    return {
      version: v.version,
      label: revision(v.version),
      savedAt: formatDate(Date.parse(v.created_at) / 1000),
      note: v.restored_from ? `Restored from ${revision(v.restored_from)}` : "",
      badges,
    };
  });
}

// whether two YAML texts differ in more than their line ends, which the editor changes to \n
export function sameYAML(a: string, b: string): boolean {
  const unified = (text: string) => text.replace(/\r\n?/g, "\n");
  return unified(a) === unified(b);
}

// how many lines a change from current to target adds and removes, as the diff marks them
export function countChangedLines(current: string, target: string): { added: number; removed: number } {
  const before = Text.of(current.split(/\r?\n/));
  const after = Text.of(target.split(/\r?\n/));
  let added = 0;
  let removed = 0;
  for (const chunk of Chunk.build(before, after)) {
    // a side that only gains or loses lines is empty on the other one
    if (chunk.fromA < chunk.toA) removed += before.lineAt(chunk.endA).number - before.lineAt(chunk.fromA).number + 1;
    if (chunk.fromB < chunk.toB) added += after.lineAt(chunk.endB).number - after.lineAt(chunk.fromB).number + 1;
  }
  return { added, removed };
}

// Why an action is off while a revision with these badges is selected, "" if it isn't
export function actionBlocked(action: ActionName, badges: HistoryEntry["badges"]): string {
  if (badges.includes("Current")) return "";
  // the others act on the containers, which are of the deployed one, but a deploy applies the current one
  if (action === "deploy") return "Select the Current revision to deploy";
  return badges.includes("Deployed") ? "" : "Select the Current or Deployed revision";
}

// A current revision that isn't deployed has nothing running of its own, so only Deploy is shown for it
export function actionShown(action: ActionName, badges: HistoryEntry["badges"]): boolean {
  return action === "deploy" || !badges.includes("Current") || badges.includes("Deployed");
}
