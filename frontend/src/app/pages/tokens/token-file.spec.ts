import { describe, expect, it } from "vitest";
import { buildTokenFileContents, pemCertificate } from "./token-file";

const pem = "-----BEGIN CERTIFICATE-----\nMIIBszCCAVmgAwIBAgIQ\n-----END CERTIFICATE-----";

describe("pemCertificate", () => {
  it("accepts exactly one certificate", () => {
    expect(pemCertificate(`\n${pem}\n`)).toBe(pem);
  });

  it("rejects HTML from a proxy that does not serve /ca.crt", () => {
    expect(pemCertificate("<!doctype html><html></html>")).toBeNull();
  });

  it("rejects a chain of several certificates", () => {
    expect(pemCertificate(`${pem}\n${pem}`)).toBeNull();
  });
});

describe("buildTokenFileContents", () => {
  it("keeps the first two lines in their historic form", () => {
    const lines = buildTokenFileContents("https://tk.example", "ks_abc", null).split("\n");
    expect(lines[0]).toBe("Knowledge MCP endpoint: https://tk.example/mcp");
    expect(lines[1]).toBe("Token: ks_abc");
  });

  it("carries the certificate and tells the agent to trust it", () => {
    const text = buildTokenFileContents("https://tk.example", "ks_abc", pem);
    expect(text.endsWith(`${pem}\n`)).toBe(true);
    expect(text).toContain("NODE_EXTRA_CA_CERTS");
  });

  it("without a certificate forbids turning checks off", () => {
    const text = buildTokenFileContents("https://tk.example", "ks_abc", null);
    expect(text).not.toContain("BEGIN CERTIFICATE");
    expect(text).toContain("do not turn certificate checks off");
  });
});
