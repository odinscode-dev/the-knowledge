import { describe, expect, it } from "vitest";
import { formatBytes, formatDuration, formatRelativeTime } from "./format";

describe("format", () => {
  it("writes byte sizes with the locale's decimal separator", () => {
    expect(formatBytes("en", 512)).toBe("512 B");
    expect(formatBytes("en", 1536)).toBe("1.5 KB");
    expect(formatBytes("de-DE", 1536)).toBe("1,5 KB");
    expect(formatBytes("en", 174 * 1024 * 1024)).toBe("174 MB");
  });

  it("writes durations", () => {
    expect(formatDuration("en", 230)).toBe("230 ms");
    expect(formatDuration("en", 1400)).toBe("1.4 s");
    expect(formatDuration("es-ES", 1400)).toBe("1,4 s");
  });

  it("writes relative times in the language", () => {
    const now = Date.parse("2026-09-29T12:00:00Z");
    const threeMinAgo = new Date(now - 3 * 60_000).toISOString();
    expect(formatRelativeTime("en", threeMinAgo, now)).toBe("3 minutes ago");
    expect(formatRelativeTime("de-DE", threeMinAgo, now)).toBe("vor 3 Minuten");
    expect(formatRelativeTime("es-ES", threeMinAgo, now)).toBe("hace 3 minutos");
  });
});
