import { sessionFetch } from "@stores/auth";
import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  createStack,
  deleteStack,
  listStacks,
  listStackVersions,
  readGlobalEnv,
  readStack,
  readStackStatus,
  readStackVersion,
  restoreStackVersion,
  syncStacks,
  updateStack,
  writeGlobalEnv,
} from "./api";

vi.mock("@libs/route", () => ({ RouteV1: { Stacks: "/api/v1/stacks", GlobalEnv: "/api/v1/envs/global" } }));
vi.mock("@stores/auth", () => ({ sessionFetch: vi.fn() }));

const fetchMock = vi.mocked(sessionFetch);
const respond = (body: unknown, status = 200) =>
  fetchMock.mockResolvedValue(new Response(body === null ? null : JSON.stringify(body), { status }));

const change = { compose_file_text: "services: {}", env_file_text: "A=1", content_hash: "abc" };
const stack = { name: "web", compose_file_text: "services: {}", env_file_text: "" };
const globalEnv = { env_file_text: "TZ=UTC", content_hash: "abc" };

beforeEach(() => fetchMock.mockReset());

describe("requests", () => {
  it.each([
    { name: "sync", call: () => syncStacks(), url: "/api/v1/stacks/sync", method: "POST", body: undefined },
    { name: "list", call: () => listStacks(), url: "/api/v1/stacks", method: undefined, body: undefined },
    { name: "read", call: () => readStack("web"), url: "/api/v1/stacks/web", method: undefined, body: undefined },
    { name: "status", call: () => readStackStatus("web"), url: "/api/v1/stacks/web/status", method: undefined },
    { name: "versions", call: () => listStackVersions("web"), url: "/api/v1/stacks/web/versions" },
    { name: "version", call: () => readStackVersion("web", "9f86"), url: "/api/v1/stacks/web/versions/9f86" },
    {
      name: "restore",
      call: () => restoreStackVersion("web", "9f86", "abc"),
      url: "/api/v1/stacks/web/versions/9f86/restore",
      method: "POST",
      body: { content_hash: "abc" },
    },
    { name: "create", call: () => createStack(stack), url: "/api/v1/stacks", method: "POST", body: stack },
    { name: "update", call: () => updateStack("web", change), url: "/api/v1/stacks/web", method: "PUT", body: change },
    { name: "read global env", call: () => readGlobalEnv(), url: "/api/v1/envs/global", method: undefined },
    {
      name: "write global env",
      call: () => writeGlobalEnv(globalEnv),
      url: "/api/v1/envs/global",
      method: "PUT",
      body: globalEnv,
    },
  ])("$name", async ({ call, url, method, body }) => {
    respond({ version: "v1" });
    await expect(call()).resolves.toEqual({ version: "v1" });

    const [gotURL, init] = fetchMock.mock.calls[0];
    expect(gotURL).toBe(url);
    expect(init?.method).toBe(method);
    expect(init?.body).toBe(body && JSON.stringify(body));
    expect(new Headers(init?.headers).get("Content-Type")).toBe(body ? "application/json" : null);
  });

  it("deletes", async () => {
    respond(null, 204);
    await expect(deleteStack("web")).resolves.toBe(true);
    expect(fetchMock).toHaveBeenCalledWith("/api/v1/stacks/web", { method: "DELETE" });
  });

  it("keeps a name from changing the path", async () => {
    respond({});
    await readStack("../envs/global");
    expect(fetchMock.mock.calls[0][0]).toBe("/api/v1/stacks/..%2Fenvs%2Fglobal");
  });
});

describe("failures", () => {
  it.each([
    { name: "list", call: () => listStacks() },
    { name: "delete", call: () => deleteStack("web") },
  ])("$name throws the server's message", async ({ call }) => {
    fetchMock.mockResolvedValue(new Response("stack not found\n", { status: 404 }));
    await expect(call()).rejects.toMatchObject({ message: "stack not found", status: 404 });
  });

  it("throws the status when there is no message", async () => {
    fetchMock.mockResolvedValue(new Response(null, { status: 502 }));
    await expect(listStacks()).rejects.toThrow(/^request failed with status 502$/);
  });

  it("resolves to nothing once signed out", async () => {
    fetchMock.mockResolvedValue(undefined);
    await expect(listStacks()).resolves.toBeUndefined();
    await expect(deleteStack("web")).resolves.toBe(false);
  });
});
