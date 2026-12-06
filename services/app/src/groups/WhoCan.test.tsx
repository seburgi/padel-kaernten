import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { describe, expect, it } from "vitest";
import { answer, problem, serve } from "../test/fetch";
import { renderWithQuery } from "../test/render";
import {
  blocks,
  overlay,
  ticks,
  WhoCan,
  WhoCanLink,
  WhoCanPage,
  whyLong,
  whyShort,
} from "./WhoCan";

const evening = { from: 18 * 60, to: 21 * 60 };
const members = [
  {
    email: "seb@example.at",
    name: "Seb",
    days: [{ day: "2026-11-04", spans: [{ from: 18 * 60, to: 22 * 60 }], declined: false }],
  },
  {
    email: "anna@example.at",
    name: "Anna",
    days: [{ day: "2026-11-04", spans: [evening], declined: false }],
  },
  {
    email: "markus@example.at",
    name: "",
    days: [{ day: "2026-11-04", spans: [{ from: 19 * 60, to: 21 * 60 }], declined: false }],
  },
  {
    email: "lisa@example.at",
    name: "Lisa",
    days: [
      { day: "2026-11-03", spans: [], declined: true },
      { day: "2026-11-04", spans: [{ from: 19 * 60, to: 20 * 60 }], declined: false },
    ],
  },
  { email: "eva@example.at", name: "Eva", days: [] },
];
const win = { from: "2026-10-31", to: "2026-11-13", members };

describe("overlay and blocks", () => {
  it("counts who can every half hour and joins the same people into blocks", () => {
    const days = overlay(win.from, win.to, members);
    expect(days).toHaveLength(14);
    const wed = days.find((d) => d.day === "2026-11-04")!;
    expect(wed.can[(19 * 60 - 420) / 30]).toEqual(["Seb", "Anna", "markus", "Lisa"]);
    expect(wed.open).toEqual(["Eva"]);
    expect(days.find((d) => d.day === "2026-11-03")!.declined).toEqual(["Lisa"]);
    // Shown from 7 to 22: Seb's last half hour, 21:30 to 22:00, is the last cell.
    expect(wed.can).toHaveLength(30);
    expect(wed.can[29]).toEqual(["Seb"]);
    expect(blocks(wed).map((b) => [b.from, b.to, b.who.length])).toEqual([
      [1080, 1140, 2],
      [1140, 1200, 4],
      [1200, 1260, 3],
      [1260, 1320, 1],
    ]);
  });
});

// 19:00 fits; 19:30 has a hall free that too few drive to.
const fours = {
  takenAt: "2026-11-04T17:00:00Z",
  need: 4,
  halfHours: [
    { day: "2026-11-04", start: 1140, fits: true, venues: [] },
    { day: "2026-11-04", start: 1170, fits: false, why: "venues", venues: ["Padel Villach"] },
  ],
  // No court at 18:00 (two can), 21:30 (one can) and on Thursday at 7:00 (nobody).
  noCourt: [
    { day: "2026-11-04", starts: [1080, 1290] },
    { day: "2026-11-05", starts: [420, 1380] },
  ],
};

describe("why it does not fit", () => {
  const h = (why: string, venues: string[] = []) => ({
    day: "2026-11-04",
    start: 1140,
    fits: false,
    why: why as "short",
    venues,
  });
  it("says it shortly and in a sentence", () => {
    expect(whyShort(h("short"), "alle")).toBe("Zu viert zu kurz");
    expect(whyShort(h("area"), "halle")).toBe("Nur draußen frei");
    expect(whyShort(h("area"), "freiluft")).toBe("Nur in der Halle frei");
    expect(whyShort(h("none"), "alle")).toBe("Kein Platz frei");
    expect(whyLong(h("area", ["Wörthersee", "Velden", "Krumpendorf"]), "halle")).toBe(
      "In der Halle ist kein Platz frei, draußen schon: Wörthersee, Velden und Krumpendorf. Ihr spielt nur in der Halle.",
    );
    expect(whyLong(h("area", ["Halle"]), "freiluft")).toMatch(/^Draußen ist kein Platz frei/);
    expect(whyLong(h("none", ["Moosburg"]), "alle")).toMatch(
      /Moosburg nimmt für diesen Tag noch keine Buchungen an/,
    );
    expect(whyLong(h("none", ["A", "B"]), "alle")).toMatch(/A und B nehmen/);
    expect(whyLong(h("none"), "alle")).toBe("Keine Anlage hat dann einen frei.");
    expect(whyLong(h("short"), "alle")).toMatch(/nicht eine ganze Stunde/);
  });
});

describe("WhoCan", () => {
  it("marks where four can without a court red and says why", async () => {
    serve({
      "GET /api/v1/groups/1/availability": () => answer(200, win),
      "GET /api/v1/groups/1/fours": () => answer(200, fours),
    });
    renderWithQuery(<WhoCan group={1} area="halle" />);
    const days = await screen.findAllByRole("button", {
      name: "Mi 4.11.: bis zu 4 von 5, teils ohne passenden Platz",
    });
    const cells = days[0]!.querySelectorAll("span.grid > span");
    expect(cells[(19 * 60 - 420) / 30]).not.toHaveAttribute("data-miss");
    expect(cells[(19 * 60 + 30 - 420) / 30]).toHaveAttribute("data-miss", "true");
    fireEvent.mouseEnter(cells[(19 * 60 + 30 - 420) / 30]!);
    expect(screen.getByRole("tooltip")).toHaveTextContent("Zu wenige fahren hin");
    expect(screen.getByText("4+, kein passender Platz")).toBeInTheDocument();
    expect(screen.getByText("kein Platz frei")).toBeInTheDocument();

    // However many can, a half hour without a court is tinted.
    expect(cells[(18 * 60 - 420) / 30]).toHaveAttribute("data-closed", "true");
    expect(cells[(21 * 60 + 30 - 420) / 30]).toHaveAttribute("data-closed", "true");
    expect(cells[(18 * 60 + 30 - 420) / 30]).not.toHaveAttribute("data-closed");
    expect(cells[(19 * 60 + 30 - 420) / 30]).not.toHaveAttribute("data-closed");
    fireEvent.mouseEnter(cells[(18 * 60 - 420) / 30]!);
    expect(screen.getByRole("tooltip")).toHaveTextContent("2 von 5: Seb, AnnaKein Platz frei");
    const thu = screen.getAllByRole("button", { name: /^Do 5\.11\./ })[0]!;
    expect(thu.querySelectorAll("span.grid > span")[0]).toHaveAttribute("data-closed", "true");

    await userEvent.click(days[1]!);
    const sheet = screen.getByRole("dialog", { name: "Mi 4.11." });
    expect(sheet).toHaveTextContent("19:00–19:304Seb, Anna, markus, LisaPlatz frei");
    expect(sheet).toHaveTextContent(
      "19:30–20:004Seb, Anna, markus, LisaZu wenige fahren hin. Frei wäre ein Platz in Padel Villach",
    );
    expect(sheet).toHaveTextContent("18:00–18:302Seb, AnnaKein Platz frei.18:30–19:00");
    expect(within(sheet).getByRole("link", { name: "Wann passt es?" })).toHaveAttribute(
      "href",
      "/groups/1/fits",
    );
  });

  it("names who can on hover and opens a day with its blocks", async () => {
    serve({ "GET /api/v1/groups/1/availability": () => answer(200, win) });
    renderWithQuery(<WhoCan group={1} />);
    const days = await screen.findAllByRole("button", { name: "Mi 4.11.: bis zu 4 von 5" });
    expect(days).toHaveLength(2); // wide and phone

    const cells = days[0]!.querySelectorAll("span.grid > span");
    fireEvent.mouseEnter(cells[(19 * 60 - 420) / 30]!);
    expect(screen.getByRole("tooltip")).toHaveTextContent(
      "Mi 4.11. · 19:00–19:304 von 5: Seb, Anna, markus, Lisa",
    );

    await userEvent.click(days[1]!);
    const sheet = screen.getByRole("dialog", { name: "Mi 4.11." });
    expect(within(sheet).getByText("Seb, Anna, markus, Lisa")).toBeInTheDocument();
    expect(sheet).toHaveTextContent("Noch offen: Eva");
    await userEvent.click(within(sheet).getByRole("button", { name: "Schließen" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("says when nobody entered a time, and when it cannot load", async () => {
    serve({
      "GET /api/v1/groups/1/availability": () =>
        answer(200, { ...win, members: [{ ...members[4]! }] }),
      "GET /api/v1/groups/2/availability": () => problem(500, "internal"),
    });
    renderWithQuery(<WhoCan group={1} />);
    expect(await screen.findByText(/Noch hat niemand Zeiten eingetragen/)).toBeInTheDocument();
    renderWithQuery(<WhoCan group={2} />);
    expect(await screen.findByRole("alert")).toHaveTextContent("konnte nicht geladen werden");
  });
});

describe("the hours shown", () => {
  it("cuts the day to the person's own hours", () => {
    const wed = overlay(win.from, win.to, members, [], [], { from: 17 * 60, to: 24 * 60 }).find(
      (d) => d.day === "2026-11-04",
    )!;
    expect(wed.first).toBe(1020);
    expect(wed.can).toHaveLength(14);
    expect(wed.can[(19 * 60 - 1020) / 30]).toEqual(["Seb", "Anna", "markus", "Lisa"]);
    expect(blocks(wed)[0]).toMatchObject({ from: 1080, to: 1140 });
  });

  it("labels a handful of hours", () => {
    expect(ticks({ from: 420, to: 1320 })).toEqual([7, 10, 13, 16, 19, 22]);
    expect(ticks({ from: 1020, to: 1440 })).toEqual([17, 19, 21, 23]);
    expect(ticks({ from: 1050, to: 1260 })).toEqual([18, 19, 20, 21]);
  });

  it("scrolls sideways on a phone when more days than 14 come", async () => {
    serve({
      "GET /api/v1/groups/1/availability": () => answer(200, { ...win, to: "2026-11-27" }),
    });
    renderWithQuery(<WhoCan group={1} />);
    expect(await screen.findAllByRole("button", { name: /^Fr 27\.11\./ })).toHaveLength(2);
    expect(document.querySelector("[data-scroll]")).toHaveClass("overflow-x-auto");
  });
});

describe("WhoCanPage", () => {
  const group = (how: string) => ({
    id: 1,
    name: "Runde",
    kind: "private",
    area: "halle",
    how,
    role: "member",
    members: 5,
    requested: false,
    memberList: [],
    invitations: [],
    requests: [],
  });
  const page = () =>
    renderWithQuery(
      <Routes>
        <Route path="/groups/:id/who-can" element={<WhoCanPage />} />
      </Routes>,
      { at: "/groups/1/who-can" },
    );

  it("is its own page under the group, linked from the group's page", async () => {
    serve({
      "GET /api/v1/me": () =>
        answer(200, { email: "seb@example.at", name: "Seb", canInvite: true }),
      "GET /api/v1/groups/1": () => answer(200, group("member")),
      "GET /api/v1/groups/1/availability": () => answer(200, win),
      "GET /api/v1/groups/1/fours": () => answer(200, fours),
    });
    page();
    expect(await screen.findByRole("heading", { name: "Wer kann wann" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Runde" })).toHaveAttribute("href", "/groups/1");
    expect(
      await screen.findAllByRole("button", { name: /Mi 4\.11\.: bis zu 4 von 5/ }),
    ).toHaveLength(2);

    renderWithQuery(<WhoCanLink group={1} />);
    expect(screen.getByRole("link", { name: /Wer kann wann/ })).toHaveAttribute(
      "href",
      "/groups/1/who-can",
    );
  });

  it("shows only the hours someone chose, and keeps a new choice", async () => {
    const sent: unknown[] = [];
    let hours = { from: 17 * 60, to: 22 * 60 };
    serve({
      "GET /api/v1/me": () =>
        answer(200, { email: "seb@example.at", name: "Seb", canInvite: true, whoCanHours: hours }),
      "PUT /api/v1/me/who-can-hours": (body) => {
        sent.push(body.body);
        hours = body.body as typeof hours;
        return answer(200, {
          email: "seb@example.at",
          name: "Seb",
          canInvite: true,
          whoCanHours: hours,
        });
      },
      "GET /api/v1/groups/1": () => answer(200, group("member")),
      "GET /api/v1/groups/1/availability": () => answer(200, win),
      "GET /api/v1/groups/1/fours": () => answer(200, fours),
    });
    page();
    const day = (await screen.findAllByRole("button", { name: /Mi 4\.11\./ }))[1]!;
    // 17:00 to 22:00 is ten half hours.
    expect(day.children).toHaveLength(10);

    await userEvent.click(screen.getByRole("button", { name: "Uhrzeit" }));
    const sheet = await screen.findByRole("dialog");
    expect(within(sheet).getByLabelText("Von")).toHaveValue("1020");
    await userEvent.selectOptions(within(sheet).getByLabelText("Bis"), "1440");
    await userEvent.click(within(sheet).getByRole("button", { name: "Speichern" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(sent).toEqual([{ from: 1020, to: 1440 }]);
    expect(screen.getAllByRole("button", { name: /Mi 4\.11\./ })[1]!.children).toHaveLength(14);
  });

  it("goes back to 7 to 22, and a later From pushes Bis along", async () => {
    serve({
      "GET /api/v1/me": () =>
        answer(200, {
          email: "seb@example.at",
          name: "Seb",
          canInvite: true,
          whoCanHours: { from: 420, to: 1320 },
        }),
      "PUT /api/v1/me/who-can-hours": () => problem(400, "invalid-hours"),
      "GET /api/v1/groups/1": () => answer(200, group("member")),
      "GET /api/v1/groups/1/availability": () => answer(200, win),
    });
    page();
    await userEvent.click(await screen.findByRole("button", { name: "Uhrzeit" }));
    const sheet = await screen.findByRole("dialog");
    await userEvent.selectOptions(within(sheet).getByLabelText("Von"), "1260");
    expect(within(sheet).getByLabelText("Bis")).toHaveValue("1380");
    await userEvent.click(within(sheet).getByRole("button", { name: "7 bis 22 Uhr" }));
    expect(within(sheet).getByLabelText("Von")).toHaveValue("420");
    expect(within(sheet).getByLabelText("Bis")).toHaveValue("1320");
    await userEvent.click(within(sheet).getByRole("button", { name: "Speichern" }));
    expect(await within(sheet).findByRole("alert")).toHaveTextContent("nicht geklappt");
  });

  it("is only for members", async () => {
    serve({
      "GET /api/v1/me": () => answer(200, { email: "eva@example.at", name: "", canInvite: false }),
      "GET /api/v1/groups/1": () => answer(200, group("open")),
    });
    page();
    expect(await screen.findByText(/sieht nur, wer in der Gruppe ist/)).toBeInTheDocument();
  });
});
