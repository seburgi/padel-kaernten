import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { describe, expect, it } from "vitest";
import type { Game as G } from "../api/client";
import { ApiError } from "../api/client";
import { answer, serve, type Sent } from "../test/fetch";
import { renderWithQuery } from "../test/render";
import { Game } from "./Game";
import { errorText, owing } from "./games";
import { Owed } from "./Pay";
import { Upcoming } from "./Upcoming";

const p = (email: string, name = "") => ({ email, name });
const seb = p("seb@example.at", "Seb");
const caro = p("caro@example.at", "Caro");
const georg = p("georg@example.at", "Georg");
const guenther = p("guenther@example.at", "Günther");

// Played on the 23rd, booked by Seb; Caro and Georg paid, Günther not.
const played = (over: Partial<G> = {}): G => ({
  id: 5,
  groupId: 1,
  groupName: "Padel Kärnten",
  venueId: "padelten",
  venueName: "Padel Ten Villach",
  court: "Court 2",
  day: "2026-11-23",
  start: 1170,
  minutes: 90,
  players: 4,
  price: { amount: 5100, currency: "EUR" },
  perHead: { amount: 1275, currency: "EUR" },
  state: "booked",
  proposedBy: seb,
  payDue: true,
  lineup: [
    { ...seb, state: "in" },
    { ...caro, state: "in", paid: true },
    { ...georg, state: "in", paid: true },
    { ...guenther, state: "in" },
  ],
  ...over,
});

const group = {
  id: 1,
  name: "Padel Kärnten",
  kind: "private",
  area: "alle",
  how: "member",
  role: "member",
  members: 4,
  requested: false,
  memberList: [seb, caro, georg, guenther].map((m) => ({
    ...m,
    role: "member",
    joinedAt: "2026-10-28T07:00:00Z",
    daysEntered: 1,
  })),
  invitations: [],
  requests: [],
};

function at(path: string, element: React.ReactNode, route: string) {
  return renderWithQuery(
    <Routes>
      <Route path={route} element={element} />
      <Route path="*" element={<p>woanders</p>} />
    </Routes>,
    { at: path },
  );
}

const paidNow = (g: G, email: string, paid: boolean): G => ({
  ...g,
  lineup: g.lineup.map((x) => (x.email === email ? { ...x, paid } : x)),
});

describe("Bezahlen", () => {
  it("says who owes, only once a game asks for it", () => {
    expect(owing(played()).map((x) => x.email)).toEqual([guenther.email]);
    expect(owing(played({ payDue: false }))).toEqual([]);
    expect(errorText(new ApiError(409, "not-due"))).toMatch(/gebucht und vorbei/);
    expect(errorText(new ApiError(409, "not-playing"))).toMatch(/spielt/);
  });

  it("pays whoever booked, when someone in booked for whoever proposed", async () => {
    // Günther proposed it; the app booked it for Seb, who is paid.
    const g = played({ proposedBy: guenther, bookedBy: seb });
    expect(owing(g).map((x) => x.email)).toEqual([guenther.email]);
    serve({
      "GET /api/v1/me": () => answer(200, { email: guenther.email, name: "Günther" }),
      "GET /api/v1/games": () => answer(200, { items: [g] }),
    });
    renderWithQuery(<Owed />);
    expect(await screen.findByText(/^Dein Anteil: .*12,75.* an Seb$/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Ich habe bezahlt" })).toBeInTheDocument();
  });

  it("lets Günther say he paid, on Spielen", async () => {
    const calls: Sent[] = [];
    let g = played();
    serve(
      {
        "GET /api/v1/me": () => answer(200, { email: guenther.email, name: "Günther" }),
        "GET /api/v1/games": () => answer(200, { items: [g] }),
        "PUT /api/v1/games/5/paid": (sent) => {
          const b = sent.body as { email: string; paid: boolean };
          g = paidNow(g, b.email, b.paid);
          return answer(200, g);
        },
      },
      calls,
    );
    renderWithQuery(
      <>
        <Owed />
        <Upcoming />
      </>,
    );
    expect(await screen.findByText(/^Dein Anteil: .*12,75.* an Seb$/)).toBeInTheDocument();
    // Not among the coming games.
    expect(await screen.findByText("Noch kein Spiel, bei dem du dabei bist.")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Ich habe bezahlt" }));
    await waitFor(() => expect(screen.queryByText("Bezahlen")).toBeNull());
    const put = calls.find((c) => c.method === "PUT");
    expect(put?.body).toEqual({ email: guenther.email, paid: true });
    expect(put?.headers.get("Idempotency-Key")).toBeTruthy();
  });

  it("shows Seb who still owes him, and Caro nothing", async () => {
    let me = seb;
    serve({
      "GET /api/v1/me": () => answer(200, me),
      "GET /api/v1/games": () => answer(200, { items: [played()] }),
    });
    const { unmount } = renderWithQuery(<Owed group={1} />);
    expect(await screen.findByText("Noch offen: Günther")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Ich habe bezahlt" })).toBeNull();
    unmount();
    me = caro;
    renderWithQuery(<Owed />);
    await waitFor(() => expect(screen.queryByText("Bezahlen")).toBeNull());
    expect(screen.queryByText(/Noch offen/)).toBeNull();
  });

  it("lists who paid on the game, and Seb ticks off Günther", async () => {
    const calls: Sent[] = [];
    let g = played();
    serve(
      {
        "GET /api/v1/me": () => answer(200, seb),
        "GET /api/v1/games/5": () => answer(200, g),
        "GET /api/v1/groups/1": () => answer(200, group),
        "GET /api/v1/groups/1/availability": () => answer(200, { days: [], members: [] }),
        "PUT /api/v1/games/5/paid": (sent) => {
          const b = sent.body as { email: string; paid: boolean };
          g = paidNow(g, b.email, b.paid);
          return answer(200, g);
        },
      },
      calls,
    );
    at("/games/5", <Game />, "/games/:id");
    expect(await screen.findByText("Gespielt · noch offen: Günther")).toBeInTheDocument();
    const pay = screen.getByRole("region", { name: /Bezahlen/ });
    expect(within(pay).getByText(/Du hast den Platz bezahlt/)).toBeInTheDocument();
    expect(within(pay).getAllByText("✓ Bezahlt")).toHaveLength(2);
    // Over: nothing to answer, book or change.
    expect(screen.queryByRole("button", { name: "Kann doch nicht" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Ändern" })).toBeNull();
    await userEvent.click(within(pay).getByRole("button", { name: "Erhalten" }));
    expect(await screen.findByText("Gespielt · alle haben bezahlt")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "PUT")?.body).toEqual({
      email: guenther.email,
      paid: true,
    });
    await userEvent.click(within(pay).getByRole("button", { name: "Günther: doch nicht bezahlt" }));
    expect(await screen.findByText("Gespielt · noch offen: Günther")).toBeInTheDocument();
  });

  it("gives Günther the button on the game, with his share", async () => {
    serve({
      "GET /api/v1/me": () => answer(200, guenther),
      "GET /api/v1/games/5": () => answer(200, played({ price: undefined, perHead: undefined })),
      "GET /api/v1/groups/1": () => answer(200, group),
      "GET /api/v1/groups/1/availability": () => answer(200, { days: [], members: [] }),
    });
    at("/games/5", <Game />, "/games/:id");
    const pay = await screen.findByRole("region", { name: /Bezahlen/ });
    expect(within(pay).getByText(/Seb hat den Platz bezahlt/)).toBeInTheDocument();
    expect(within(pay).getByRole("button", { name: "Ich habe bezahlt" })).toBeInTheDocument();
    expect(within(pay).getByText("Offen")).toBeInTheDocument();
  });
});
