export type SaveProblem = {
  text: string;
  line?: number; // of compose.yaml, 1 for the first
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
    first.replace(/^failed to (create|update|validate) stack: (failed to [^:]+: invalid compose file: )?/, "");
  // only YAML errors are sure to count the lines of compose.yaml, as others can count the env's
  const line = /\byaml: .*\bline (\d+)[:,]/.exec(text)?.[1];
  return line ? { text, line: Number(line) } : { text };
}
