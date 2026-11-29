/**
 * Whole years between a date of birth (YYYY-MM-DD) and `today`, counted in the browser's local
 * calendar. Someone born on 29 February turns a year older on 1 March in non-leap years.
 */
export function ageFromDateOfBirth(dateOfBirth: string, today: Date = new Date()): number {
  const [y, m, d] = dateOfBirth.split("-").map(Number);
  let age = today.getFullYear() - y;
  const month = today.getMonth() + 1;
  if (month < m || (month === m && today.getDate() < d)) age--;
  return age;
}

/** "14 Mar 1988" for a YYYY-MM-DD date, without timezone shifts. */
export function formatDate(date: string): string {
  const [y, m, d] = date.split("-").map(Number);
  return new Date(y, m - 1, d).toLocaleDateString("en-AU", { day: "numeric", month: "short", year: "numeric" });
}
