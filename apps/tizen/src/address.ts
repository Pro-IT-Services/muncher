// Which server address to use. An address typed without http:// or https:// is tried with
// HTTPS first when it is on the internet; home networks rarely have it, so there it is HTTP.

/** A server on this network (or a VPN's own range), where plain HTTP is usual. */
export function isLocal(server: string): boolean {
  const host = server
    .replace(/^https?:\/\//i, "")
    .replace(/[/?#].*$/, "")
    .toLowerCase();
  if (host.charAt(0) === "[") {
    const v6 = host.slice(1, host.indexOf("]"));
    return v6 === "::1" || /^f[cd]/.test(v6) || /^fe[89ab]/.test(v6);
  }
  const name = host.replace(/:\d+$/, "").replace(/\.$/, "");
  const ip = /^(\d{1,3})\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(name);
  if (ip) {
    const a = Number(ip[1]);
    const b = Number(ip[2]);
    return (
      a === 10 || a === 127 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b <= 31) || (a === 169 && b === 254) || (a === 100 && b >= 64 && b <= 127)
    );
  }
  if (name.indexOf(".") < 0) return true;
  return /\.(local|localhost|lan|home|internal|localdomain|home\.arpa)$/.test(name);
}

/** The addresses to try, in order. server is parseServer's answer for what was typed. */
export function addressesToTry(typed: string, server: string): string[] {
  if (/^\s*https?:\/\//i.test(typed) || isLocal(server)) return [server];
  return [server.replace(/^http:/, "https:"), server];
}

/** Whether what is sent to this server could be read on the way there. */
export function isExposed(server: string): boolean {
  return /^http:/i.test(server) && !isLocal(server);
}
