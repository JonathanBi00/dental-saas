import { isApiError, type Schemas } from "@/api/client";

export type MfaStatus = Schemas["MfaStatus"];

/** Extra Problem Details members, which the generated Problem type doesn't list. */
function extension(err: unknown, key: string): unknown {
  if (!isApiError(err) || !err.problem) return undefined;
  return (err.problem as Record<string, unknown>)[key];
}

/**
 * For a 401 `/problems/mfa-required` (the session exists but its second factor isn't
 * verified), which MFA step the user needs. Undefined for any other error.
 */
export function mfaStatusOf(err: unknown): MfaStatus | undefined {
  if (!isApiError(err, 401) || err.problem?.type !== "/problems/mfa-required") return undefined;
  const status = extension(err, "mfa_status");
  return status === "setup_required" || status === "verification_required" ? status : undefined;
}

/** For a 401 `/problems/mfa-invalid-code`, how many tries are left (0 = session revoked). */
export function attemptsRemainingOf(err: unknown): number | undefined {
  if (!isApiError(err, 401) || err.problem?.type !== "/problems/mfa-invalid-code") return undefined;
  const n = extension(err, "attempts_remaining");
  return typeof n === "number" ? n : undefined;
}

/** Recovery codes as a text file, for "Download". */
export function downloadRecoveryCodes(codes: string[], email: string) {
  const text = [
    "Dental SaaS recovery codes",
    `Account: ${email}`,
    "",
    "Each code works once, in place of an authenticator code.",
    "Keep them somewhere safe and private.",
    "",
    ...codes,
    "",
  ].join("\n");
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = "dental-saas-recovery-codes.txt";
  // In the document while clicked, and the URL revoked only once the browser has started the
  // download: some browsers start it asynchronously and fail if the URL is already gone.
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
