// Wann passt es? (docs/design/games.md): the games the group's times and
// the free courts allow, for four, else three or two, one tap from
// proposing one. The fits come
// from the latest snapshot, which a schedule refreshes every 30 minutes; one
// an hour old (the schedule missed), or none, is refreshed once on opening,
// as on the courts. A time free at several venues is one card with each
// venue to propose. Where the group plays (Halle, Freiluft or
// both) is the group's; any member changes it under Verwalten. Only the
// venues the person drives to count (Seb, 2026-12-06), named in the line
// App.tsx hands in as venues.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { api, ApiError, call, newKey, useWriteKey, type Fit } from "../api/client";
import { card, link, primary, quiet } from "../ui";
import { Durations, type Duration } from "./Durations";
import { clock, dayLabel, errorText, euros, shown, span } from "./games";
import { PageHead } from "../PageHead";

const AREA: Record<string, string> = {
  alle: "Halle und Freiluft",
  halle: "Nur Halle (mit überdachten Plätzen)",
  freiluft: "Nur Freiluft",
};
const MISSED_MS = 60 * 60 * 1000;

/** venues: the line naming where the person drives to, from the availability slice. */
export function Fits({ venues }: { venues?: ReactNode } = {}) {
  const id = Number(useParams().id);
  const client = useQueryClient();
  const navigate = useNavigate();
  const [minutes, setMinutes] = useState<Duration>(90);
  const fits = useQuery({
    queryKey: ["fits", id, minutes],
    queryFn: () =>
      call(
        api.GET("/api/v1/groups/{groupId}/fits", {
          params: { path: { groupId: id }, query: { minutes } },
        }),
      ),
    retry: false,
  });
  const group = useQuery({
    queryKey: ["group", id],
    queryFn: () => call(api.GET("/api/v1/groups/{groupId}", { params: { path: { groupId: id } } })),
    retry: false,
  });

  // Once per opening: a snapshot an hour old, or none, is asked for again,
  // and the fits follow it.
  const refresh = useMutation({
    mutationFn: () =>
      call(
        api.POST("/api/v1/slots/refresh", { params: { header: { "Idempotency-Key": newKey() } } }),
      ),
    onSettled: () => void client.invalidateQueries({ queryKey: ["fits", id] }),
  });
  const asked = useRef(false);
  const noSnapshot = fits.error instanceof ApiError && fits.error.kind === "no-snapshot";
  const takenAt = fits.data?.takenAt;
  const { mutate } = refresh;
  useEffect(() => {
    const stale = takenAt !== undefined && Date.now() - new Date(takenAt).getTime() > MISSED_MS;
    if (asked.current || !(stale || noSnapshot)) return;
    asked.current = true;
    mutate();
  }, [takenAt, noSnapshot, mutate]);

  const area = group.data?.area ?? "alle";

  const key = useWriteKey();
  const propose = useMutation({
    mutationFn: (f: Fit) => {
      const body = {
        venueId: f.venueId,
        court: f.court,
        day: f.day,
        start: f.start,
        minutes: f.minutes,
      };
      return call(
        api.POST("/api/v1/groups/{groupId}/games", {
          params: { path: { groupId: id }, header: { "Idempotency-Key": key(body) } },
          body,
        }),
      );
    },
    onSuccess: (g) => {
      void client.invalidateQueries({ queryKey: ["games"] });
      navigate(`/games/${g.id}`);
    },
    onError: (e) => {
      if (e instanceof ApiError && e.kind === "court-gone")
        void client.invalidateQueries({ queryKey: ["fits", id] });
    },
  });

  const notMember = fits.error instanceof ApiError && fits.error.status === 404 && !noSnapshot;
  if (notMember)
    return (
      <main>
        <PageHead title="Keine Gruppe">Passende Zeiten sieht nur, wer in der Gruppe ist.</PageHead>
        <Link to="/play" className={quiet}>
          Zu deinen Gruppen
        </Link>
      </main>
    );

  const data = fits.data;
  const tiers: Tier[] = data
    ? [
        { n: 4, title: "Vier können", list: data.fits },
        {
          n: 3,
          title: "Drei können",
          note: "Schlägst du so eine Zeit vor, bleibt ein Platz frei, bis jemand zusagt.",
          list: data.fewer.filter((f) => f.can.length === 3),
        },
        {
          n: 2,
          title: "Zwei können",
          note: "Zwei Plätze bleiben frei, bis jemand zusagt. Im Spiel kannst du die Plätze auch auf zwei stellen.",
          list: data.fewer.filter((f) => f.can.length === 2),
        },
      ]
    : [];
  // A proposal's error shows in the part it was proposed from.
  const failedIn = propose.isError ? Math.min(4, propose.variables?.can.length ?? 4) : 0;
  return (
    <main>
      <PageHead
        title="Wann passt es?"
        back={{ to: `/groups/${id}`, label: group.data?.name ?? "Gruppe" }}
      >
        Zeiten mit freiem Platz, zu denen vier von euch können, sonst drei oder zwei.
        {data &&
          ` Plätze laut Stand ${new Date(data.takenAt).toLocaleTimeString("de-AT", { timeZone: "Europe/Vienna", hour: "2-digit", minute: "2-digit" })}.`}{" "}
        <Link to="/help#spiele" className={link}>
          So geht’s
        </Link>
      </PageHead>
      <Durations minutes={minutes} onChange={setMinutes} />
      <div className="mb-4 space-y-1">
        <p className="text-sm text-ink-muted">
          {AREA[area] ?? AREA.alle} ·{" "}
          <Link to={`/groups/${id}/settings`} className={link}>
            Ändern
          </Link>
        </p>
        {venues}
      </div>
      {refresh.isPending && (
        <p role="status" className="mb-3 text-sm text-ink-muted">
          Frage die Anlagen ab …
        </p>
      )}

      {(fits.isPending || (noSnapshot && refresh.isPending)) && (
        <div aria-busy="true" aria-label="Lädt">
          {[0, 1, 2].map((i) => (
            <div
              key={i}
              className="mb-2 h-20 animate-skeleton rounded-2xl border border-line bg-sunken"
            />
          ))}
        </div>
      )}
      {fits.isError && !(noSnapshot && refresh.isPending) && (
        <div className={`${card} p-4`} role="alert">
          <p className="mb-3">
            {noSnapshot
              ? errorText(fits.error)
              : "Die passenden Zeiten konnten nicht geladen werden."}
          </p>
          <button type="button" className={quiet} onClick={() => void fits.refetch()}>
            Nochmal versuchen
          </button>
        </div>
      )}

      {data && data.fits.length === 0 && (
        <div className={`${card} mb-6 p-4`}>
          <p className="mb-3">
            {data.fewer.length === 0
              ? "Gerade passt nichts, nicht einmal für zwei."
              : "Gerade passt nichts für vier."}{" "}
            Je mehr ihr eintragt, wann ihr könnt, desto eher findet sich etwas.
          </p>
          <Link to="/availability" className={quiet}>
            Wann kann ich?
          </Link>
        </div>
      )}
      {tiers
        .filter((t) => t.list.length > 0)
        .map((t) => (
          <TierSection
            key={t.n}
            tier={t}
            busy={propose.isPending}
            error={failedIn === t.n ? errorText(propose.error) : undefined}
            onPropose={(f) => propose.mutate(f)}
          />
        ))}
    </main>
  );
}

type Tier = { n: 2 | 3 | 4; title: string; note?: string; list: Fit[] };

/** How many times show for three or two before "Alle zeigen". */
const SHORT = 5;
const PLAYERS = { 4: "", 3: " zu dritt", 2: " zu zweit" };

/**
 * One part of the page (Seb, 2026-12-04, feedback #79): the times four
 * can, else three, else two, by day. Three and two start short.
 */
function TierSection({
  tier,
  busy,
  error,
  onPropose,
}: {
  tier: Tier;
  busy: boolean;
  error?: string;
  onPropose: (f: Fit) => void;
}) {
  const [open, setOpen] = useState(false);
  const cards = groupByDay(tier.list).flatMap(([day, list]) =>
    byTime(list).map((same) => ({ day, same })),
  );
  const visible = tier.n === 4 || open ? cards : cards.slice(0, SHORT);
  const days = new Map<string, Fit[][]>();
  for (const c of visible) days.set(c.day, [...(days.get(c.day) ?? []), c.same]);
  return (
    <section className="mb-6" aria-label={tier.title}>
      <h2 className="mb-1 text-lg font-semibold">{tier.title}</h2>
      {tier.note && <p className="mb-2 text-sm text-ink-muted">{tier.note}</p>}
      {error && (
        <p role="alert" className="mb-2 text-sm text-danger-text">
          {error}
        </p>
      )}
      {[...days.entries()].map(([day, list]) => (
        <div key={day} className="mb-4">
          <h3 className="mb-2 font-semibold text-ink-muted">{dayLabel(day)}</h3>
          <ul className="space-y-2">
            {list.map((same) => (
              <TimeCard
                key={`${same[0]!.start}-${same[0]!.venueId}`}
                same={same}
                players={PLAYERS[tier.n]}
                busy={busy}
                onPropose={onPropose}
              />
            ))}
          </ul>
        </div>
      ))}
      {visible.length < cards.length && (
        <button type="button" className={quiet} onClick={() => setOpen(true)}>
          Alle {cards.length} Zeiten zeigen
        </button>
      )}
    </section>
  );
}

/** One time and who can, with every venue free then, cheapest first. */
function TimeCard({
  same,
  players,
  busy,
  onPropose,
}: {
  same: Fit[];
  players: string;
  busy: boolean;
  onPropose: (f: Fit) => void;
}) {
  const f = same[0]!;
  return (
    <li className={`${card} p-4`}>
      <div className="flex flex-wrap items-baseline justify-between gap-x-2">
        <span className="font-semibold">{span(f.start, f.minutes)}</span>
        {same.length > 1 && (
          <span className="text-sm text-ink-muted">{same.length} Anlagen frei</span>
        )}
      </div>
      <div className={f.ask.length > 0 ? "text-sm" : "mb-2 text-sm"}>
        {f.can.length} können: {f.can.map(shown).join(", ")}
      </div>
      {f.ask.length > 0 && (
        <div className="mb-2 text-sm text-ink-muted">
          Noch nichts eingetragen: Frag {f.ask.map(shown).join(" oder ")}.
        </div>
      )}
      <ul className="divide-y divide-line border-t border-line">
        {same.map((v) => (
          <li key={v.venueId} className="flex items-center justify-between gap-3 py-2 last:pb-0">
            <div className="min-w-0">
              <div className="font-semibold">{v.venueName}</div>
              <div className="text-sm text-ink-muted">
                {v.court}
                {v.perHead && ` · ${euros(v.perHead.amount)} pro Kopf`}
              </div>
            </div>
            <button
              type="button"
              className={same.length > 1 ? quiet : primary}
              disabled={busy}
              aria-label={`${dayLabel(v.day)} ${clock(v.start)} in ${v.venueName}${players} vorschlagen`}
              onClick={() => onPropose(v)}
            >
              Vorschlagen
            </button>
          </li>
        ))}
      </ul>
    </li>
  );
}

/**
 * A day's fits by time and who can (Seb, 2026-11-04): one card for a time,
 * with every venue free then, cheapest first, instead of the same time and
 * people once per venue.
 */
function byTime(list: Fit[]): Fit[][] {
  const by = new Map<string, Fit[]>();
  for (const f of list) {
    const k = `${f.start}-${f.minutes}-${f.can.map((p) => p.email).join(",")}`;
    by.set(k, [...(by.get(k) ?? []), f]);
  }
  return [...by.values()].map((same) =>
    same.sort((a, b) => (a.perHead?.amount ?? Infinity) - (b.perHead?.amount ?? Infinity)),
  );
}

function groupByDay(fits: Fit[]): [string, Fit[]][] {
  const by = new Map<string, Fit[]>();
  for (const f of [...fits].sort((a, b) => a.day.localeCompare(b.day) || a.start - b.start)) {
    by.set(f.day, [...(by.get(f.day) ?? []), f]);
  }
  return [...by.entries()];
}
