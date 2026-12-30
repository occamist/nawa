import { toast } from "@libs/toast";
import { listStackVersions, readStackVersion, type StackVersion, type StackVersionSummary } from "./api";
import { createDiff } from "./editor";
import { countChangedLines, type HistoryEntry, historyEntries, revision, sameYAML } from "./history";

export type HistoryView = {
  // reads the versions again, then selects the current one, or else the one before it
  load(name: string, currentYAML: string, selectCurrent?: boolean): Promise<void>;
  selectedBadges(): HistoryEntry["badges"]; // none while nothing is selected
  markDeployed(version: string): void; // "" if there is none
  // the selected version, if a rollback to it would change the YAML
  restorable(): StackVersion | undefined;
};

// Runs the elements of StackHistory.astro. onSelect is called when the selection changes, and again
// once the selected version is read.
export function createHistoryView(root: HTMLElement, onSelect: () => void): HistoryView {
  function find<T extends HTMLElement>(selector: string): T {
    const el = root.querySelector<T>(selector);
    if (!el) throw new Error(`StackHistory: ${selector} not found`);
    return el;
  }

  const list = find<HTMLUListElement>(".history__list");
  const summary = find(".history__summary");
  const diffEl = find(".history__diff");
  const diff = createDiff(diffEl, "Changes");
  // entries are created here, so they need Astro's scope attribute for the component's styles
  const scopeAttr = root.getAttributeNames().find((name) => name.startsWith("data-astro-cid-"));
  if (!scopeAttr) throw new Error("No Astro scope attribute on the history");

  let stack = "";
  let current = ""; // the saved YAML, which versions are compared with
  let versions: StackVersionSummary[] = [];
  let deployed = "";
  let selected = "";
  let shown: StackVersion | undefined; // the selected one, once it is read
  let loading = false; // while the list is read again
  let latest = 0; // counts the reads, so that a slow one doesn't replace a newer one

  function element(tag: string, className: string, text = ""): HTMLElement {
    const el = document.createElement(tag);
    el.className = className;
    el.textContent = text;
    el.setAttribute(scopeAttr as string, "");
    return el;
  }

  function renderList(): void {
    const items = historyEntries(versions, deployed).map((entry) => {
      const item = element("li", "history__item");
      const choose = element("button", "history__entry") as HTMLButtonElement;
      choose.type = "button";
      choose.disabled = loading;
      choose.setAttribute("aria-pressed", String(entry.version === selected));
      choose.addEventListener("click", () => select(entry.version));

      const top = element("span", "history__top");
      top.append(element("span", "history__revision", entry.label));
      for (const badge of entry.badges) {
        top.append(element("span", `history__badge history__badge--${badge.toLowerCase()}`, badge));
      }
      choose.append(top, element("span", "history__date", entry.savedAt));
      if (entry.note) choose.append(element("span", "history__note", entry.note));
      item.append(choose);
      return item;
    });
    list.replaceChildren(...items);
  }

  function renderVersion(): void {
    diffEl.hidden = !shown;
    if (!shown) return;
    if (sameYAML(shown.compose_file_text, current)) {
      summary.textContent = "Same as the current YAML.";
      summary.title = "";
      return;
    }
    // from what the stack has now to what it would get, and what that changes
    const { added, removed } = countChangedLines(current, shown.compose_file_text);
    const from = revision(versions[0].version);
    const to = revision(shown.version);
    summary.title = `A rollback from ${from} to ${to} adds the green lines and removes the red lines.`;
    summary.replaceChildren(
      element("span", "history__chip", from),
      element("span", "history__arrow", "→"),
      element("span", "history__chip history__chip--target", to),
      element("span", "history__count history__count--added", `+${added}`),
      element("span", "history__count history__count--removed", `−${removed}`),
    );
  }

  async function select(version: string): Promise<void> {
    const read = ++latest;
    selected = version;
    shown = undefined;
    summary.textContent = "Loading…";
    summary.title = "";
    renderList();
    renderVersion();
    onSelect();
    try {
      const result = await readStackVersion(stack, version);
      if (!result || read !== latest) return;
      shown = result;
      diff.show(result.compose_file_text, current);
      renderVersion();
      onSelect();
    } catch (err) {
      if (read !== latest) return;
      summary.textContent = "Failed to load this revision.";
      toast.error((err as Error).message);
    }
  }

  return {
    async load(name, currentYAML, selectCurrent = false) {
      const read = ++latest;
      stack = name;
      current = currentYAML;
      shown = undefined;
      selected = "";
      // the old entries stay on screen, but a click on one would drop the list that is being read
      loading = true;
      for (const entry of list.querySelectorAll("button")) entry.disabled = true;
      summary.textContent = "Loading…";
      renderVersion();
      onSelect();
      try {
        const result = await listStackVersions(name);
        if (!result || read !== latest) return;
        versions = result;
        loading = false;
        // the one before the current is what there is to go back to
        await select((selectCurrent ? versions[0] : (versions[1] ?? versions[0])).version);
      } catch (err) {
        if (read !== latest) return;
        loading = false;
        versions = [];
        list.replaceChildren();
        summary.textContent = "Failed to load the revisions.";
        toast.error((err as Error).message);
      }
    },
    selectedBadges() {
      return historyEntries(versions, deployed).find((entry) => entry.version === selected)?.badges ?? [];
    },
    markDeployed(version) {
      deployed = version;
      renderList();
    },
    restorable() {
      return shown && !sameYAML(shown.compose_file_text, current) ? shown : undefined;
    },
  };
}
