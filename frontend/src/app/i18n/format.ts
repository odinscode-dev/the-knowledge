// Locale-aware formatting for values that are not messages: relative times,
// byte sizes, durations. Pure functions of a BCP 47 locale (see LOCALES), so
// they test without React.

// "3 minutes ago" — good enough for a list where the exact second never
// matters, only roughly how stale an entry is.
export function formatRelativeTime(locale: string, iso: string, now: number = Date.now()): string {
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: "auto" });
  const delta = (new Date(iso).getTime() - now) / 1000;
  const abs = Math.abs(delta);
  if (abs < 60) return rtf.format(Math.round(delta), "second");
  if (abs < 3600) return rtf.format(Math.round(delta / 60), "minute");
  if (abs < 86400) return rtf.format(Math.round(delta / 3600), "hour");
  if (abs < 86400 * 30) return rtf.format(Math.round(delta / 86400), "day");
  return rtf.format(Math.round(delta / (86400 * 30)), "month");
}

// A compact byte size (1 KB = 1024 B) with the locale's decimal separator.
export function formatBytes(locale: string, bytes: number): string {
  if (bytes < 1024) return `${bytes.toLocaleString(locale)} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let value = bytes / 1024;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  const digits = value < 10 ? 1 : 0;
  return `${value.toLocaleString(locale, { minimumFractionDigits: digits, maximumFractionDigits: digits })} ${units[unit]}`;
}

// "230 ms" below one second, "1.4 s" above.
export function formatDuration(locale: string, ms: number): string {
  if (ms < 1000) return `${Math.round(ms).toLocaleString(locale)} ms`;
  return `${(ms / 1000).toLocaleString(locale, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} s`;
}
