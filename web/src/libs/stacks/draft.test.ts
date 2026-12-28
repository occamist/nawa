import { beforeEach, describe, expect, it, vi } from "vitest";
import { createStack, updateStack } from "./api";
import { type Draft, hasUnsavedChanges, saveDraft } from "./draft";

vi.mock("./api", () => ({ createStack: vi.fn(), updateStack: vi.fn() }));

const fresh: Draft = { name: null, composeFileText: "a", envFileText: "", contentHash: "" };
const loaded: Draft = { name: "web", composeFileText: "a", envFileText: "PORT=1", contentHash: "h1" };
const saved = { version: "v2", content_hash: "h2", missing_variables: [] };

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(createStack).mockResolvedValue(saved);
  vi.mocked(updateStack).mockResolvedValue(saved);
});

describe("hasUnsavedChanges", () => {
  it.each([
    { title: "untouched stack", draft: loaded, name: "", text: "a", want: false },
    { title: "edited stack", draft: loaded, name: "", text: "b", want: true },
    { title: "untouched new stack", draft: fresh, name: "", text: "a", want: false },
    { title: "named new stack", draft: fresh, name: "db", text: "a", want: true },
    { title: "edited new stack", draft: fresh, name: "", text: "b", want: true },
  ])("$title: $want", ({ draft, name, text, want }) => {
    expect(hasUnsavedChanges(draft, name, text)).toBe(want);
  });
});

describe("saveDraft", () => {
  it("creates a new stack", async () => {
    const result = await saveDraft(fresh, "db", "b");

    expect(createStack).toHaveBeenCalledWith({ name: "db", compose_file_text: "b", env_file_text: "" });
    expect(updateStack).not.toHaveBeenCalled();
    expect(result).toEqual({ saved, draft: { name: "db", composeFileText: "b", envFileText: "", contentHash: "h2" } });
  });

  it("updates with the loaded hash and env", async () => {
    const result = await saveDraft(loaded, "", "b");

    expect(updateStack).toHaveBeenCalledWith("web", {
      compose_file_text: "b",
      env_file_text: "PORT=1",
      content_hash: "h1",
    });
    expect(result?.draft).toEqual({ ...loaded, composeFileText: "b", contentHash: "h2" });
  });

  it("refuses a bad name before sending it", async () => {
    await expect(saveDraft(fresh, "Bad Name", "b")).rejects.toThrow(/lowercase/);
    expect(createStack).not.toHaveBeenCalled();
  });

  it("returns nothing once the session has ended", async () => {
    vi.mocked(updateStack).mockResolvedValue(undefined);
    await expect(saveDraft(loaded, "", "b")).resolves.toBeUndefined();
  });
});
