import { send, stackURL } from "./api";

export type ActionName = "deploy" | "stop" | "restart" | "teardown";

export type StreamEvent = { event: string; data: string }; // event is "message" unless the server names it

// Splits off the whole events of a stream, and returns the start of the next one as rest.
export function parseEvents(buffer: string): { events: StreamEvent[]; rest: string } {
  const blocks = buffer.split("\n\n");
  const rest = blocks.pop() ?? "";
  const events: StreamEvent[] = [];
  for (const block of blocks) {
    let event = "message";
    let data: string | undefined;
    for (const line of block.split("\n")) {
      if (line.startsWith("event:")) event = line.slice(6).trim();
      else if (line.startsWith("data:")) data = line.slice(5).replace(/^ /, "");
    }
    // a block without data only keeps the connection open
    if (data !== undefined) events.push({ event, data });
  }
  return { events, rest };
}

export const CONNECTION_LOST = "The connection was lost. The command may still be running.";

// Runs a compose command of a stack, and passes on each line that it prints. It resolves to why the
// command failed, "" if it didn't, or undefined once the session has ended. A command that the server
// refuses is thrown.
export async function runStackAction(
  name: string,
  action: ActionName,
  onLine: (line: string) => void,
): Promise<string | undefined> {
  const res = await send(`${stackURL(name)}/${action}`, { method: "POST" });
  if (!res) return;

  const reader = res.body?.getReader();
  if (!reader) return CONNECTION_LOST;
  const decoder = new TextDecoder();
  let buffer = "";
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      const parsed = parseEvents(buffer + decoder.decode(value, { stream: true }));
      buffer = parsed.rest;
      for (const { event, data } of parsed.events) {
        if (event === "done") return "";
        if (event === "failed") return data;
        onLine(data);
      }
    }
  } catch {
    // the connection broke, which is told below
  }
  return CONNECTION_LOST;
}
