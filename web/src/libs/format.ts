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

const IPV4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})(?:\/(\d{1,2}))?$/;

// Parses an IPv4 address, optionally with a /prefix. Returns undefined for anything else, such as IPv6.
function parseIPv4(value: string): number[] | undefined {
  const match = IPV4.exec(value);
  if (!match) return;
  // The prefix sorts after the address, a missing one before every prefix.
  return [...match.slice(1, 5).map(Number), match[5] === undefined ? -1 : Number(match[5])];
}

// Orders addresses and subnets numerically, so 2.0.0.0/8 comes before 172.17.0.0/16.
// IPv4 comes before anything else, and the rest falls back to a text comparison.
export function compareAddress(a: string, b: string): number {
  const left = parseIPv4(a);
  const right = parseIPv4(b);
  if (left && right) {
    for (let i = 0; i < left.length; i++) {
      if (left[i] !== right[i]) return left[i] - right[i];
    }
    return 0;
  }
  if (left || right) return left ? -1 : 1;
  return a.localeCompare(b);
}

// Split at the last colon, because a registry port adds another one:
// "localhost:5000/nginx:latest" -> ["localhost:5000/nginx", "latest"]
export function splitRepoTag(repoTag: string): [repo: string, tag: string] {
  const i = repoTag.lastIndexOf(":");
  if (i === -1) return [repoTag, "latest"];
  return [repoTag.slice(0, i), repoTag.slice(i + 1)];
}
