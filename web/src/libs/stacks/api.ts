import { RouteV1 } from "@libs/route";
import { sessionFetch } from "@stores/auth";

// "none" without containers, and "" in a list if Docker couldn't be asked
export type StackState = "none" | "running" | "partial" | "stopped" | "";

export type StackSummary = {
  name: string;
  version: string; // changes when the YAML does, not the env
  state: StackState;
};

export type StackContainer = {
  id: string;
  name: string; // e.g. web-nginx-1
  service: string; // in the YAML
  state: string; // as Docker names it, e.g. running or exited
};

export type StackStatus = {
  state: StackState;
  containers: StackContainer[]; // ordered by service
  deployed_version: string; // "" if never deployed
  deployed_at: string | null;
  undeployed: boolean | null; // a deploy would change something, null if that can't be told
};

export type SyncResult = {
  added: string[]; // folders that became stacks
  failed: { name: string; error: string }[]; // the stacks whose folder couldn't be taken in
};

export type SavedStack = {
  version: string;
  content_hash: string; // send it back to update the stack
  missing_variables: string[];
};

export type Stack = {
  version: string;
  content_hash: string;
  compose_file_text: string;
  env_file_text: string;
  missing_variables: string[] | null; // null if the YAML or env no longer parses
};

export type StackVersionSummary = {
  version: string;
  created_at: string;
  restored_from: string; // the version that it brought back, "" if it isn't a rollback
};

export type StackVersion = StackVersionSummary & {
  compose_file_text: string;
  missing_variables: string[] | null; // with the env of today, null if that can't be checked
};

export type NewStack = {
  name: string;
  compose_file_text: string;
  env_file_text: string;
};

export type StackChange = {
  compose_file_text: string;
  env_file_text: string;
  content_hash: string; // of the stack that was loaded
};

// the env that all stacks share
export type GlobalEnv = {
  env_file_text: string;
  content_hash: string; // send it back to write over it
};

export class RequestError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

// Every call resolves to undefined, or false, once the session has ended, as sessionFetch is then
// redirecting. A response that isn't ok is thrown with the server's message, or else its status.
export async function send(url: string, init?: RequestInit): Promise<Response | undefined> {
  const res = await sessionFetch(url, init);
  if (res && !res.ok) {
    throw new RequestError((await res.text()).trim() || `request failed with status ${res.status}`, res.status);
  }
  return res;
}

function withJSON(method: "POST" | "PUT", body: unknown): RequestInit {
  return { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) };
}

export const stackURL = (name: string) => `${RouteV1.Stacks}/${encodeURIComponent(name)}`;

// Takes in what was done by hand in the stacks folder, so it goes before a list
export async function syncStacks(): Promise<SyncResult | undefined> {
  const res = await send(`${RouteV1.Stacks}/sync`, { method: "POST" });
  return res?.json();
}

export async function listStacks(): Promise<StackSummary[] | undefined> {
  const res = await send(RouteV1.Stacks);
  return res?.json();
}

export async function readStack(name: string): Promise<Stack | undefined> {
  const res = await send(stackURL(name));
  return res?.json();
}

export async function readStackStatus(name: string): Promise<StackStatus | undefined> {
  const res = await send(`${stackURL(name)}/status`);
  return res?.json();
}

export async function createStack(stack: NewStack): Promise<SavedStack | undefined> {
  const res = await send(RouteV1.Stacks, withJSON("POST", stack));
  return res?.json();
}

export async function updateStack(name: string, change: StackChange): Promise<SavedStack | undefined> {
  const res = await send(stackURL(name), withJSON("PUT", change));
  return res?.json();
}

export async function deleteStack(name: string): Promise<boolean> {
  return (await send(stackURL(name), { method: "DELETE" })) !== undefined;
}

// newest first, so that the first one is what the stack has now
export async function listStackVersions(name: string): Promise<StackVersionSummary[] | undefined> {
  const res = await send(`${stackURL(name)}/versions`);
  return res?.json();
}

export async function readStackVersion(name: string, version: string): Promise<StackVersion | undefined> {
  const res = await send(`${stackURL(name)}/versions/${encodeURIComponent(version)}`);
  return res?.json();
}

// brings back the YAML only, as a new version. contentHash is of the stack that was loaded
export async function restoreStackVersion(
  name: string,
  version: string,
  contentHash: string,
): Promise<SavedStack | undefined> {
  const url = `${stackURL(name)}/versions/${encodeURIComponent(version)}/restore`;
  const res = await send(url, withJSON("POST", { content_hash: contentHash }));
  return res?.json();
}

export async function readGlobalEnv(): Promise<GlobalEnv | undefined> {
  const res = await send(RouteV1.GlobalEnv);
  return res?.json();
}

export async function writeGlobalEnv(env: GlobalEnv): Promise<GlobalEnv | undefined> {
  const res = await send(RouteV1.GlobalEnv, withJSON("PUT", env));
  return res?.json();
}
