import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { Game as G, GameKonto, Konto } from "../api/client";
import { ApiError } from "../api/client";
import { answer, serve, type Sent } from "../test/fetch";
import { renderWithQuery } from "../test/render";
import { GameKontoSection, split, takesPart } from "./GameKonto";
import { KontoPage } from "./Konto";
import { balanceText, euroField, kontoErrorText, kontoNote, parseEuros } from "./konto";

const p = (email: string, name = "") => ({ email, name });
const seb = p("seb@example.at", "Seb");
const anna = p("anna@example.at", "Anna");
const lisa = p("lisa@example.at", "Lisa");

const konto: Konto = {
  coming: [],
  people: [lisa, seb],
  balances: [{ person: seb, amount: { amount: -2475, currency: "EUR" } }],
  entries: [
    {
      id: 3,
      kind: "payment",
      other: seb,
      amount: { amount: 5000, currency: "EUR" },
      by: anna,
      at: "2026-12-11T08:00:00Z",
      rejected: true,
      canReject: false,
      toMe: false,
    },
    {
      id: 1,
      kind: "share",
      other: seb,
      amount: { amount: -825, currency: "EUR" },
      gameId: 7,
      day: "2026-12-10",
      start: 360,
      venueName: "Padel Ten Villach",
      by: p("app", "App"),
      at: "2026-12-10T06:30:00Z",
      rejected: false,
      canReject: false,
      toMe: false,
    },
  ],
};

describe("Konto", () => {
  it("reads euros as people type them", () => {
    expect(parseEuros("12,50")).toBe(1250);
    expect(parseEuros("12.5 €")).toBe(1250);
    expect(parseEuros("50")).toBe(5000);
    expect(parseEuros("0,05")).toBe(5);
    expect(parseEuros("1,234")).toBeNull();
    expect(parseEuros("abc")).toBeNull();
    expect(parseEuros("")).toBeNull();
    expect(euroField(825)).toBe("8,25");
    expect(balanceText(seb, -825)).toMatch(/^Du schuldest Seb .*8,25/);
    expect(balanceText(seb, 300)).toMatch(/^Seb schuldet dir .*3/);
    expect(balanceText(seb, 0)).toBe("Mit Seb ausgeglichen");
    expect(kontoNote(undefined)).toBeUndefined();
    expect(kontoNote([{ amount: { amount: -825 } }, { amount: { amount: 300 } }])).toMatch(
      /^−.*5,25/,
    );
    expect(kontoErrorText(new ApiError(409, "not-together"))).toMatch(/Gruppen/);
    expect(kontoNote([{ amount: { amount: 500 } }])).toMatch(/^\+.*5/);
    expect(kontoNote([{ amount: { amount: 500 } }, { amount: { amount: -500 } }])).toBeUndefined();
    expect(kontoErrorText(new ApiError(403, "not-taking-part"))).toMatch(/dabei/);
    expect(kontoErrorText(new ApiError(403, "not-creditor"))).toMatch(/Geld/);
    expect(kontoErrorText(new ApiError(400, "invalid-konto"))).toMatch(/1000/);
    expect(kontoErrorText(new Error("x"))).toMatch(/nochmal/);
    expect(split(1000, 3)).toEqual([334, 333, 333]);
  });

  it("shows Anna what she owes, and lets her enter a transfer", async () => {
    const calls: Sent[] = [];
    serve(
      {
        "GET /api/v1/konto": () => answer(200, konto),
        "POST /api/v1/konto/payments": () => answer(201, konto.entries[0]),
      },
      calls,
    );
    renderWithQuery(<KontoPage />);
    expect(await screen.findByText(/^Du schuldest Seb .*24,75/)).toBeInTheDocument();
    expect(screen.getByText("Anteil am Spiel Do 10.12., Padel Ten Villach")).toBeInTheDocument();
    expect(screen.getByText(/nicht angekommen/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Überwiesen" }));
    const sheet = await screen.findByRole("dialog");
    const amount = within(sheet).getByLabelText("Betrag in €");
    expect(amount).toHaveValue("24,75");
    await userEvent.clear(amount);
    await userEvent.type(amount, "50");
    await userEvent.click(within(sheet).getByRole("button", { name: "Eintragen" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    const post = calls.find((c) => c.method === "POST");
    expect(post?.body).toEqual({ to: seb.email, amount: 5000 });
    expect(post?.headers.get("Idempotency-Key")).toBeTruthy();
  });

  it("lets Seb say a payment never came", async () => {
    const calls: Sent[] = [];
    const theirs: Konto = {
      coming: [],
      people: [anna],
      balances: [{ person: anna, amount: { amount: -4175, currency: "EUR" } }],
      entries: [
        { ...konto.entries[0]!, other: anna, rejected: false, canReject: true, toMe: true },
      ],
    };
    serve(
      {
        "GET /api/v1/konto": () => answer(200, theirs),
        "POST /api/v1/konto/payments/3/reject": () => answer(200, theirs.entries[0]),
      },
      calls,
    );
    renderWithQuery(<KontoPage />);
    await userEvent.click(await screen.findByRole("button", { name: "Nicht angekommen" }));
    await waitFor(() => expect(calls.some((c) => c.url.pathname.endsWith("/reject"))).toBe(true));
  });

  it("says when there is nothing yet", async () => {
    serve({
      "GET /api/v1/konto": () => answer(200, { balances: [], entries: [], people: [], coming: [] }),
    });
    renderWithQuery(<KontoPage />);
    expect(await screen.findByText(/Noch nichts/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Vorauszahlung/ })).toBeNull();
  });

  it("says what each movement was", async () => {
    const base = konto.entries[0]!;
    serve({
      "GET /api/v1/konto": () =>
        answer(200, {
          ...konto,
          entries: [
            { ...base, id: 11, kind: "expense", note: "Bier", day: "2026-12-10", rejected: false },
            { ...base, id: 12, kind: "expense", note: undefined, rejected: false },
            { ...base, id: 13, kind: "something", rejected: false },
          ],
        }),
    });
    renderWithQuery(<KontoPage />);
    expect(await screen.findByText(/^Bier \(Spiel .*10\.12\./)).toBeInTheDocument();
    expect(screen.getByText("Ausgabe")).toBeInTheDocument();
    expect(screen.getByText("something")).toBeInTheDocument();
  });

  it("says in words which way each movement went, as Seb sees it", async () => {
    const guenther = p("guenther@example.at", "Günther");
    const michi = p("michi@example.at", "Michi");
    serve({
      "GET /api/v1/konto": () =>
        answer(200, {
          coming: [],
          people: [guenther, michi],
          balances: [
            { person: michi, amount: { amount: 1350, currency: "EUR" } },
            { person: guenther, amount: { amount: 0, currency: "EUR" } },
          ],
          entries: [
            {
              id: 4,
              kind: "payment",
              other: guenther,
              amount: { amount: -1350, currency: "EUR" },
              by: seb,
              at: "2026-12-22T19:08:51Z",
              rejected: false,
              canReject: false,
              toMe: true,
            },
            {
              ...konto.entries[1]!,
              id: 3,
              other: michi,
              amount: { amount: 1350, currency: "EUR" },
              toMe: true,
            },
          ],
        }),
    });
    renderWithQuery(<KontoPage />);
    expect(await screen.findByText("Von Günther erhalten")).toBeInTheDocument();
    expect(screen.getByText("von dir eingetragen")).toBeInTheDocument();
    expect(screen.getByText(/Michi schuldet dir das/)).toBeInTheDocument();
    expect(screen.queryByText(/−/)).toBeNull();
    // Even with Günther: nothing to enter beside it.
    const stand = screen.getByRole("list", { name: "Stand" });
    expect(within(stand).getAllByRole("button")).toHaveLength(1);
    expect(within(stand).getByRole("button", { name: "Erhalten" })).toBeInTheDocument();
  });

  it("tells Anna what she paid and what she owes", async () => {
    serve({
      "GET /api/v1/konto": () =>
        answer(200, {
          ...konto,
          entries: [{ ...konto.entries[0]!, rejected: false, note: "Dez" }, konto.entries[1]!],
        }),
    });
    renderWithQuery(<KontoPage />);
    expect(await screen.findByText("An Seb gezahlt: Dez")).toBeInTheDocument();
    expect(screen.getByText("von dir eingetragen")).toBeInTheDocument();
    expect(screen.getByText(/Du schuldest das Seb/)).toBeInTheDocument();
  });

  it("shows Seb what tonight's game will put on the account", async () => {
    const share = (who: typeof anna, cents: number) => ({
      id: 0,
      kind: "coming",
      other: who,
      amount: { amount: cents, currency: "EUR" },
      gameId: 11,
      day: "2026-12-22",
      start: 1110,
      venueName: "Padel Ten Villach",
      by: p("app", "App"),
      at: "2026-12-22T17:30:00Z",
      rejected: false,
      canReject: false,
      toMe: true,
    });
    serve({
      "GET /api/v1/konto": () =>
        answer(200, {
          balances: [],
          entries: [],
          people: [anna, lisa],
          coming: [share(anna, 1350), share(lisa, 1350)],
        }),
    });
    renderWithQuery(<KontoPage />);
    const coming = await screen.findByRole("region", { name: "Kommt nach dem Spiel" });
    expect(
      within(coming).getByRole("link", { name: /22\.12\., Padel Ten Villach/ }),
    ).toHaveAttribute("href", "/games/11");
    expect(within(coming).getByText("Anna schuldet dir dann")).toBeInTheDocument();
    expect(within(coming).getAllByText(/13,50/)).toHaveLength(2);
    expect(screen.queryByText(/Noch nichts/)).toBeNull();
  });

  it("tells Anna what she will owe", async () => {
    serve({
      "GET /api/v1/konto": () =>
        answer(200, {
          ...konto,
          coming: [
            {
              ...konto.entries[0]!,
              id: 0,
              kind: "coming",
              other: seb,
              amount: { amount: -1350, currency: "EUR" },
              gameId: undefined,
              day: undefined,
              venueName: undefined,
            },
          ],
        }),
    });
    renderWithQuery(<KontoPage />);
    expect(await screen.findByText("Du schuldest Seb dann")).toBeInTheDocument();
    const coming = screen.getByRole("region", { name: "Kommt nach dem Spiel" });
    expect(within(coming).getByRole("link", { name: "Spiel" })).toBeInTheDocument();
  });

  it("lets Anna pay Seb ahead, before any game", async () => {
    const calls: Sent[] = [];
    serve(
      {
        "GET /api/v1/konto": () =>
          answer(200, { balances: [], entries: [], people: [lisa, seb], coming: [] }),
        "POST /api/v1/konto/payments": () => answer(201, konto.entries[0]),
      },
      calls,
    );
    renderWithQuery(<KontoPage />);
    await userEvent.click(
      await screen.findByRole("button", { name: "Überweisung oder Vorauszahlung eintragen" }),
    );
    const sheet = await screen.findByRole("dialog");
    await userEvent.selectOptions(within(sheet).getByLabelText("An"), seb.email);
    expect(within(sheet).getByText(/Guthaben/)).toBeInTheDocument();
    await userEvent.type(within(sheet).getByLabelText("Betrag in €"), "50");
    await userEvent.type(within(sheet).getByLabelText(/Notiz/), "Vorauszahlung");
    await userEvent.click(within(sheet).getByRole("button", { name: "Eintragen" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toEqual({
        to: seb.email,
        amount: 5000,
        note: "Vorauszahlung",
      }),
    );
  });
});

const game = (over: Partial<G> = {}): G => ({
  id: 7,
  groupId: 1,
  groupName: "Runde",
  venueId: "padel-ten-villach",
  venueName: "Padel Ten Villach",
  court: "Platz 1",
  day: "2026-12-10",
  start: 360,
  minutes: 90,
  players: 4,
  state: "booked",
  proposedBy: anna,
  bookedBy: seb,
  konto: true,
  over: true,
  lineup: [
    { ...anna, state: "in" },
    { ...seb, state: "in" },
    { ...lisa, state: "out", lateOut: true },
  ],
  ...over,
});

const lines: GameKonto = {
  lines: [
    {
      id: 1,
      kind: "share",
      debtor: anna,
      creditor: seb,
      amount: { amount: 825, currency: "EUR" },
      changed: false,
    },
    {
      id: 2,
      kind: "share",
      debtor: lisa,
      creditor: seb,
      amount: { amount: 0, currency: "EUR" },
      changed: true,
    },
  ],
  expenses: [],
  people: [seb, anna, lisa],
};

describe("A game's Konto", () => {
  it("counts who took part", () => {
    expect(takesPart(game(), lisa.email)).toBe(true);
    expect(takesPart(game(), "x@example.at")).toBe(false);
  });

  it("shows the shares, lets Anna change one and enter drinks", async () => {
    const calls: Sent[] = [];
    serve(
      {
        "GET /api/v1/games/7/konto": () => answer(200, lines),
        "PUT /api/v1/games/7/konto/1": () => answer(200, lines),
        "POST /api/v1/games/7/expenses": () => answer(201, lines),
      },
      calls,
    );
    renderWithQuery(<GameKontoSection g={game()} email={anna.email} over />);
    expect(await screen.findByText("Du an Seb")).toBeInTheDocument();
    expect(screen.getByText(/· geändert/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Du an Seb ändern" }));
    let sheet = await screen.findByRole("dialog");
    const amount = within(sheet).getByLabelText("Betrag in €");
    await userEvent.clear(amount);
    await userEvent.type(amount, "10");
    await userEvent.click(within(sheet).getByRole("button", { name: "Speichern" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ amount: 1000 }),
    );

    await userEvent.click(screen.getByRole("button", { name: "Ausgabe eintragen" }));
    sheet = await screen.findByRole("dialog", { name: "Ausgabe eintragen" });
    await userEvent.type(within(sheet).getByLabelText("Betrag in € (alle zusammen)"), "12");
    await userEvent.click(within(sheet).getByRole("button", { name: "Eintragen" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({
      payer: anna.email,
      note: "Getränke",
      parts: [
        { email: seb.email, amount: 400 },
        { email: lisa.email, amount: 400 },
      ],
    });
  });

  it("lists drinks under who paid, and lets Anna enter one Seb paid for the two of them", async () => {
    const calls: Sent[] = [];
    const withDrinks: GameKonto = {
      ...lines,
      lines: [
        ...lines.lines,
        {
          id: 4,
          kind: "expense",
          debtor: anna,
          creditor: seb,
          amount: { amount: 300, currency: "EUR" },
          changed: false,
          expenseId: 9,
        },
      ],
      expenses: [{ id: 9, payer: seb, note: "Bier", by: seb, at: "2026-12-10T08:00:00Z" }],
    };
    serve(
      {
        "GET /api/v1/games/7/konto": () => answer(200, withDrinks),
        "POST /api/v1/games/7/expenses": () => answer(201, withDrinks),
      },
      calls,
    );
    renderWithQuery(<GameKontoSection g={game()} email={anna.email} over />);
    expect(await screen.findByText("Bier · bezahlt von Seb")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Ausgabe eintragen" }));
    const sheet = await screen.findByRole("dialog", { name: "Ausgabe eintragen" });
    const note = within(sheet).getByLabelText("Wofür");
    await userEvent.clear(note);
    await userEvent.type(note, "Pizza");
    await userEvent.selectOptions(within(sheet).getByLabelText("Bezahlt hat"), seb.email);
    await userEvent.click(within(sheet).getByRole("checkbox", { name: /Lisa/ }));
    await userEvent.type(within(sheet).getByLabelText("Betrag in € (alle zusammen)"), "9");
    await userEvent.click(within(sheet).getByRole("button", { name: "Eintragen" }));
    await waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toEqual({
        payer: seb.email,
        note: "Pizza",
        parts: [{ email: anna.email, amount: 450 }],
      }),
    );
  });

  it("shows nothing before the game is over, or to anyone who did not play", () => {
    serve({});
    const { container, unmount } = renderWithQuery(
      <GameKontoSection g={game({ over: false })} email={anna.email} over={false} />,
    );
    expect(container.textContent).toBe("");
    unmount();
    const other = renderWithQuery(<GameKontoSection g={game()} email="x@example.at" over />);
    expect(other.container.textContent).toBe("");
  });
});
