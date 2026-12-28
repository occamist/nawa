import { describe, expect, it } from "vitest";
import { validateStackName } from "./validation";

describe("validateStackName", () => {
  it.each(["a", "0", "web", "my-stack_2", "a".repeat(64)])("accepts %j", (name) => {
    expect(validateStackName(name)).toEqual({ valid: true });
  });

  it.each(["", "Web", "-web", "_web", ".", "..", "../web", "a/b", "a b", "web\n", "a".repeat(65)])(
    "refuses %j",
    (name) => {
      expect(validateStackName(name)).toEqual({ valid: false, error: expect.stringContaining("lowercase") });
    },
  );
});
