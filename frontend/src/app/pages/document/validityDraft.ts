import type { ValidityChange } from "./api";

// The validity dialog works with whole days ("2027-03-31", what a date input
// gives); the server takes instants. A day starts at 00:00:00 and ends at
// 23:59:59 in the reader's own time zone, so "valid until 31 March" holds
// through that day for whoever set it.

const DAY = /^(\d{4})-(\d{2})-(\d{2})$/;

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

// The day an instant falls on in the reader's time zone, as a date input's
// value; "" for none.
export function dayOf(iso: string | null | undefined): string {
  if (iso == null) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

// Whether the text is a real calendar day ("2027-02-30" is not).
export function isDay(input: string): boolean {
  return instantOf(input, false) !== null;
}

function instantOf(input: string, endOfDay: boolean): string | null {
  const match = DAY.exec(input);
  if (match === null) return null;
  const [year, month, day] = [Number(match[1]), Number(match[2]), Number(match[3])];
  const d = endOfDay
    ? new Date(year, month - 1, day, 23, 59, 59)
    : new Date(year, month - 1, day, 0, 0, 0);
  if (d.getFullYear() !== year || d.getMonth() !== month - 1 || d.getDate() !== day) return null;
  return d.toISOString();
}

export interface ValidityDays {
  from: string;
  until: string;
}

// The days the dialog starts with, from the document's stored window.
export function daysOf(
  validFrom: string | null | undefined,
  validUntil: string | null | undefined,
): ValidityDays {
  return { from: dayOf(validFrom), until: dayOf(validUntil) };
}

// The dates to send: only the ones the person changed, so an untouched date
// keeps its exact stored instant. A cleared field removes the date.
export function dateChange(initial: ValidityDays, next: ValidityDays): ValidityChange {
  return {
    ...(next.from === initial.from
      ? {}
      : { valid_from: next.from === "" ? null : instantOf(next.from, false) }),
    ...(next.until === initial.until
      ? {}
      : { valid_until: next.until === "" ? null : instantOf(next.until, true) }),
  };
}

export function hasDateChange(change: ValidityChange): boolean {
  return change.valid_from !== undefined || change.valid_until !== undefined;
}

// The window would end before it begins.
export function windowInverted(days: ValidityDays): boolean {
  return days.from !== "" && days.until !== "" && days.until < days.from;
}

// The end day lies before today: the document would count as expired at once.
export function endsInPast(days: ValidityDays, today: Date): boolean {
  return days.until !== "" && days.until < dayOf(today.toISOString());
}
