import { createStack, type SavedStack, updateStack } from "./api";
import { validateStackName } from "./validation";

export const NEW_STACK_YAML = `services:
  nginx:
    image: nginx:latest
    restart: unless-stopped
    ports:
      - "\${NGINX_HOST_PORT:-8080}:80"
    volumes:
      - nginx_data:/usr/share/nginx/html
    env_file:
      - .env

volumes:
  nginx_data:
`;

// The stack as it was last loaded or saved, which the editor is compared against.
export type Draft = {
  name: string | null; // null until a new stack is first saved
  composeFileText: string;
  envFileText: string; // not edited here, only sent back as it is
  contentHash: string; // empty for a new stack
};

export function hasUnsavedChanges(draft: Draft, name: string, composeFileText: string): boolean {
  if (composeFileText !== draft.composeFileText) return true;
  return draft.name === null && name !== "";
}

// Creates or updates the stack, with name only used for a new one. The returned draft holds the text
// that was sent, so that anything typed while saving still counts as unsaved.
export async function saveDraft(
  draft: Draft,
  name: string,
  composeFileText: string,
): Promise<{ draft: Draft; saved: SavedStack } | undefined> {
  const change = { compose_file_text: composeFileText, env_file_text: draft.envFileText };
  let saved: SavedStack | undefined;
  if (draft.name === null) {
    const check = validateStackName(name);
    if (!check.valid) throw new Error(check.error);
    saved = await createStack({ name, ...change });
  } else {
    saved = await updateStack(draft.name, { ...change, content_hash: draft.contentHash });
  }
  if (!saved) return;

  return {
    saved,
    draft: { ...draft, name: draft.name ?? name, composeFileText, contentHash: saved.content_hash },
  };
}
