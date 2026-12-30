import { describe, expect, it } from "vitest";
import { describeSaveError, missingVariablesWarning } from "./errors";

// the messages are as the server and docker compose 5.7 word them
const refused = 'failed to validate stack: failed to validate stack("web"): docker compose refused the file\n';

describe("describeSaveError", () => {
  it.each([
    {
      title: "a rollback that the server refused",
      message: "failed to restore stack version: stack version not found",
      want: { text: "stack version not found" },
    },
    {
      title: "YAML the server can't decode",
      message:
        "failed to validate stack: failed to decode YAML: invalid compose file: yaml: line 4: did not find expected key",
      want: { text: "yaml: line 4: did not find expected key", line: 4 },
    },
    {
      title: "a repeated key, at its second line",
      message: `${refused}failed to parse -: yaml: construct errors: line 1: line 4: mapping key "image" already defined at line 3\n`,
      want: { text: 'yaml: construct errors: line 1: line 4: mapping key "image" already defined at line 3', line: 4 },
    },
    {
      title: "a schema error",
      message: `${refused}validating -: services.web.ports must be a array\n`,
      want: { text: "services.web.ports must be a array" },
    },
    {
      title: "a ~ path, without the server's steps",
      message:
        'failed to validate stack: failed to validate stack("web"): invalid compose file: paths starting with ~ are not supported, use a full path',
      want: { text: "paths starting with ~ are not supported, use a full path" },
    },
    {
      title: "an env line, which isn't a YAML line",
      message: "failed to validate stack: failed to parse the stack env at line 2: invalid env",
      want: { text: "failed to parse the stack env at line 2: invalid env", line: 2, env: "stack" },
    },
    {
      title: "a global env line, on writing it",
      message: "failed to write global env: failed to parse the global env at line 3: invalid env",
      want: { text: "failed to parse the global env at line 3: invalid env", line: 3, env: "global" },
    },
    {
      title: "any other message",
      message: 'stack "web" already exists in nawa: edit it, or choose another name',
      want: { text: 'stack "web" already exists in nawa: edit it, or choose another name' },
    },
  ])("$title", ({ message, want }) => {
    expect(describeSaveError(message)).toEqual(want);
  });
});

describe("missingVariablesWarning", () => {
  it("says nothing when all have a value", () => {
    expect(missingVariablesWarning([])).toBeUndefined();
  });

  it.each([
    { missing: ["PORT"], start: "No value for PORT. Set it in " },
    { missing: ["PORT", "TZ"], start: "No value for PORT, TZ. Set them in " },
  ])("names $missing", ({ missing, start }) => {
    expect(missingVariablesWarning(missing)?.startsWith(start)).toBe(true);
  });

  it("says when they can't be checked", () => {
    expect(missingVariablesWarning(null)).toMatch(/can't be checked/);
  });
});
