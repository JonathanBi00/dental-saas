import { describe, expect, it } from "vitest";

import { ageFromDateOfBirth } from "./age";

const on = (y: number, m: number, d: number) => new Date(y, m - 1, d);

describe("ageFromDateOfBirth", () => {
  it("counts a birthday from the day itself", () => {
    expect(ageFromDateOfBirth("1988-03-14", on(2026, 3, 13))).toBe(37);
    expect(ageFromDateOfBirth("1988-03-14", on(2026, 3, 14))).toBe(38);
    expect(ageFromDateOfBirth("1988-03-14", on(2026, 3, 15))).toBe(38);
  });

  it("handles a birthday later in the year", () => {
    expect(ageFromDateOfBirth("1990-12-31", on(2026, 1, 1))).toBe(35);
    expect(ageFromDateOfBirth("1990-12-31", on(2026, 12, 31))).toBe(36);
  });

  it("is zero for a baby born today or this year", () => {
    expect(ageFromDateOfBirth("2026-11-26", on(2026, 11, 26))).toBe(0);
    expect(ageFromDateOfBirth("2025-11-27", on(2026, 11, 26))).toBe(0);
  });

  it("ages someone born on 29 February on 1 March in non-leap years", () => {
    expect(ageFromDateOfBirth("2000-02-29", on(2025, 2, 28))).toBe(24);
    expect(ageFromDateOfBirth("2000-02-29", on(2025, 3, 1))).toBe(25);
    expect(ageFromDateOfBirth("2000-02-29", on(2028, 2, 28))).toBe(27);
    expect(ageFromDateOfBirth("2000-02-29", on(2028, 2, 29))).toBe(28);
  });
});
