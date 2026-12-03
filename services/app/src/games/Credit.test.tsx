import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { answer, problem, serve, type Sent } from "../test/fetch";
import { renderWithQuery } from "../test/render";
import { Credit, seenText } from "./Credit";

const credit = {
  venueName: "Padel Ten Villach",
  credit: { amount: 11700, currency: "EUR" },
  before: { amount: 15000, currency: "EUR" },
  seenAt: "2026-12-10T18:02:00Z",
  gameId: 7,
};

describe("Credit", () => {
  it("shows Seb what is left after the latest booking", async () => {
    serve({ "GET /api/v1/booking/credit": () => answer(200, credit) });
    renderWithQuery(<Credit owner />);
    expect(await screen.findByText("Guthaben bei Padel Ten Villach")).toBeTruthy();
    expect(screen.getByText(/117/)).toBeTruthy();
    expect(screen.getByText(/nach der Buchung vom 10\.12\., 19:02, vorher .*150/)).toBeTruthy();
  });

  it("asks nothing for anyone else, and shows nothing before a booking", async () => {
    const calls: Sent[] = [];
    serve({ "GET /api/v1/booking/credit": () => answer(200, credit) }, calls);
    const { unmount } = renderWithQuery(<Credit owner={false} />);
    expect(screen.queryByLabelText("Spielguthaben")).toBeNull();
    expect(calls).toHaveLength(0);
    unmount();
    serve({ "GET /api/v1/booking/credit": () => problem(404, "no-credit") }, calls);
    renderWithQuery(<Credit owner />);
    await new Promise((r) => setTimeout(r, 20));
    expect(calls).toHaveLength(1);
    expect(screen.queryByLabelText("Spielguthaben")).toBeNull();
  });

  it("says when, in Vienna", () => {
    expect(seenText("2026-12-10T05:00:00Z")).toBe("nach der Buchung vom 10.12., 06:00");
  });
});
