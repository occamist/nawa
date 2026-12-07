import { escHTML } from "./format";

export type Port = { ip?: string; private_port: number; public_port?: number; type: string };

/**
 * Renders a container's ports as a list of tags for a table cell.
 *
 * Published ports are labeled `public:private/type` and come first, ordered by
 * public port. Ports that are only exposed are labeled `private/type`, ordered by
 * port number, and get the `port-tag--exposed` modifier. The bind address is
 * included unless it is a wildcard (`0.0.0.0` or `::`), and identical labels,
 * such as the IPv4 and IPv6 bindings of one port, appear once.
 *
 * @param ports - The container's ports, as returned by the containers API.
 * @returns An HTML string with the labels escaped, safe to assign to `innerHTML`,
 * or "—" if there are no ports.
 *
 * @example
 * renderPorts([{ ip: "127.0.0.1", public_port: 8080, private_port: 80, type: "tcp" }]);
 * // '<div class="port-list"><span class="port-tag">127.0.0.1:8080:80/tcp</span></div>'
 */
export function renderPorts(ports: Port[]): string {
  const sorted = [...(ports ?? [])].sort(
    (a, b) => (a.public_port ?? Infinity) - (b.public_port ?? Infinity) || a.private_port - b.private_port,
  );
  // Keyed by label, because Docker lists the IPv4 and IPv6 bindings of a port separately.
  const tags = new Map<string, string>();
  for (const p of sorted) {
    let label = `${p.private_port}/${p.type}`;
    if (p.public_port) {
      label = `${p.public_port}:${label}`;
      // A specific address, such as 127.0.0.1, limits who can reach the port, so show it.
      if (p.ip && p.ip !== "0.0.0.0" && p.ip !== "::") {
        label = `${p.ip.includes(":") ? `[${p.ip}]` : p.ip}:${label}`;
      }
    }
    tags.set(label, p.public_port ? "port-tag" : "port-tag port-tag--exposed");
  }
  if (tags.size === 0) return "—";
  const html = [...tags].map(([label, cls]) => `<span class="${cls}">${escHTML(label)}</span>`).join("");
  return `<div class="port-list">${html}</div>`;
}
