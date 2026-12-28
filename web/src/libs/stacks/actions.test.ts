import { sessionFetch } from "@stores/auth";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CONNECTION_LOST, parseEvents, runStackAction } from "./actions";

vi.mock("@libs/route", () => ({ RouteV1: { Stacks: "/api/v1/stacks" } }));
vi.mock("@stores/auth", () => ({ sessionFetch: vi.fn() }));

const fetchMock = vi.mocked(sessionFetch);

// a response that arrives in these chunks, and then ends, or breaks
function streamed(chunks: (string | Uint8Array)[], broken = false): Response {
  const encoder = new TextEncoder();
  let next = 0;
  return new Response(
    new ReadableStream({
      pull(controller) {
        const chunk = chunks[next++];
        if (chunk !== undefined) controller.enqueue(typeof chunk === "string" ? encoder.encode(chunk) : chunk);
        else if (broken) controller.error(new Error("network"));
        else controller.close();
      },
    }),
  );
}

async function run(response: Response | undefined) {
  fetchMock.mockResolvedValue(response);
  const lines: string[] = [];
  const failure = await runStackAction("web", "deploy", (line) => lines.push(line));
  return { lines, failure };
}

beforeEach(() => fetchMock.mockReset());

describe("parseEvents", () => {
  it("keeps the event that isn't complete yet", () => {
    expect(parseEvents("data: one\n\n: keepalive\n\ndata:  two\n\nevent: done\nda")).toEqual({
      events: [
        { event: "message", data: "one" },
        { event: "message", data: " two" },
      ],
      rest: "event: done\nda",
    });
  });
});

describe("runStackAction", () => {
  it("passes on the lines of a command that ends well", async () => {
    const got = await run(streamed(["data: pull", "ing\n", "\ndata: started\n\nevent: done\ndata:\n\n"]));
    expect(got).toEqual({ lines: ["pulling", "started"], failure: "" });
    expect(fetchMock).toHaveBeenCalledWith("/api/v1/stacks/web/deploy", { method: "POST" });
  });

  it("resolves to why a command failed", async () => {
    const got = await run(streamed(["data: no such image\n\nevent: failed\ndata: docker compose failed\n\n"]));
    expect(got).toEqual({ lines: ["no such image"], failure: "docker compose failed" });
  });

  it("joins a character that is split between chunks", async () => {
    const bytes = new TextEncoder().encode("data: ✔\n\nevent: done\ndata:\n\n");
    const got = await run(streamed([bytes.slice(0, 7), bytes.slice(7)]));
    expect(got.lines).toEqual(["✔"]);
  });

  it.each([
    { name: "ends early", broken: false },
    { name: "breaks", broken: true },
  ])("tells of a stream that $name", async ({ broken }) => {
    const got = await run(streamed(["data: pulling\n\n"], broken));
    expect(got.failure).toBe(CONNECTION_LOST);
  });

  it("throws a command that is refused", async () => {
    fetchMock.mockResolvedValue(new Response("failed to deploy stack: busy\n", { status: 423 }));
    await expect(runStackAction("web", "deploy", () => {})).rejects.toMatchObject({
      message: "failed to deploy stack: busy",
      status: 423,
    });
  });

  it("resolves to undefined once the session has ended", async () => {
    await expect(run(undefined)).resolves.toEqual({ lines: [], failure: undefined });
  });
});
