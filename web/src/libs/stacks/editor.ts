import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import {
  bracketMatching,
  foldGutter,
  foldKeymap,
  indentOnInput,
  indentUnit,
  syntaxHighlighting,
} from "@codemirror/language";
import { highlightSelectionMatches, searchKeymap } from "@codemirror/search";
import { EditorState, type Extension, StateEffect, StateField } from "@codemirror/state";
import { oneDarkHighlightStyle } from "@codemirror/theme-one-dark";
import {
  Decoration,
  drawSelection,
  EditorView,
  highlightActiveLine,
  highlightActiveLineGutter,
  keymap,
  lineNumbers,
} from "@codemirror/view";

// CodeMirror builds its own elements, so it is styled here rather than in the page's scoped styles.
const theme = EditorView.theme(
  {
    "&": {
      height: "100%",
      backgroundColor: "var(--color-bg-deep)",
      color: "var(--color-text-muted)",
      fontSize: "16px",
    },
    "&.cm-focused": { outline: "none" },
    ".cm-scroller": { fontFamily: "var(--font-mono)", lineHeight: "1.7" },
    ".cm-content": { padding: "var(--space-3) 0", caretColor: "var(--color-action-hover)" },
    ".cm-cursor": { borderLeftColor: "var(--color-action-hover)", borderLeftWidth: "2px" },
    ".cm-gutters": { backgroundColor: "var(--color-bg-deep)", color: "var(--color-text-helper)", border: "none" },
    ".cm-activeLine": { backgroundColor: "rgba(255, 255, 255, 0.04)" },
    ".cm-activeLineGutter": { backgroundColor: "rgba(255, 255, 255, 0.04)", color: "var(--color-text)" },
    "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground": {
      backgroundColor: "rgba(16, 96, 255, 0.35)",
    },
    ".cm-placeholder": { color: "var(--color-text-helper)" },
    ".cm-errorLine": { backgroundColor: "rgba(229, 115, 115, 0.18)", boxShadow: "inset 2px 0 0 #e57373" },
    ".cm-panels": { backgroundColor: "var(--color-surface)", color: "var(--color-text-muted)" },
    ".cm-textfield, .cm-button": {
      background: "var(--color-bg)",
      color: "var(--color-text)",
      border: "1px solid var(--color-border-input)",
    },
  },
  { dark: true },
);

const setErrorLine = StateEffect.define<number | null>();

// the marked line, which the next edit clears
const errorLine = StateField.define({
  create: () => Decoration.none,
  update(marks, tr) {
    if (tr.docChanged) return Decoration.none;
    for (const effect of tr.effects) {
      if (!effect.is(setErrorLine)) continue;
      if (effect.value === null) return Decoration.none;
      return Decoration.set(Decoration.line({ class: "cm-errorLine" }).range(effect.value));
    }
    return marks;
  },
  provide: (field) => EditorView.decorations.from(field),
});

export type Editor = {
  getText(): string;
  load(text: string): void; // replaces the text and forgets the undo history
  markLine(line?: number): void; // 1 for the first, or nothing to clear the mark
  focus(): void;
};

// kind holds what only this file needs, such as its language
export function createEditor(parent: HTMLElement, label: string, onChange: () => void, kind: Extension): Editor {
  const extensions = [
    lineNumbers(),
    foldGutter(),
    history(),
    drawSelection(),
    indentOnInput(),
    bracketMatching(),
    highlightActiveLine(),
    highlightActiveLineGutter(),
    highlightSelectionMatches(),
    indentUnit.of("  "),
    EditorState.tabSize.of(2),
    kind,
    syntaxHighlighting(oneDarkHighlightStyle),
    theme,
    errorLine,
    // Esc then Tab still moves the focus out of the editor
    keymap.of([...defaultKeymap, ...historyKeymap, ...foldKeymap, ...searchKeymap, indentWithTab]),
    EditorView.contentAttributes.of({ "aria-label": label }),
    EditorView.updateListener.of((update) => {
      if (update.docChanged) onChange();
    }),
  ];
  const view = new EditorView({ parent, state: EditorState.create({ extensions }) });

  return {
    getText: () => view.state.doc.toString(),
    load: (text) => view.setState(EditorState.create({ doc: text, extensions })),
    markLine(line) {
      if (line === undefined || line < 1) {
        view.dispatch({ effects: setErrorLine.of(null) });
        return;
      }
      const { from } = view.state.doc.line(Math.min(line, view.state.doc.lines));
      view.dispatch({
        selection: { anchor: from },
        effects: [setErrorLine.of(from), EditorView.scrollIntoView(from, { y: "center" })],
      });
    },
    focus: () => view.focus(),
  };
}
