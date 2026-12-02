import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { describe, expect, it } from "vitest";
import type { Game as G } from "../api/client";
import { answer, serve, type Sent } from "../test/fetch";
import { renderWithQuery } from "../test/render";
import { Game } from "./Game";

const seb = { email: "seb@example.at", name: "Seb" };
const anna = { email: "anna@example.at", name: "Anna" };

const proposed = (over: Partial<G> = {}): G => ({
  id: 7,
  groupId: 1,
  groupName: "Runde",
  venueId: "padel-ten-villach",
  venueName: "Padel Ten Villach",
  court: "Court 1",
  day: "2026-12-04",
  start: 1080,
  minutes: 90,
  players: 4,
  state: "proposed",
  proposedBy: seb,
  lineup: [{ ...seb, state: "in" }],
  ...over,
});

const group = {
  id: 1,
  name: "Runde",
  kind: "private",
  area: "alle",
  how: "member",
  role: "member",
  members: 2,
  requested: false,
  memberList: [seb, anna].map((m) => ({
    ...m,
    role: "member",
    joinedAt: "2026-10-28T07:00:00Z",
    daysEntered: 1,
  })),
  invitations: [],
  requests: [],
};

function open(
  g: G,
  preview: (sent: Sent) => Response,
  calls: Sent[] = [],
  book: (sent: Sent) => Response = () => answer(500),
) {
  serve(
    {
      "GET /api/v1/me": () => answer(200, seb),
      "GET /api/v1/games/7": () => answer(200, g),
      "GET /api/v1/groups/1": () => answer(200, group),
      "GET /api/v1/groups/1/availability": () => answer(200, { members: [] }),
      "POST /api/v1/games/7/booking/preview": preview,
      "POST /api/v1/games/7/booking": book,
    },
    calls,
  );
  return renderWithQuery(
    <Routes>
      <Route path="/games/:id" element={<Game />} />
    </Routes>,
    { at: "/games/7" },
  );
}

const form = {
  prices: [],
  payments: ["über Wertguthaben Seb B. (derzeit € 150,00)"],
  durations: [],
  fields: [
    { name: "endtime", kind: "select", required: false, options: ["19:00", "19:30"] },
    { name: "payment", kind: "radio", required: false },
  ],
  notes: ["Stornierung bis 24 Stunden vorher kostenlos."],
  action: "reservation/save",
  ends: "19:30 Uhr",
  pays: "über Wertguthaben Seb B. (derzeit € 150,00)",
  bookable: true,
};

const problemOf = (status: number, kind: string, detail?: string) =>
  answer(status, {
    type: `https://padel.burgstaller.me/problems/${kind}`,
    title: kind,
    status,
    detail,
  });

describe("Bei Padel Ten buchen", () => {
  it("shows Seb what it would book and books it from his credit", async () => {
    const calls: Sent[] = [];
    open(
      proposed({ canBook: true, price: { amount: 5100, currency: "EUR" } }),
      () => answer(200, form),
      calls,
      () => answer(200, proposed({ state: "booked" })),
    );
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten buchen" }));
    expect(await screen.findByText("19:30 Uhr")).toBeInTheDocument();
    expect(screen.getByText(/laut Platzliste/)).toHaveTextContent("51");
    expect(screen.getByText("über Wertguthaben Seb B. (derzeit € 150,00)")).toBeInTheDocument();
    expect(screen.getByText("endtime (select: 2 Möglichkeiten)")).toBeInTheDocument();
    expect(screen.getByText("Stornierung bis 24 Stunden vorher kostenlos.")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Jetzt buchen" }));
    await waitFor(() => expect(screen.queryByText("19:30 Uhr")).toBeNull());
    const booking = calls.find((c) => c.url.pathname === "/api/v1/games/7/booking");
    expect(booking?.headers.get("Idempotency-Key")).toBeTruthy();
    expect(await screen.findByText("Gebucht")).toBeInTheDocument();
  });

  it("does not book within 24 hours, or without credit or end", async () => {
    open(proposed({ canBook: true }), () => answer(200, { ...form, bookable: false }));
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten buchen" }));
    expect(await screen.findByText(/Weniger als 24 Stunden/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Jetzt buchen" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Schließen" }));
  });

  it("says what is missing from the form", async () => {
    open(proposed({ canBook: true }), () =>
      answer(200, {
        prices: [],
        payments: [],
        durations: [],
        fields: [],
        notes: [],
        bookable: false,
      }),
    );
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten buchen" }));
    expect(await screen.findByText("steht nicht im Formular")).toBeInTheDocument();
    expect(screen.getByText("keine Zahlung mit Guthaben im Formular")).toBeInTheDocument();
    expect(screen.getByText(/So bucht die App nicht/)).toBeInTheDocument();
  });

  it("tells why a booking failed", async () => {
    let n = 0;
    const answers = [
      problemOf(502, "booking-site", "Zu wenig Guthaben"),
      problemOf(502, "booking-site"),
      problemOf(409, "too-late"),
      problemOf(500, "internal"),
    ];
    for (const text of [
      "Padel Ten sagt: Zu wenig Guthaben",
      "Padel Ten hat die Buchung nicht angenommen.",
      "Weniger als 24 Stunden vor dem Spiel bucht die App nicht mehr.",
      /Ob gebucht wurde, ist unklar/,
    ]) {
      const { unmount } = open(
        proposed({ canBook: true }),
        () => answer(200, form),
        [],
        () => answers[n++]!,
      );
      await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten buchen" }));
      await userEvent.click(await screen.findByRole("button", { name: "Jetzt buchen" }));
      expect(await screen.findByText(text)).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Jetzt buchen" })).toBeNull();
      unmount();
    }
  });

  it("tells why Padel Ten did not open the form, and asks again", async () => {
    let n = 0;
    open(proposed({ canBook: true }), () => {
      n++;
      if (n === 1) return problemOf(502, "booking-site", "Passwort falsch");
      if (n === 2) return problemOf(502, "booking-site");
      if (n === 3) return problemOf(409, "court-gone");
      if (n === 4) return problemOf(409, "booking-off");
      return problemOf(500, "internal");
    });
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten buchen" }));
    expect(await screen.findByText("Padel Ten sagt: Passwort falsch")).toBeInTheDocument();
    for (const text of [
      "Padel Ten hat das Buchungsformular nicht geöffnet.",
      "Padel Ten hat den Platz für diese Zeit nicht mehr frei.",
      "Dieses Spiel kann die App nicht buchen.",
      "Das hat nicht geklappt. Versuch es nochmal.",
    ]) {
      await userEvent.click(screen.getByRole("button", { name: "Nochmal fragen" }));
      expect(await screen.findByText(text)).toBeInTheDocument();
    }
  });

  it("is not there without canBook", async () => {
    open(proposed(), () => answer(500));
    expect(await screen.findByRole("button", { name: "Gebucht" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Bei Padel Ten buchen" })).toBeNull();
  });
});

describe("Bei Padel Ten stornieren", () => {
  function openBooked(
    cancelPreview: (sent: Sent) => Response,
    calls: Sent[] = [],
    cancel: (sent: Sent) => Response = () => answer(500),
  ) {
    serve(
      {
        "GET /api/v1/me": () => answer(200, seb),
        "GET /api/v1/games/7": () => answer(200, proposed({ state: "booked", canCancel: true })),
        "GET /api/v1/groups/1": () => answer(200, group),
        "GET /api/v1/groups/1/availability": () => answer(200, { members: [] }),
        "POST /api/v1/games/7/booking/cancel/preview": cancelPreview,
        "POST /api/v1/games/7/booking/cancel": cancel,
      },
      calls,
    );
    return renderWithQuery(
      <Routes>
        <Route path="/games/:id" element={<Game />} />
      </Routes>,
      { at: "/games/7" },
    );
  }

  it("finds Seb's reservation and cancels it", async () => {
    const calls: Sent[] = [];
    openBooked(
      () => answer(200, { found: true, cancellable: true }),
      calls,
      () => answer(200, proposed({ canBook: true })),
    );
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten stornieren" }));
    expect(await screen.findByText(/hat den Platz für diese Zeit reserviert/)).toBeInTheDocument();
    expect(screen.getByText(/wieder als Vorschlag/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Jetzt stornieren" }));
    await waitFor(() => expect(screen.queryByText(/reserviert/)).toBeNull());
    const cancel = calls.find((c) => c.url.pathname === "/api/v1/games/7/booking/cancel");
    expect(cancel?.headers.get("Idempotency-Key")).toBeTruthy();
    expect(await screen.findByRole("button", { name: "Bei Padel Ten buchen" })).toBeInTheDocument();
  });

  it("does not cancel within 24 hours, or without a reservation", async () => {
    const { unmount } = openBooked(() => answer(200, { found: true, cancellable: false }));
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten stornieren" }));
    expect(await screen.findByText(/Weniger als 24 Stunden/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Jetzt stornieren" })).toBeNull();
    unmount();
    openBooked(() => answer(200, { found: false, cancellable: false }));
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten stornieren" }));
    expect(await screen.findByText(/keine Reservierung/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Jetzt stornieren" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Schließen" }));
  });

  it("tells why a cancel failed", async () => {
    let n = 0;
    const answers = [
      problemOf(502, "booking-site", "Zu spät"),
      problemOf(502, "booking-site"),
      problemOf(409, "too-late"),
      problemOf(409, "no-reservation"),
      problemOf(409, "booking-off"),
      problemOf(500, "internal"),
    ];
    for (const text of [
      "Padel Ten sagt: Zu spät",
      "Padel Ten hat das Stornieren nicht angenommen.",
      "Weniger als 24 Stunden vor dem Spiel storniert die App nicht mehr.",
      "Bei Padel Ten finde ich für diese Zeit keine Reservierung.",
      "Dieses Spiel kann die App nicht stornieren.",
      /Ob storniert wurde, ist unklar/,
    ]) {
      const { unmount } = openBooked(
        () => answer(200, { found: true, cancellable: true }),
        [],
        () => answers[n++]!,
      );
      await userEvent.click(
        await screen.findByRole("button", { name: "Bei Padel Ten stornieren" }),
      );
      await userEvent.click(await screen.findByRole("button", { name: "Jetzt stornieren" }));
      expect(await screen.findByText(text)).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Jetzt stornieren" })).toBeNull();
      unmount();
    }
  });

  it("says when Padel Ten fails, and asks again", async () => {
    let n = 0;
    openBooked(() => {
      n++;
      if (n === 1) return problemOf(502, "booking-site", "Passwort falsch");
      if (n === 2) return problemOf(500, "internal");
      return answer(200, { found: false, cancellable: false });
    });
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten stornieren" }));
    expect(await screen.findByText("Padel Ten sagt: Passwort falsch")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Nochmal fragen" }));
    expect(
      await screen.findByText("Das hat nicht geklappt. Versuch es nochmal."),
    ).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Nochmal fragen" }));
    expect(await screen.findByText(/keine Reservierung/)).toBeInTheDocument();
  });

  it("is not there without canCancel", async () => {
    open(proposed({ state: "booked" }), () => answer(500));
    expect(await screen.findByRole("button", { name: /Spiel absagen/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Bei Padel Ten stornieren" })).toBeNull();
  });
});
