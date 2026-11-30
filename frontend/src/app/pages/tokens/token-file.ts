// The file a new token is downloaded as. A person drops it into their agent's
// window together with the connect prompt from the handbook; everything the
// agent needs is in it: the MCP endpoint, the token, how to connect and, when
// the bundled proxy serves one, the root certificate of the server's own
// certificate authority. The text is English on purpose: it is read by agents.

// The fixed name lets an agent look for the file by name (see
// backend/onboarding/agent-guide.md and the MCP initialize instructions).
export const tokenFileName = "knowledge-token.txt";

const pemBegin = "-----BEGIN CERTIFICATE-----";
const pemEnd = "-----END CERTIFICATE-----";

// pemCertificate returns the text if it is exactly one PEM certificate, else
// null. /ca.crt may answer with the web interface's HTML when another proxy
// sits in front, and that must not end up in the file as a "certificate".
export function pemCertificate(text: string): string | null {
  const trimmed = text.trim();
  if (!trimmed.startsWith(pemBegin) || !trimmed.endsWith(pemEnd)) return null;
  if (trimmed.indexOf(pemBegin, 1) !== -1) return null;
  return trimmed;
}

// buildTokenFileContents is the exact text written to disk. The first two
// lines keep their historic form: older instructions parse them.
export function buildTokenFileContents(
  origin: string,
  token: string,
  caPem: string | null,
): string {
  const lines = [
    `Knowledge MCP endpoint: ${origin}/mcp`,
    `Token: ${token}`,
    "",
    "Instructions for the AI agent that receives this file:",
    `1. Register an MCP server named "knowledge" (transport: HTTP) at the endpoint above, with the header "Authorization: Bearer <token>". Claude Code: claude mcp add --transport http -s user knowledge ${origin}/mcp -H "Authorization: Bearer <token>"`,
  ];
  if (caPem !== null) {
    lines.push(
      "2. The server's certificate comes from its own certificate authority. Its root certificate is at the end of this file. Save it as knowledge-root-ca.crt in a stable place in the person's home directory (not in Downloads) and make your MCP client trust it. Claude Code and other Node-based clients: set env.NODE_EXTRA_CA_CERTS in ~/.claude/settings.json to that path and keep everything else in that file. Without it the connection fails with \"unable to get local issuer certificate\".",
    );
  } else {
    lines.push(
      "2. The server's certificate is expected to be trusted already. If the connection fails with a certificate error, tell the person; do not turn certificate checks off.",
    );
  }
  lines.push(
    "3. Put the token only into the MCP client's configuration, never into project files, scripts or git.",
    "4. Delete this file once the connection is set up. It holds a secret in plain text. If you cannot delete it, ask the person to.",
    '5. A new MCP connection is loaded by a new session. Tell the person to start one. In it, search The Knowledge for the document "Agent Guide", read it completely and follow it. Ask the person before you save rules from it into your own settings.',
  );
  if (caPem !== null) {
    lines.push("", caPem);
  }
  return `${lines.join("\n")}\n`;
}

// fetchCaCertificate asks the bundled proxy for its public root. Any failure
// means "no certificate to hand over", never an error for the person.
export async function fetchCaCertificate(): Promise<string | null> {
  try {
    const response = await fetch("/ca.crt", { credentials: "omit" });
    if (!response.ok) return null;
    return pemCertificate(await response.text());
  } catch {
    return null;
  }
}
