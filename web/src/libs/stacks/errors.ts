export type SaveProblem = {
  text: string;
  line?: number; // 1 for the first, of compose.yaml unless env is set
  env?: "stack" | "global"; // the env that the line is in
};

export function describeSaveError(message: string): SaveProblem {
  const [first, ...rest] = message.trim().split("\n");
  // compose's own output follows the first line. It reads the YAML from stdin, which it calls -
  const output = rest
    .join("\n")
    .trim()
    .replace(/^(failed to parse|validating) -: */gm, "");
  const text =
    output ||
    first.replace(
      /^failed to ((create|update|validate) stack|restore stack version|write global env): (failed to [^:]+: invalid compose file: )?/,
      "",
    );
  const env = /\bparse the (stack|global) env at line (\d+)/.exec(text);
  if (env) return { text, line: Number(env[2]), env: env[1] as "stack" | "global" };
  // only YAML errors are sure to count the lines of compose.yaml, as others can count the env's
  const line = /\byaml: .*\bline (\d+)[:,]/.exec(text)?.[1];
  return line ? { text, line: Number(line) } : { text };
}

// What to warn about a saved stack. null from the server means that it couldn't check.
export function missingVariablesWarning(missing: string[] | null): string | undefined {
  if (missing === null) return "Variables can't be checked, as the YAML or env no longer parses.";
  if (missing.length === 0) return;
  const pronoun = missing.length === 1 ? "it" : "them";
  return `No value for ${missing.join(", ")}. Set ${pronoun} in .env or Global Environment before you deploy.`;
}
