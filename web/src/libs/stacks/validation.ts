// what the server accepts, as validName does in stacks/stacks.go
const STACK_NAME = /^[a-z0-9][a-z0-9_-]{0,63}$/;

export type Validation = { valid: true } | { valid: false; error: string };

export function validateStackName(name: string): Validation {
  if (STACK_NAME.test(name)) return { valid: true };
  return {
    valid: false,
    error: "stack name must be 1 to 64 lowercase letters, digits, - or _, starting with a letter or digit",
  };
}
