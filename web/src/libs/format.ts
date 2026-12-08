// Binary units (1024-based), matching `free -h` and `df -h`.
// Up to two decimals, with trailing zeros dropped (222.40 -> 222.4).
const trim = (n: number) => String(Number(n.toFixed(2)));

export function formatBytes(bytes: number) {
  if (bytes >= 1024 ** 3) return `${trim(bytes / 1024 ** 3)} GiB`;
  if (bytes >= 1024 ** 2) return `${trim(bytes / 1024 ** 2)} MiB`;
  if (bytes >= 1024) return `${trim(bytes / 1024)} KiB`;
  return `${Math.round(bytes)} B`;
}

// Unix seconds like "Dec 8, 2026, 1:44 AM". The locale is fixed so the month and day can't be
// confused, while the timezone is still the user's own.
export function formatDate(seconds: number): string {
  return new Date(seconds * 1000).toLocaleString("en-US", { dateStyle: "medium", timeStyle: "short" });
}

export function escHTML(s: string): string {
  return s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
}
