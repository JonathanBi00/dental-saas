import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { Session } from "@/lib/session";
import {
  adminSession,
  frontDeskSession,
  ownerSession,
  page,
  parramatta,
  patient,
  practitionerSession,
  sydney,
} from "@/test/fixtures";
import { renderApp } from "@/test/render";
import { problem, stubApi } from "@/test/utils";

const user = userEvent.setup();

const LINH_ID = "0190a000-0000-7000-8000-0000000000p1";
const linh = patient(LINH_ID, "Linh", "Nguyen", { patient_number: 1042, mobile_phone: "0491 570 006" });

function stubFor(session: Session, extra: Parameters<typeof stubApi>[0] = {}) {
  return stubApi({
    "GET /auth/session": { status: 200, body: session },
    "GET /locations": page([sydney, parramatta]),
    "GET /patients": page([linh]),
    [`GET /patients/${LINH_ID}`]: { status: 200, body: linh },
    ...extra,
  });
}

describe("patients navigation", () => {
  it.each([
    ["owner", ownerSession],
    ["admin", adminSession],
    ["front desk", frontDeskSession],
    ["practitioner", practitionerSession],
  ])("shows Patients to %s", async (_, session) => {
    stubFor(session);
    renderApp("/");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Patients" })).toBeInTheDocument();
  });
});

describe("patient list", () => {
  it("lists patients and offers New patient to front desk", async () => {
    stubFor(frontDeskSession);
    renderApp("/patients");
    expect(await screen.findByRole("link", { name: "Nguyen, Linh" })).toBeInTheDocument();
    expect(screen.getByText("1042")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New patient" })).toBeInTheDocument();
  });

  it("hides New patient from a practitioner", async () => {
    stubFor(practitionerSession);
    renderApp("/patients");
    expect(await screen.findByRole("link", { name: "Nguyen, Linh" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New patient" })).not.toBeInTheDocument();
  });

  it("searches after typing pauses", async () => {
    const fetchMock = stubFor(frontDeskSession);
    renderApp("/patients");
    await screen.findByRole("link", { name: "Nguyen, Linh" });

    await user.type(screen.getByRole("searchbox", { name: "Search patients" }), "nguy");
    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([r]) => new URL(r.url).searchParams.get("q") === "nguy")).toBe(true),
    );
    // Debounced: no request for the partial terms typed on the way.
    const terms = fetchMock.mock.calls.map(([r]) => new URL(r.url).searchParams.get("q")).filter(Boolean);
    expect(terms).toEqual(["nguy"]);
  });
});

describe("create patient", () => {
  async function openDialog() {
    renderApp("/patients");
    await user.click(await screen.findByRole("button", { name: "New patient" }));
    return screen.findByRole("dialog");
  }

  it("validates the form before submitting", async () => {
    const fetchMock = stubFor(frontDeskSession);
    const dialog = await openDialog();

    await user.click(within(dialog).getByRole("button", { name: "Create patient" }));
    expect(await within(dialog).findByText("Enter a last name")).toBeInTheDocument();
    expect(within(dialog).getByText("Enter a date of birth")).toBeInTheDocument();

    await user.type(within(dialog).getByLabelText("Last name"), "Nguyen");
    await user.type(within(dialog).getByLabelText("Date of birth"), "2999-01-01");
    await user.type(within(dialog).getByLabelText("Postcode"), "20000");
    await user.type(within(dialog).getByLabelText("Mobile phone"), "04 abc");
    await user.click(within(dialog).getByRole("button", { name: "Create patient" }));
    expect(await within(dialog).findByText("Date of birth can't be in the future")).toBeInTheDocument();
    expect(within(dialog).getByText("Use a 4-digit postcode")).toBeInTheDocument();
    expect(within(dialog).getByText(/Use only digits/)).toBeInTheDocument();
    expect(fetchMock.mock.calls.some(([r]) => r.method === "POST")).toBe(false);
  });

  it("warns about a possible duplicate, then creates when confirmed", async () => {
    const created = patient("0190a000-0000-7000-8000-0000000000p2", "Linh", "Nguyen", { patient_number: 1043 });
    const bodies: Record<string, unknown>[] = [];
    stubFor(frontDeskSession, {
      "POST /patients": async (req) => {
        const body = (await req.json()) as Record<string, unknown>;
        bodies.push(body);
        if (!body.confirm_not_duplicate) {
          return {
            status: 409,
            body: {
              ...problem(409, "Conflict").body,
              type: "/problems/possible-duplicate",
              matches: [{ id: LINH_ID, patient_number: 1042, first_name: "Linh", last_name: "Nguyen", date_of_birth: "1988-03-14" }],
            },
          };
        }
        return { status: 201, body: created };
      },
      [`GET /patients/${created.id}`]: { status: 200, body: created },
    });
    const dialog = await openDialog();

    await user.type(within(dialog).getByLabelText("First name"), "Linh");
    await user.type(within(dialog).getByLabelText("Last name"), "Nguyen");
    await user.type(within(dialog).getByLabelText("Date of birth"), "1988-03-14");
    await user.click(within(dialog).getByRole("button", { name: "Create patient" }));

    expect(await within(dialog).findByText("This patient may already exist")).toBeInTheDocument();
    const match = within(dialog).getByRole("link", { name: "#1042 Nguyen, Linh" });
    expect(match).toHaveAttribute("href", `/patients/${LINH_ID}`);

    await user.click(within(dialog).getByRole("button", { name: "This is a different person" }));
    expect(await screen.findByRole("heading", { name: "Linh Nguyen" })).toBeInTheDocument();
    expect(bodies.map((b) => b.confirm_not_duplicate)).toEqual([false, true]);
    expect(bodies[1]).toMatchObject({ first_name: "Linh", last_name: "Nguyen", date_of_birth: "1988-03-14" });
  });
});

describe("patient page", () => {
  it("shows a practitioner the details without edit controls", async () => {
    stubFor(practitionerSession);
    renderApp(`/patients/${LINH_ID}`);
    expect(await screen.findByRole("heading", { name: "Linh Nguyen" })).toBeInTheDocument();
    expect(screen.getByText("#1042")).toBeInTheDocument();
    expect(screen.getByText("0491 570 006")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Archive" })).not.toBeInTheDocument();
  });

  it("lets front desk edit a patient", async () => {
    const fetchMock = stubFor(frontDeskSession, {
      [`PATCH /patients/${LINH_ID}`]: async (req) => ({ status: 200, body: { ...linh, ...((await req.json()) as object) } }),
    });
    renderApp(`/patients/${LINH_ID}`);
    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const mobile = screen.getByLabelText("Mobile phone");
    await user.clear(mobile);
    await user.type(mobile, "0491 570 156");
    await user.click(screen.getByRole("button", { name: "Save changes" }));

    expect(await screen.findByText("0491 570 156")).toBeInTheDocument();
    const patch = fetchMock.mock.calls.find(([r]) => r.method === "PATCH");
    expect(patch).toBeDefined();
  });

  it("offers Restore for an archived patient", async () => {
    stubFor(frontDeskSession, {
      [`GET /patients/${LINH_ID}`]: { status: 200, body: { ...linh, archived_at: "2026-11-20T00:00:00Z" } },
    });
    renderApp(`/patients/${LINH_ID}`);
    expect(await screen.findByRole("button", { name: "Restore" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).not.toBeInTheDocument();
  });
});
