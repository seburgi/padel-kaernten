import { screen } from "@testing-library/react";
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

function open(g: G, preview: (sent: Sent) => Response, calls: Sent[] = []) {
  serve(
    {
      "GET /api/v1/me": () => answer(200, seb),
      "GET /api/v1/games/7": () => answer(200, g),
      "GET /api/v1/groups/1": () => answer(200, group),
      "GET /api/v1/groups/1/availability": () => answer(200, { members: [] }),
      "POST /api/v1/games/7/booking/preview": preview,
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

describe("Bei Padel Ten buchen", () => {
  it("shows Seb what Padel Ten's form would book, and books nothing", async () => {
    const calls: Sent[] = [];
    open(
      proposed({ canBook: true }),
      () =>
        answer(200, {
          prices: ["€ 51,00"],
          credit: "Ihr Spielguthaben: 120,00 €",
          payments: ["Spielguthaben", "Bar vor Ort", ""],
          durations: ["1 Stunde", "1,5 Stunden"],
          fields: [
            { name: "duration", kind: "select", required: true, options: ["1 Stunde"] },
            { name: "note", kind: "textarea", required: false },
          ],
          notes: ["Stornierung bis 24 Stunden vorher kostenlos."],
          action: "reservation/save",
        }),
      calls,
    );
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten buchen" }));
    expect(await screen.findByText("€ 51,00")).toBeInTheDocument();
    expect(screen.getByText("Ihr Spielguthaben: 120,00 €")).toBeInTheDocument();
    expect(screen.getByText("Spielguthaben, Bar vor Ort")).toBeInTheDocument();
    expect(screen.getByText("1 Stunde, 1,5 Stunden")).toBeInTheDocument();
    expect(screen.getByText("duration (select, Pflicht: 1 Möglichkeiten)")).toBeInTheDocument();
    expect(screen.getByText("note (textarea)")).toBeInTheDocument();
    expect(screen.getByText(/Noch wird nichts abgeschickt/)).toBeInTheDocument();
    expect(calls.filter((c) => c.url.pathname.endsWith("/booking/preview"))).toHaveLength(1);
    await userEvent.click(screen.getByRole("button", { name: "Schließen" }));
    expect(screen.queryByText("€ 51,00")).toBeNull();
  });

  it("says what is missing when the form has no price or credit", async () => {
    open(proposed({ canBook: true }), () =>
      answer(200, { prices: [], payments: [], durations: [], fields: [], notes: [] }),
    );
    await userEvent.click(await screen.findByRole("button", { name: "Bei Padel Ten buchen" }));
    expect(await screen.findAllByText("steht nicht im Formular")).toHaveLength(2);
    expect(screen.getByText("keine Auswahl")).toBeInTheDocument();
  });

  it("tells why Padel Ten did not open the form, and asks again", async () => {
    let n = 0;
    open(proposed({ canBook: true }), () => {
      n++;
      if (n === 1)
        return answer(502, {
          type: "https://padel.burgstaller.me/problems/booking-site",
          title: "x",
          status: 502,
          detail: "Passwort falsch",
        });
      if (n === 2)
        return answer(502, {
          type: "https://padel.burgstaller.me/problems/booking-site",
          title: "x",
          status: 502,
        });
      if (n === 3)
        return answer(409, {
          type: "https://padel.burgstaller.me/problems/court-gone",
          title: "x",
          status: 409,
        });
      if (n === 4)
        return answer(409, {
          type: "https://padel.burgstaller.me/problems/booking-off",
          title: "x",
          status: 409,
        });
      return answer(500, {
        type: "https://padel.burgstaller.me/problems/internal",
        title: "x",
        status: 500,
      });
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
