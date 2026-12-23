import type { AnyRouter } from "@tanstack/react-router";

import { mfaStatusOf, type MfaStatus } from "@/lib/mfa";

/**
 * Screens reachable without a full session. A 401 on these is an answer (a wrong password or
 * code), not an expired session. /mfa is here because it runs on a pending session and handles
 * its own 401s.
 */
const PUBLIC_PATH_PREFIXES = ["/login", "/forgot-password", "/reset-password", "/invite", "/mfa"];

export function isPublicPath(pathname: string) {
  return PUBLIC_PATH_PREFIXES.some((p) => pathname === p || pathname.startsWith(`${p}/`));
}

/**
 * The global 401 handler. A 401 `/problems/mfa-required` means the session is pending, so the
 * user goes to the MFA step it names; any other 401 means sign in again. Either way the user
 * returns to where they were afterwards. Does nothing on public screens.
 */
export function redirectToLogin(router: AnyRouter, err?: unknown) {
  const { pathname, href } = router.state.location;
  if (isPublicPath(pathname)) return;
  const status = mfaStatusOf(err);
  if (status) {
    void router.navigate({ ...nextStepFor(status, href), replace: true });
    return;
  }
  void router.navigate({ to: "/login", search: { redirect: href }, replace: true });
}

/** Only allow same-app paths as a post-sign-in destination (no open redirects). */
export function safeRedirect(target: unknown): string {
  return typeof target === "string" && target.startsWith("/") && !target.startsWith("//")
    ? target
    : "/";
}

/**
 * Where a session in the given MFA state goes next (add-mfa design D7):
 * - verified → the app, or the page the user was heading to
 * - setup_required → /mfa/setup
 * - verification_required → the code step of /login
 */
export function nextStepFor(status: MfaStatus, redirect?: string) {
  switch (status) {
    case "setup_required":
      return { to: "/mfa/setup", search: { redirect } } as const;
    case "verification_required":
      return { to: "/login", search: { redirect, step: "code" } } as const;
    default:
      return { to: safeRedirect(redirect) } as const;
  }
}
