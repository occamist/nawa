import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { isAuthenticated, logout } from "./auth";

vi.mock("@libs/route", () => ({ RouteV1: { Auth: "/api/v1/auth" } }));

describe("logout", () => {
  beforeEach(() => isAuthenticated.set(true));
  afterEach(() => vi.unstubAllGlobals());

  it("signs out when the server accepts", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(null, { status: 200 })));
    await logout();
    expect(isAuthenticated.get()).toBe(false);
  });

  it("stays signed in when the server returns an error", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(null, { status: 502 })));
    await expect(logout()).rejects.toThrow("502");
    expect(isAuthenticated.get()).toBe(true);
  });

  it("stays signed in when the request fails", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("Failed to fetch")));
    await expect(logout()).rejects.toThrow("Failed to fetch");
    expect(isAuthenticated.get()).toBe(true);
  });
});
