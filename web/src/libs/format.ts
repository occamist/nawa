// Binary units (1024-based), matching `free -h` and `df -h`.
// Up to two decimals, with trailing zeros dropped (222.40 -> 222.4).
const trim = (n: number) => String(Number(n.toFixed(2)));

export function formatBytes(bytes: number) {
  if (bytes >= 1024 ** 3) return `${trim(bytes / 1024 ** 3)} GiB`;
  if (bytes >= 1024 ** 2) return `${trim(bytes / 1024 ** 2)} MiB`;
  if (bytes >= 1024) return `${trim(bytes / 1024)} KiB`;
  return `${Math.round(bytes)} B`;
}

export function escHTML(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}
