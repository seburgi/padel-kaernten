// Wer kann wann, a group's own page (/groups/:id/who-can; Seb, 2026-11-04,
// feedback #73; first on the group's page, 2026-10-31, feedback #68): the
// next four weeks (28 days), every half hour from 7 to 22 (times entered outside are
// left out), the darker the more members can. Where four or more can, the
// cell says whether a game fits: a dot when a court of the group's area is
// free, red when none suits, and the day's sheet says why (GET
// /groups/{id}/fours). Every half hour with no court of the area free,
// however many can, is tinted a light red (Seb, 2026-12-04, feedback #78),
// so the open times stand out. It scales with the group, where a row per member
// would not. Wide, the days are rows and a hover names who can; on a phone
// the grid turns, days side by side and the time running down, and a tap on
// a day opens it in the sheet as blocks of time with their names; more days
// than fit scroll sideways, the hours staying put. Members only (GET
// /groups/{id}/availability).
//
// The hours shown are each person's own, set once under "Uhrzeit" and kept
// with them (PUT /me/who-can-hours; Seb, 2026-12-06): 7 to 22 until then,
// 17 to 24 for someone who never plays before five.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type MouseEvent } from "react";
import { Link } from "react-router";
import {
  api,
  call,
  useWriteKey,
  type AvailabilityDay,
  type FourHalfHour,
  type NoCourtDay,
} from "../api/client";
import { Sheet } from "@burgstaller/web/sheet";
import { card, field, link, primary, quiet } from "../ui";
import { GroupFrame } from "./Group";
import { useMe } from "./groups";
import { PageHead } from "../PageHead";

const STEP = 30;
/** What everyone sees until they choose: 7 to 22. */
export const HOURS: Hours = { from: 7 * 60, to: 22 * 60 };
/** What may be chosen: the grid of Wann kann ich?, at least two hours. */
const EARLIEST = 6 * 60;
const LATEST = 24 * 60;
const SHORTEST = 2 * 60;

export type Hours = { from: number; to: number };
const WEEKDAYS = ["So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"];
const FOUR = 4;

type Member = { email: string; name: string; days: AvailabilityDay[] };

/** "Mi 4.11." */
export function dayLabel(day: string): string {
  const d = new Date(`${day}T12:00:00Z`);
  return `${WEEKDAYS[d.getUTCDay()]} ${d.getUTCDate()}.${d.getUTCMonth() + 1}.`;
}

const weekend = (day: string) => [0, 6].includes(new Date(`${day}T12:00:00Z`).getUTCDay());

/** 1110 is "18:30". */
export function clock(min: number): string {
  return `${Math.floor(min / 60)}:${String(min % 60).padStart(2, "0")}`;
}

const shown = (m: { email: string; name: string }) => m.name || m.email.split("@")[0]!;

/** "A", "A und B", "A, B und C". */
function and(names: string[]): string {
  return names.length < 2
    ? (names[0] ?? "")
    : `${names.slice(0, -1).join(", ")} und ${names[names.length - 1]}`;
}

/** Each day from from to to, both included, as YYYY-MM-DD. */
function daysBetween(from: string, to: string): string[] {
  const out: string[] = [];
  for (let d = new Date(`${from}T12:00:00Z`); ; d.setUTCDate(d.getUTCDate() + 1)) {
    const day = d.toISOString().slice(0, 10);
    if (day > to) return out;
    out.push(day);
  }
}

export type Day = {
  day: string;
  /** The first half hour shown, minutes after midnight. */
  first: number;
  /** Who can, per half hour from first. */
  can: string[][];
  /** Where four can: whether a game fits, and why not; per half hour. */
  four: (FourHalfHour | undefined)[];
  /** No court of the area is free, per half hour. */
  closed: boolean[];
  declined: string[];
  open: string[];
};

/** The window as days, each with who can in every half hour, and what the
 * fours say about it. */
export function overlay(
  from: string,
  to: string,
  members: Member[],
  fours: FourHalfHour[] = [],
  noCourt: NoCourtDay[] = [],
  hours: Hours = HOURS,
): Day[] {
  const FIRST = hours.from;
  const SLOTS = (hours.to - hours.from) / STEP;
  return daysBetween(from, to).map((day) => {
    const out: Day = {
      day,
      first: FIRST,
      can: Array.from({ length: SLOTS }, () => []),
      four: Array.from({ length: SLOTS }, () => undefined),
      closed: Array.from({ length: SLOTS }, () => false),
      declined: [],
      open: [],
    };
    for (const m of members) {
      const d = m.days.find((x) => x.day === day);
      if (!d) out.open.push(shown(m));
      else if (d.declined) out.declined.push(shown(m));
      for (const s of d?.spans ?? [])
        for (let t = s.from; t < s.to; t += STEP) out.can[(t - FIRST) / STEP]?.push(shown(m));
    }
    for (const h of fours) {
      const i = (h.start - FIRST) / STEP;
      if (h.day === day && i >= 0 && i < SLOTS) out.four[i] = h;
    }
    for (const t of noCourt.find((c) => c.day === day)?.starts ?? []) {
      const i = (t - FIRST) / STEP;
      if (i >= 0 && i < SLOTS) out.closed[i] = true;
    }
    return out;
  });
}

/** What a half hour with four says: "fits", why not, or "" when unknown. */
const verdict = (h?: FourHalfHour) =>
  !h ? "" : h.fits ? "fits" : `${h.why ?? ""}:${h.venues.join(",")}`;

export type Block = {
  from: number;
  to: number;
  who: string[];
  four?: FourHalfHour;
  closed: boolean;
};

/** One day as blocks of time where the same people can, with the same
 * verdict on a game. */
export function blocks(d: Day): Block[] {
  const out: Block[] = [];
  d.can.forEach((who, i) => {
    const from = d.first + i * STEP;
    const four = d.four[i];
    const closed = d.closed[i]!;
    const last = out[out.length - 1];
    if (
      last &&
      last.to === from &&
      last.who.join() === who.join() &&
      verdict(last.four) === verdict(four) &&
      last.closed === closed
    )
      last.to = from + STEP;
    else out.push({ from, to: from + STEP, who, four, closed });
  });
  return out.filter((b) => b.who.length > 0);
}

/** The short word on why no game fits. */
export function whyShort(h: FourHalfHour, area: string): string {
  switch (h.why) {
    case "short":
      return "Zu viert zu kurz";
    case "venues":
      return "Zu wenige fahren hin";
    case "area":
      return area === "freiluft" ? "Nur in der Halle frei" : "Nur draußen frei";
    default:
      return "Kein Platz frei";
  }
}

/** Why no game fits, in a sentence or two. */
export function whyLong(h: FourHalfHour, area: string): string {
  const v = and(h.venues);
  switch (h.why) {
    case "short":
      return "Vier können hier nicht eine ganze Stunde lang am Stück, und kürzer geht kein Spiel.";
    case "venues":
      return `Frei wäre ein Platz in ${v}, aber dorthin fahren keine vier von denen, die können. Wohin jemand fährt, steht unter Deine Plätze.`;
    case "area":
      return area === "freiluft"
        ? `Draußen ist kein Platz frei, in der Halle schon: ${v}. Ihr spielt nur draußen.`
        : `In der Halle ist kein Platz frei, draußen schon: ${v}. Ihr spielt nur in der Halle.`;
    default:
      return h.venues.length === 0
        ? "Keine Anlage hat dann einen frei."
        : `Keine Anlage hat dann einen frei, und ${v} ${h.venues.length === 1 ? "nimmt" : "nehmen"} für diesen Tag noch keine Buchungen an.`;
  }
}

/** The cell's colour: the accent, stronger the more can; red where four
 * can but no game fits; a light red under it where no court is free. */
function shade(n: number, miss = false, closed = false): string | undefined {
  if (miss) return "color-mix(in srgb, var(--color-danger) 70%, var(--color-sunken))";
  const pct = n === 0 ? 0 : n < FOUR ? [0, 22, 38, 54][n]! : Math.min(100, 72 + (n - FOUR) * 7);
  const base = closed
    ? "color-mix(in srgb, var(--color-danger) 22%, var(--color-sunken))"
    : "var(--color-sunken)";
  if (pct === 0) return closed ? base : undefined;
  return `color-mix(in srgb, var(--color-accent) ${pct}%, ${base})`;
}

/** The phone grid's columns: the hours, then the days, each at least so
 * wide that 14 fit a phone; more scroll. */
const columns = (n: number) => `1.875rem repeat(${n},minmax(1.25rem,1fr))`;

/** A dot where four can and a game fits; without the fours (still loading,
 * or none), any four get one, as before. */
function Cell({
  n,
  four,
  closed,
  known,
  onEnter,
}: {
  n: number;
  four?: FourHalfHour;
  closed: boolean;
  known: boolean;
  onEnter?: (e: MouseEvent<HTMLElement>) => void;
}) {
  const miss = n >= FOUR && four !== undefined && !four.fits;
  const dot = n >= FOUR && (known ? four?.fits === true : true);
  return (
    <span
      className="relative block rounded-[2px] bg-sunken"
      style={{ background: shade(n, miss, closed) }}
      data-miss={miss || undefined}
      data-closed={(closed && !miss) || undefined}
      onMouseEnter={onEnter}
    >
      {dot && (
        <span className="absolute top-1/2 left-1/2 size-1 -translate-1/2 rounded-full bg-card" />
      )}
    </span>
  );
}

type Hover = { d: Day; i: number; x: number; y: number };

/** The hours to label on the time axis: every one, two or three hours,
 * so that a handful stand there; the last one only on the wide grid. */
export function ticks(h: Hours): number[] {
  const span = (h.to - h.from) / 60;
  const every = span > 9 ? 3 : span > 4 ? 2 : 1;
  const out: number[] = [];
  for (let t = Math.ceil(h.from / 60); t * 60 <= h.to; t += every) out.push(t);
  return out;
}

/** "Uhrzeit": the hours this person sees, chosen once and kept. */
function HoursButton({ hours }: { hours: Hours }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button type="button" className={link} onClick={() => setOpen(true)}>
        Uhrzeit
      </button>
      {open && (
        <Sheet label="Uhrzeit" wide="float" onClose={() => setOpen(false)}>
          <HoursForm hours={hours} onDone={() => setOpen(false)} />
        </Sheet>
      )}
    </>
  );
}

const choices = (from: number, to: number) => {
  const out: number[] = [];
  for (let t = from; t <= to; t += 60) out.push(t);
  return out;
};

function HoursForm({ hours, onDone }: { hours: Hours; onDone: () => void }) {
  const client = useQueryClient();
  const key = useWriteKey();
  const [from, setFrom] = useState(hours.from);
  const [to, setTo] = useState(hours.to);
  const save = useMutation({
    mutationFn: (h: Hours) =>
      call(
        api.PUT("/api/v1/me/who-can-hours", {
          params: { header: { "Idempotency-Key": key(h) } },
          body: h,
        }),
      ),
    onSuccess: (me) => {
      client.setQueryData(["me"], me);
      onDone();
    },
  });
  const pick = (label: string, value: number, set: (v: number) => void, list: number[]) => (
    <label className="block">
      <span className="mb-1 block text-sm font-semibold">{label}</span>
      <select
        className={`${field} w-full`}
        value={value}
        onChange={(e) => set(Number(e.target.value))}
      >
        {list.map((t) => (
          <option key={t} value={t}>
            {clock(t)}
          </option>
        ))}
      </select>
    </label>
  );
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate({ from, to });
      }}
    >
      <h3 className="text-lg font-semibold">Welche Uhrzeit du siehst</h3>
      <p className="mt-1 text-sm text-ink-muted">
        Wer kann wann zeigt dir nur diese Stunden, in jeder Gruppe und bis du es wieder änderst. Die
        anderen sehen weiter ihre eigenen.
      </p>
      <div className="mt-3 grid grid-cols-2 gap-3">
        {pick(
          "Von",
          from,
          (v) => {
            setFrom(v);
            if (to - v < SHORTEST) setTo(Math.min(LATEST, v + SHORTEST));
          },
          choices(EARLIEST, LATEST - SHORTEST),
        )}
        {pick("Bis", to, setTo, choices(from + SHORTEST, LATEST))}
      </div>
      {save.isError && (
        <p className="mt-2 text-sm text-danger-text" role="alert">
          Das hat nicht geklappt. Versuch es nochmal.
        </p>
      )}
      <div className="mt-4 grid grid-cols-2 gap-3">
        <button
          type="button"
          className={quiet}
          onClick={() => {
            setFrom(HOURS.from);
            setTo(HOURS.to);
          }}
        >
          7 bis 22 Uhr
        </button>
        <button type="submit" className={primary} disabled={save.isPending}>
          Speichern
        </button>
      </div>
    </form>
  );
}

/** The page: the grid with the group's name above it. */
export function WhoCanPage() {
  const me = useMe();
  const hours = me.data?.whoCanHours ?? HOURS;
  return (
    <GroupFrame>
      {(g) =>
        g.how !== "member" ? (
          <main>
            <PageHead title="Wer kann wann">
              Wer wann kann, sieht nur, wer in der Gruppe ist.
            </PageHead>
            <Link to={`/groups/${g.id}`} className={quiet}>
              Zur Gruppe
            </Link>
          </main>
        ) : (
          <main>
            <PageHead
              title="Wer kann wann"
              back={{ to: `/groups/${g.id}`, label: g.name }}
              action={<HoursButton hours={hours} />}
            >
              Die nächsten vier Wochen der ganzen Gruppe. Ein Punkt heißt: vier können, und ein
              Platz ist frei. Rot heißt: vier können, aber kein passender Platz. Leicht rot
              hinterlegt: da ist gar kein Platz frei.{" "}
              <span className="md:hidden">Tipp einen Tag an, dann steht da, warum.</span>
              <span className="max-md:hidden">Klick einen Tag an, dann steht da, warum.</span>
            </PageHead>
            <WhoCan group={g.id} area={g.area} hours={hours} />
          </main>
        )
      }
    </GroupFrame>
  );
}

/** On the group's page: the way to Wer kann wann. */
export function WhoCanLink({ group }: { group: number }) {
  return (
    <Link
      to={`/groups/${group}/who-can`}
      className={`${card} mb-6 flex items-center justify-between gap-3 p-4 hover:bg-hover`}
    >
      <span className="min-w-0">
        <span className="block font-semibold">Wer kann wann</span>
        <span className="block text-sm text-ink-muted">
          Die nächsten vier Wochen auf einen Blick, und warum es wann nicht passt
        </span>
      </span>
      <span aria-hidden="true" className="text-xl text-ink-muted">
        ›
      </span>
    </Link>
  );
}

export function WhoCan({
  group,
  area = "alle",
  hours = HOURS,
}: {
  group: number;
  area?: string;
  /** The hours shown: the person's own. */
  hours?: Hours;
}) {
  const FIRST = hours.from;
  const LAST = hours.to;
  const slots = (LAST - FIRST) / STEP;
  const marks = ticks(hours);
  const q = useQuery({
    queryKey: ["group-availability", group],
    queryFn: () =>
      call(
        api.GET("/api/v1/groups/{groupId}/availability", {
          params: { path: { groupId: group } },
        }),
      ),
    retry: false,
  });
  // Where four can, whether a court suits; the grid shows without it.
  const fours = useQuery({
    queryKey: ["fours", group],
    queryFn: () =>
      call(api.GET("/api/v1/groups/{groupId}/fours", { params: { path: { groupId: group } } })),
    retry: false,
  });
  const [hover, setHover] = useState<Hover | null>(null);
  const [open, setOpen] = useState<Day | null>(null);

  const known = fours.isSuccess;
  const days = q.data
    ? overlay(
        q.data.from,
        q.data.to,
        q.data.members,
        fours.data?.halfHours,
        fours.data?.noCourt,
        hours,
      )
    : [];
  const at = (h: number) => `${((h * 60 - FIRST) / (LAST - FIRST)) * 100}%`;
  const total = q.data?.members.length ?? 0;
  // Nobody at all, not only in these hours.
  const nobody = !q.data?.members.some((m) => m.days.some((d) => d.spans.length > 0));
  const best = (d: Day) => Math.max(...d.can.map((w) => w.length));
  const misses = (d: Day) =>
    d.can.some((w, i) => w.length >= FOUR && d.four[i] && !d.four[i]!.fits);
  const dayName = (d: Day) =>
    `${dayLabel(d.day)}: bis zu ${best(d)} von ${total}${misses(d) ? ", teils ohne passenden Platz" : ""}`;
  const enter = (d: Day, i: number) => (e: MouseEvent<HTMLElement>) => {
    const box = e.currentTarget.closest("[data-grid]")!.getBoundingClientRect();
    const cell = e.currentTarget.getBoundingClientRect();
    setHover({ d, i, x: cell.left - box.left + cell.width / 2, y: cell.top - box.top });
  };
  const hoverFour = hover && hover.d.can[hover.i]!.length >= FOUR ? hover.d.four[hover.i] : null;

  return (
    <section className="mb-6" aria-label="Wer kann wann">
      {q.isPending && (
        <div
          aria-busy="true"
          aria-label="Lädt"
          className="h-40 animate-skeleton rounded-2xl border border-line bg-sunken"
        />
      )}
      {q.isError && (
        <p className="text-sm text-ink-muted" role="alert">
          Wer wann kann, konnte nicht geladen werden.
        </p>
      )}
      {q.data && nobody && (
        <p className="text-sm text-ink-muted">
          Noch hat niemand Zeiten eingetragen.{" "}
          <Link to="/availability" className={link}>
            Wann kann ich?
          </Link>
        </p>
      )}
      {q.data && !nobody && (
        <>
          {/* Wide: a day per row, hover for who. */}
          <div
            className={`${card} relative p-3 max-md:hidden`}
            data-grid
            onMouseLeave={() => setHover(null)}
          >
            <div className="mb-1 grid grid-cols-[4.5rem_1fr] gap-3 font-mono text-[10px] text-ink-faint">
              <span />
              <span className="relative h-3.5">
                {marks.map((h) => (
                  <span
                    key={h}
                    className={`absolute ${h * 60 === LAST ? "-translate-x-full" : h * 60 === FIRST ? "" : "-translate-x-1/2"}`}
                    style={{ left: at(h) }}
                  >
                    {h}
                  </span>
                ))}
              </span>
            </div>
            <div className="space-y-[3px]">
              {days.map((d) => (
                <button
                  key={d.day}
                  type="button"
                  className="grid w-full grid-cols-[4.5rem_1fr] items-center gap-3 rounded-sm text-left hover:bg-hover"
                  aria-label={dayName(d)}
                  onClick={() => setOpen(d)}
                >
                  <span
                    className={`font-mono text-xs ${weekend(d.day) ? "text-ink-muted" : "text-ink-secondary"}`}
                  >
                    {dayLabel(d.day)}
                  </span>
                  <span
                    className="grid h-[18px] gap-px"
                    style={{ gridTemplateColumns: `repeat(${slots},minmax(0,1fr))` }}
                  >
                    {d.can.map((w, i) => (
                      <Cell
                        key={i}
                        n={w.length}
                        four={d.four[i]}
                        closed={d.closed[i]!}
                        known={known}
                        onEnter={enter(d, i)}
                      />
                    ))}
                  </span>
                </button>
              ))}
            </div>
            {hover && (
              <div
                role="tooltip"
                className="pointer-events-none absolute z-10 w-max max-w-64 -translate-x-1/2 -translate-y-full rounded-lg bg-ink px-3 py-2 text-[13px] text-ink-inverse shadow-lg"
                style={{ left: hover.x, top: hover.y - 6 }}
              >
                <div className="font-semibold">
                  {dayLabel(hover.d.day)} · {clock(FIRST + hover.i * STEP)}–
                  {clock(FIRST + (hover.i + 1) * STEP)}
                </div>
                <div>
                  {hover.d.can[hover.i]!.length} von {total}
                  {hover.d.can[hover.i]!.length > 0 && `: ${hover.d.can[hover.i]!.join(", ")}`}
                </div>
                {hoverFour ? (
                  <div className="font-semibold">
                    {hoverFour.fits ? "Platz frei" : whyShort(hoverFour, area)}
                  </div>
                ) : (
                  hover.d.closed[hover.i] && <div className="font-semibold">Kein Platz frei</div>
                )}
              </div>
            )}
          </div>

          {/* Phone: the days side by side, the time running down; more
              days than fit scroll sideways under the hours. */}
          <div className={`${card} overflow-x-auto py-2.5 pr-2.5 md:hidden`} data-scroll>
            <div
              className="mb-1 grid gap-0.5 text-center font-mono text-[10px] leading-tight text-ink-muted"
              style={{ gridTemplateColumns: columns(days.length) }}
            >
              <span className="sticky left-0 z-10 bg-card pl-2.5 shadow-[2px_0_0_var(--color-card)]" />
              {days.map((d) => (
                <span key={d.day}>
                  {dayLabel(d.day).slice(0, 2)}
                  <b className="block font-medium text-ink-secondary">
                    {Number(d.day.slice(8, 10))}
                  </b>
                </span>
              ))}
            </div>
            <div className="grid gap-0.5" style={{ gridTemplateColumns: columns(days.length) }}>
              <span className="sticky left-0 z-10 bg-card pl-2.5 shadow-[2px_0_0_var(--color-card)] font-mono text-[9.5px] text-ink-faint">
                {marks
                  .filter((h) => h * 60 < LAST)
                  .map((h) => (
                    <span key={h} className="absolute right-0.5" style={{ top: at(h) }}>
                      {h}
                    </span>
                  ))}
              </span>
              {days.map((d) => (
                <button
                  key={d.day}
                  type="button"
                  className="grid gap-px rounded-sm"
                  style={{ gridTemplateRows: `repeat(${slots},12px)` }}
                  aria-label={dayName(d)}
                  onClick={() => setOpen(d)}
                >
                  {d.can.map((w, i) => (
                    <Cell
                      key={i}
                      n={w.length}
                      four={d.four[i]}
                      closed={d.closed[i]!}
                      known={known}
                    />
                  ))}
                </button>
              ))}
            </div>
          </div>

          <div className="mt-2 flex flex-wrap items-center gap-x-1 gap-y-1.5 text-xs text-ink-muted">
            Können:
            {[1, 2, 3].map((n) => (
              <span key={n} className="inline-flex items-center gap-1 pl-1.5">
                <span
                  className="inline-block h-2.5 w-3.5 rounded-[2px]"
                  style={{ background: shade(n) }}
                />
                {n}
              </span>
            ))}
            <span className="inline-flex items-center gap-1 pl-1.5">
              <span
                className="relative inline-block h-2.5 w-3.5 rounded-[2px]"
                style={{ background: shade(FOUR) }}
              >
                <span className="absolute top-1/2 left-1/2 size-1 -translate-1/2 rounded-full bg-card" />
              </span>
              4+, Platz frei
            </span>
            {known && (
              <span className="inline-flex items-center gap-1 pl-1.5">
                <span
                  className="inline-block h-2.5 w-3.5 rounded-[2px]"
                  style={{ background: shade(FOUR, true) }}
                />
                4+, kein passender Platz
              </span>
            )}
            {known && (
              <span className="inline-flex items-center gap-1 pl-1.5">
                <span
                  className="inline-block h-2.5 w-3.5 rounded-[2px]"
                  style={{ background: shade(0, false, true) }}
                />
                kein Platz frei
              </span>
            )}
          </div>
        </>
      )}
      {open && (
        <Sheet label={dayLabel(open.day)} wide="float" onClose={() => setOpen(null)}>
          <DayBlocks d={open} total={total} group={group} area={area} />
          <button type="button" className={`${quiet} mt-3 w-full`} onClick={() => setOpen(null)}>
            Schließen
          </button>
        </Sheet>
      )}
    </section>
  );
}

function DayBlocks({
  d,
  total,
  group,
  area,
}: {
  d: Day;
  total: number;
  group: number;
  area: string;
}) {
  const list = blocks(d);
  const most = Math.max(0, ...list.map((b) => b.who.length));
  const fits = list.some((b) => b.who.length >= FOUR && b.four?.fits);
  return (
    <>
      <div className="flex items-baseline justify-between gap-3">
        <h3 className="text-lg font-semibold">{dayLabel(d.day)}</h3>
        <span className="text-sm text-ink-muted">
          bis zu {most} von {total}
        </span>
      </div>
      {list.length === 0 ? (
        <p className="mt-2 text-sm text-ink-muted">An diesem Tag hat noch niemand Zeit.</p>
      ) : (
        <ul className="mt-2 space-y-1.5">
          {list.map((b) => {
            const four = b.who.length >= FOUR ? b.four : undefined;
            const miss = four !== undefined && !four.fits;
            const closed = b.closed && !miss;
            return (
              <li
                key={b.from}
                className={`rounded-lg px-2.5 py-1.5 text-sm ${
                  miss
                    ? "bg-danger-subtle ring-1 ring-danger-border ring-inset"
                    : b.who.length >= FOUR
                      ? "bg-accent-subtle ring-1 ring-accent-border ring-inset"
                      : "bg-sunken"
                }`}
              >
                <div className="grid grid-cols-[6.5rem_1.75rem_1fr] items-center gap-2">
                  <span className="font-mono text-xs text-ink-secondary">
                    {clock(b.from)}–{clock(b.to)}
                  </span>
                  <span
                    className={`rounded-md text-center font-mono text-xs font-semibold ${b.who.length >= 3 ? "text-accent-ink" : "text-ink"}`}
                    style={{ background: shade(b.who.length, miss, closed) }}
                  >
                    {b.who.length}
                  </span>
                  <span className="text-ink-secondary">{b.who.join(", ")}</span>
                </div>
                {four?.fits && <p className="mt-1 font-semibold text-accent-text">Platz frei</p>}
                {closed && <p className="mt-1 font-semibold text-danger-text">Kein Platz frei.</p>}
                {miss && (
                  <p className="mt-1 text-ink-secondary">
                    <b className="font-semibold text-danger-text">{whyShort(four, area)}.</b>{" "}
                    {whyLong(four, area)}
                  </p>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {fits && (
        <p className="mt-2 text-sm text-ink-muted">
          Wo ein Platz frei ist, schlägst du die Zeit unter{" "}
          <Link to={`/groups/${group}/fits`} className={link}>
            Wann passt es?
          </Link>{" "}
          vor.
        </p>
      )}
      <div className="mt-3 space-y-1 text-sm text-ink-muted">
        {d.declined.length > 0 && (
          <p>
            <b className="font-semibold text-ink-secondary">Passt nicht:</b> {d.declined.join(", ")}
          </p>
        )}
        {d.open.length > 0 && (
          <p>
            <b className="font-semibold text-warning-text">Noch offen:</b> {d.open.join(", ")}
          </p>
        )}
      </div>
    </>
  );
}
