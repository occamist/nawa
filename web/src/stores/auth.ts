import { RouteV1 } from "@libs/route";
import { persistentAtom } from "@nanostores/persistent";

// This only decides which page to show. It is not a security check.
// The server checks the login cookie on every protected request.
export const isAuthenticated = persistentAtom<boolean>("nawa_auth", false, {
  encode: JSON.stringify,
  decode: JSON.parse,
});

export async function login(username: string, password: string): Promise<void> {
  const res = await fetch(`${RouteV1.Auth}/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    credentials: "include",
    body: JSON.stringify({ username, password }),
  });
  if (!res.ok) {
    const text = await res.text();
    throw new Error(text.trim() || "Login failed");
  }
  isAuthenticated.set(true);
}

export async function logout(): Promise<void> {
  const res = await fetch(`${RouteV1.Auth}/logout`, {
    method: "POST",
    credentials: "include",
  });
  if (!res.ok) {
    throw new Error(`Logout failed with status ${res.status}`);
  }
  isAuthenticated.set(false);
}

// fetch wrapper for authenticated pages, sends the payload with the credentials if response is 401, it redirects to login.
export async function sessionFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response | undefined> {
  const res = await fetch(input, { ...init, credentials: "include" });
  if (res.status === 401) {
    isAuthenticated.set(false);
    window.location.href = "/";
    return;
  }
  return res;
}
