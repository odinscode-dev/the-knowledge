import { describe, expect, it } from "vitest";
import {
  dateChange,
  dayOf,
  daysOf,
  endsInPast,
  hasDateChange,
  isDay,
  windowInverted,
} from "./validityDraft";

describe("dayOf", () => {
  it("gives the day in the reader's time zone", () => {
    const noon = new Date(2027, 2, 31, 12, 0, 0);
    expect(dayOf(noon.toISOString())).toBe("2027-03-31");
  });

  it("is empty for none and for nonsense", () => {
    expect(dayOf(null)).toBe("");
    expect(dayOf(undefined)).toBe("");
    expect(dayOf("not a date")).toBe("");
  });
});

describe("isDay", () => {
  it("accepts real days only", () => {
    expect(isDay("2027-03-31")).toBe(true);
    expect(isDay("2028-02-29")).toBe(true);
    expect(isDay("2027-02-30")).toBe(false);
    expect(isDay("2027-13-01")).toBe(false);
    expect(isDay("31.03.2027")).toBe(false);
    expect(isDay("")).toBe(false);
  });
});

describe("dateChange", () => {
  const initial = daysOf(
    new Date(2026, 0, 1, 0, 0, 0).toISOString(),
    new Date(2026, 11, 31, 23, 59, 59).toISOString(),
  );

  it("sends nothing for untouched dates", () => {
    const change = dateChange(initial, initial);
    expect(change).toEqual({});
    expect(hasDateChange(change)).toBe(false);
  });

  it("sends only the date that changed", () => {
    const change = dateChange(initial, { ...initial, until: "2027-12-31" });
    expect(Object.keys(change)).toEqual(["valid_until"]);
    expect(change.valid_until).toBe(new Date(2027, 11, 31, 23, 59, 59).toISOString());
    expect(hasDateChange(change)).toBe(true);
  });

  it("starts a day at midnight and ends it before the next", () => {
    const change = dateChange({ from: "", until: "" }, { from: "2027-01-01", until: "2027-01-01" });
    expect(change.valid_from).toBe(new Date(2027, 0, 1, 0, 0, 0).toISOString());
    expect(change.valid_until).toBe(new Date(2027, 0, 1, 23, 59, 59).toISOString());
  });

  it("clears a date that was emptied", () => {
    expect(dateChange(initial, { ...initial, until: "" })).toEqual({ valid_until: null });
    expect(dateChange(initial, { ...initial, from: "" })).toEqual({ valid_from: null });
  });
});

describe("windowInverted", () => {
  it("is true only when both days are set and the end is before the start", () => {
    expect(windowInverted({ from: "2027-05-01", until: "2027-04-30" })).toBe(true);
    expect(windowInverted({ from: "2027-05-01", until: "2027-05-01" })).toBe(false);
    expect(windowInverted({ from: "", until: "2020-01-01" })).toBe(false);
    expect(windowInverted({ from: "2027-05-01", until: "" })).toBe(false);
  });
});

describe("endsInPast", () => {
  const today = new Date(2026, 8, 30, 10, 0, 0);
  it("is true for an end day before today only", () => {
    expect(endsInPast({ from: "", until: "2026-09-29" }, today)).toBe(true);
    expect(endsInPast({ from: "", until: "2026-09-30" }, today)).toBe(false);
    expect(endsInPast({ from: "", until: "" }, today)).toBe(false);
  });
});
