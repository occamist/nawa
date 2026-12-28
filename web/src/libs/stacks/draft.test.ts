import { beforeEach, describe, expect, it, vi } from "vitest";
import { createStack, updateStack } from "./api";
import { type Draft, hasUnsavedChanges, saveDraft } from "./draft";

vi.mock("./api", () => ({ createStack: vi.fn(), updateStack: vi.fn() }));

const fresh: Draft = { name: null, composeFileText: "a", envFileText: "", contentHash: "" };
const loaded: Draft = { name: "web", composeFileText: "a", envFileText: "PORT=1", contentHash: "h1" };
const saved = { version: "v2", content_hash: "h2", missing_variables: [] };
// the editors, with only compose.yaml changed
const edited = (draft: Draft) => ({ composeFileText: "b", envFileText: draft.envFileText });

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(createStack).mockResolvedValue(saved);
  vi.mocked(updateStack).mockResolvedValue(saved);
});

describe("hasUnsavedChanges", () => {
  it.each([
    { title: "untouched stack", draft: loaded, name: "", text: "a", env: "PORT=1", want: false },
    { title: "edited YAML", draft: loaded, name: "", text: "b", env: "PORT=1", want: true },
    { title: "edited env", draft: loaded, name: "", text: "a", env: "PORT=2", want: true },
    { title: "untouched new stack", draft: fresh, name: "", text: "a", env: "", want: false },
    { title: "named new stack", draft: fresh, name: "db", text: "a", env: "", want: true },
    { title: "edited new stack", draft: fresh, name: "", text: "b", env: "", want: true },
    { title: "new stack with an env", draft: fresh, name: "", text: "a", env: "A=1", want: true },
  ])("$title: $want", ({ draft, name, text, env, want }) => {
    expect(hasUnsavedChanges(draft, name, { composeFileText: text, envFileText: env })).toBe(want);
  });
});

describe("saveDraft", () => {
  it("creates a new stack", async () => {
    const result = await saveDraft(fresh, "db", { composeFileText: "b", envFileText: "A=1" });

    expect(createStack).toHaveBeenCalledWith({ name: "db", compose_file_text: "b", env_file_text: "A=1" });
    expect(updateStack).not.toHaveBeenCalled();
    expect(result).toEqual({
      saved,
      draft: { name: "db", composeFileText: "b", envFileText: "A=1", contentHash: "h2" },
    });
  });

  it("updates with the loaded hash", async () => {
    const result = await saveDraft(loaded, "", { composeFileText: "b", envFileText: "PORT=2" });

    expect(updateStack).toHaveBeenCalledWith("web", {
      compose_file_text: "b",
      env_file_text: "PORT=2",
      content_hash: "h1",
    });
    expect(result?.draft).toEqual({ ...loaded, composeFileText: "b", envFileText: "PORT=2", contentHash: "h2" });
  });

  it("refuses a bad name before sending it", async () => {
    await expect(saveDraft(fresh, "Bad Name", edited(fresh))).rejects.toThrow(/lowercase/);
    expect(createStack).not.toHaveBeenCalled();
  });

  it("returns nothing once the session has ended", async () => {
    vi.mocked(updateStack).mockResolvedValue(undefined);
    await expect(saveDraft(loaded, "", edited(loaded))).resolves.toBeUndefined();
  });
});
