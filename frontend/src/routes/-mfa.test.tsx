import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import QRCode from "qrcode";
import { describe, expect, it, vi } from "vitest";

import type { Session } from "@/lib/session";
import { ownerSession, page, parramatta, sydney } from "@/test/fixtures";
import { renderApp } from "@/test/render";
import { stubApi } from "@/test/utils";

const user = userEvent.setup();

/** A pending session: the user only, no organisation data (add-mfa design D4). */
function pending(mfa_status: Session["mfa_status"]): Session {
  return {
    ...ownerSession,
    mfa_status,
    memberships: [],
    active_organisation_id: null,
    role: null,
    permissions: [],
    accessible_location_ids: [],
  };
}

function invalidCode(attempts_remaining: number) {
  return {
    status: 401,
    body: {
      type: "/problems/mfa-invalid-code",
      title: "Unauthorized",
      status: 401,
      detail: "That code isn't right. Try again.",
      request_id: "test",
      attempts_remaining,
    },
  };
}

function mfaRequired(mfa_status: Session["mfa_status"]) {
  return {
    status: 401,
    body: { type: "/problems/mfa-required", title: "Unauthorized", status: 401, request_id: "test", mfa_status },
  };
}

const codes = Array.from({ length: 10 }, (_, i) => `abcd${i}-efgh${i}`);

async function submitPassword() {
  await user.type(await screen.findByLabelText("Email"), "owner@demo.local");
  await user.type(screen.getByLabelText("Password"), "demo-password-123");
  await user.click(screen.getByRole("button", { name: "Sign in" }));
}

// ------------------------------------------------------------------ 5.1 sign in

describe("sign in with a second factor", () => {
  it("asks for a code when MFA is set up, then opens the page the user wanted", async () => {
    const fetchMock = stubApi({
      "POST /auth/login": { status: 200, body: pending("verification_required") },
      "POST /auth/mfa/verify": { status: 200, body: ownerSession },
    });
    const { router } = renderApp("/login?redirect=%2Fsecurity");

    await submitPassword();
    expect(await screen.findByRole("heading", { name: "Enter your code" })).toBeInTheDocument();
    expect(router.state.location.search).toMatchObject({ step: "code", redirect: "/security" });

    await user.type(screen.getByLabelText("Authenticator code"), "123456");
    await user.click(screen.getByRole("button", { name: "Verify" }));

    expect(await screen.findByRole("heading", { name: "Security" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/security");
    const verify = fetchMock.mock.calls.map(([r]) => r).find((r) => r.url.endsWith("/auth/mfa/verify"))!;
    expect(await verify.clone().json()).toEqual({ code: "123456" });
  });

  it("accepts a recovery code via the toggle", async () => {
    const fetchMock = stubApi({ "POST /auth/mfa/verify": { status: 200, body: ownerSession } });
    renderApp("/login?step=code&redirect=%2Fsecurity");

    await user.click(await screen.findByRole("button", { name: "Use a recovery code" }));
    await user.type(screen.getByLabelText("Recovery code"), "abcde-fghjk");
    await user.click(screen.getByRole("button", { name: "Verify" }));

    expect(await screen.findByRole("heading", { name: "Security" })).toBeInTheDocument();
    const verify = fetchMock.mock.calls.map(([r]) => r).find((r) => r.url.endsWith("/auth/mfa/verify"))!;
    expect(await verify.clone().json()).toEqual({ code: "abcde-fghjk" });
  });

  it("sends a user without MFA to setup", async () => {
    stubApi({
      "POST /auth/login": { status: 200, body: pending("setup_required") },
      "GET /auth/session": { status: 200, body: pending("setup_required") },
      "POST /auth/mfa/setup": { status: 200, body: { secret: "ABCDEFGH", otpauth_uri: "otpauth://totp/x?secret=ABCDEFGH" } },
    });
    const { router } = renderApp("/login");

    await submitPassword();
    expect(await screen.findByRole("heading", { name: "Set up your authenticator app" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/mfa/setup");
  });

  it("shows how many attempts are left after a wrong code", async () => {
    stubApi({ "POST /auth/mfa/verify": invalidCode(3) });
    const { router } = renderApp("/login?step=code");

    await user.type(await screen.findByLabelText("Authenticator code"), "000000");
    await user.click(screen.getByRole("button", { name: "Verify" }));

    expect(await screen.findByText("That code isn't right. 3 attempts left.")).toBeInTheDocument();
    expect(router.state.location.search).toMatchObject({ step: "code" });
  });

  it("returns to the password step after the 5th wrong code", async () => {
    stubApi({ "POST /auth/mfa/verify": invalidCode(0) });
    const { router } = renderApp("/login?step=code");

    await user.type(await screen.findByLabelText("Authenticator code"), "000000");
    await user.click(screen.getByRole("button", { name: "Verify" }));

    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Too many incorrect codes. Sign in again.");
    expect(router.state.location.search.step).toBeUndefined();
  });

  it("sends a pending session that opens the app to its MFA step", async () => {
    stubApi({ "GET /auth/session": { status: 200, body: pending("verification_required") } });
    const { router } = renderApp("/patients");

    expect(await screen.findByRole("heading", { name: "Enter your code" })).toBeInTheDocument();
    expect(router.state.location.search).toMatchObject({ step: "code", redirect: "/patients" });
  });

  it("routes a 401 mfa-required from any request to the step it names", async () => {
    // The app loaded with a full session, which the server now treats as pending (e.g. after
    // an operator reset): the next request says so with /problems/mfa-required.
    let sessionCalls = 0;
    stubApi({
      "GET /auth/session": () => ({ status: 200, body: sessionCalls++ === 0 ? ownerSession : pending("setup_required") }),
      "GET /locations": mfaRequired("setup_required"),
      "POST /auth/mfa/setup": { status: 200, body: { secret: "ABCDEFGH", otpauth_uri: "otpauth://totp/x?secret=ABCDEFGH" } },
    });
    const { router } = renderApp("/");

    expect(await screen.findByRole("heading", { name: "Set up your authenticator app" })).toBeInTheDocument();
    await waitFor(() => expect(router.state.location.pathname).toBe("/mfa/setup"));
    expect(router.state.location.search).toMatchObject({ redirect: "/" });
  });
});

// ------------------------------------------------------------------- 5.2 setup

describe("MFA setup", () => {
  const setupStubs = {
    "GET /auth/session": { status: 200, body: pending("setup_required") },
    "POST /auth/mfa/setup": {
      status: 200,
      body: { secret: "JBSWY3DPEHPK3PXP", otpauth_uri: "otpauth://totp/Dental%20SaaS:owner@demo.local?secret=JBSWY3DPEHPK3PXP" },
    },
  };

  it("renders the QR code from otpauth_uri and shows the key as text", async () => {
    const toString = vi.spyOn(QRCode, "toString");
    stubApi(setupStubs);
    renderApp("/mfa/setup");

    const img = await screen.findByAltText("QR code to scan with your authenticator app");
    expect(img.getAttribute("src")).toMatch(/^data:image\/svg\+xml/);
    expect(toString).toHaveBeenCalledWith(
      "otpauth://totp/Dental%20SaaS:owner@demo.local?secret=JBSWY3DPEHPK3PXP",
      expect.objectContaining({ type: "svg" }),
    );
    expect(screen.getByLabelText("Setup key")).toHaveTextContent("JBSW Y3DP EHPK 3PXP");
  });

  it("shows the recovery codes after confirm, then continues into the app", async () => {
    stubApi({
      ...setupStubs,
      "POST /auth/mfa/setup/confirm": { status: 200, body: { ...ownerSession, recovery_codes: codes } },
      "GET /locations": page([sydney, parramatta]),
    });
    const { router } = renderApp("/mfa/setup");

    await user.type(await screen.findByLabelText("Code from your app"), "123456");
    await user.click(screen.getByRole("button", { name: "Confirm" }));

    const list = await screen.findByRole("list", { name: "Recovery codes" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(10);
    expect(within(list).getByText("abcd0-efgh0")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Download" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "I've saved my codes, continue" }));
    expect(await screen.findByRole("heading", { name: "Welcome, Olivia Owner" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/");
  });

  it("explains a wrong code and lets the user try again", async () => {
    stubApi({
      ...setupStubs,
      "POST /auth/mfa/setup/confirm": {
        status: 422,
        body: {
          type: "/problems/validation_failed",
          title: "Unprocessable Entity",
          status: 422,
          request_id: "test",
          errors: [{ field: "code", message: "is incorrect. Check your authenticator app and try again." }],
        },
      },
    });
    renderApp("/mfa/setup");

    await user.type(await screen.findByLabelText("Code from your app"), "123456");
    await user.click(screen.getByRole("button", { name: "Confirm" }));
    expect(await screen.findByText(/Code is incorrect/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Confirm" })).toBeEnabled();
  });

  it("is where accepting an invitation as a new user leads", async () => {
    stubApi({
      ...setupStubs,
      "GET /auth/invitations/tok": {
        status: 200,
        body: { organisation_name: "Demo Dental", email: "new@clinic.com.au", role: "front_desk", expires_at: "2030-01-01T00:00:00Z", existing_account: false },
      },
      "POST /auth/invitations/tok/accept": { status: 200, body: pending("setup_required") },
    });
    const { router } = renderApp("/invite/tok");

    await user.type(await screen.findByLabelText("Your name"), "Nora New");
    await user.type(screen.getByLabelText("Password"), "a-long-enough-password");
    await user.type(screen.getByLabelText("Confirm password"), "a-long-enough-password");
    await user.click(screen.getByRole("button", { name: "Create account and join" }));

    expect(await screen.findByRole("heading", { name: "Set up your authenticator app" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/mfa/setup");
  });
});

// ---------------------------------------------------------------- 5.3 security

describe("security page", () => {
  it("generates new recovery codes and warns that the old ones stop working", async () => {
    stubApi({
      "GET /auth/session": { status: 200, body: ownerSession },
      "GET /locations": page([sydney, parramatta]),
      "POST /auth/mfa/recovery-codes": { status: 200, body: { recovery_codes: codes } },
    });
    renderApp("/");

    await user.click(await screen.findByRole("link", { name: "Security" }));
    await user.click(await screen.findByRole("button", { name: "Generate new recovery codes" }));

    expect(await screen.findByText(/Your old recovery codes no longer work/)).toBeInTheDocument();
    const list = screen.getByRole("list", { name: "Recovery codes" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(10);
  });
});
