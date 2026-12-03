// Bezahlen (Seb, 2026-12-01; docs/design/games.md): whoever booked a game
// (bookerOf: whoever proposed it, unless someone in booked it) paid the
// venue, so once a booked game is over everyone else in says "Ich habe
// bezahlt", or whoever booked ticks them off when the money came. Owed sits on Spielen for those who still owe
// and for whoever booked while someone does; PaySection is on the game.
// Nothing is ever ticked off for anyone by the app.
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router";
import { api, call, useWriteKey, type Game } from "../api/client";
import { card, link, primary, quiet, waits } from "../ui";
import {
  bookerOf,
  dayLabel,
  errorText,
  euros,
  names,
  owing,
  playing,
  shown,
  useGames,
  useMe,
} from "./games";

/** Saying someone paid, or taking it back. */
function usePaid(g: Game) {
  const client = useQueryClient();
  const key = useWriteKey();
  return useMutation({
    mutationFn: (b: { email: string; paid: boolean }) =>
      call(
        api.PUT("/api/v1/games/{gameId}/paid", {
          params: { path: { gameId: g.id }, header: { "Idempotency-Key": key(b) } },
          body: b,
        }),
      ),
    onSuccess: (next) => {
      client.setQueryData(["game", g.id], next);
      void client.invalidateQueries({ queryKey: ["games"] });
    },
  });
}

/** "Dein Anteil: 12,75 € an Seb" or, without a price, "Dein Anteil an Seb". */
function share(g: Game): string {
  return g.perHead
    ? `Dein Anteil: ${euros(g.perHead.amount)} an ${shown(bookerOf(g))}`
    : `Dein Anteil an ${shown(bookerOf(g))}`;
}

/** The games over that wait for paying: what one owes, and for whoever
 * booked who still owes them. Of one group, or of all; nothing, nothing shown. */
export function Owed({ group }: { group?: number }) {
  const me = useMe();
  const games = useGames();
  const email = me.data?.email;
  if (email === undefined) return null;
  const list = (games.data ?? []).filter(
    (g) =>
      g.payDue &&
      (group === undefined || g.groupId === group) &&
      (bookerOf(g).email === email ? owing(g).length > 0 : owing(g).some((p) => p.email === email)),
  );
  if (list.length === 0) return null;
  return (
    <section className="mb-6" aria-labelledby="owed">
      <h2 id="owed" className="mb-2 font-semibold">
        Bezahlen
      </h2>
      <ul className="space-y-2">
        {list.map((g) => (
          <OwedRow key={g.id} g={g} email={email} />
        ))}
      </ul>
    </section>
  );
}

function OwedRow({ g, email }: { g: Game; email: string }) {
  const paid = usePaid(g);
  const booker = bookerOf(g).email === email;
  return (
    <li className={`${waits} p-4`}>
      <Link to={`/games/${g.id}`} className="block">
        <div className="flex flex-wrap items-baseline justify-between gap-x-2">
          <span className="font-semibold">
            {dayLabel(g.day)} · {g.venueName}
          </span>
          <span className="text-sm text-ink-muted">{g.groupName}</span>
        </div>
        <div className="text-sm">{booker ? `Noch offen: ${names(owing(g))}` : share(g)}</div>
      </Link>
      {!booker && (
        <button
          type="button"
          className={`${primary} mt-3 w-full`}
          disabled={paid.isPending}
          onClick={() => paid.mutate({ email, paid: true })}
        >
          Ich habe bezahlt
        </button>
      )}
      {paid.isError && (
        <p role="alert" className="mt-2 text-sm text-danger-text">
          {errorText(paid.error)}
        </p>
      )}
    </li>
  );
}

/** On the game, once it is over: who paid whoever booked, and the buttons. */
export function PaySection({ g, email }: { g: Game; email: string }) {
  const paid = usePaid(g);
  if (!g.payDue) return null;
  const booker = bookerOf(g).email === email;
  const payers = playing(g).filter((p) => p.email !== bookerOf(g).email);
  if (payers.length === 0) return null;
  const open = owing(g);
  const meOpen = open.some((p) => p.email === email);
  const done = payers.length - open.length;
  return (
    <section className="mb-6" aria-labelledby="pay">
      <h2 id="pay" className="mb-1 font-semibold">
        Bezahlen{" "}
        <span className="font-normal text-ink-muted">
          · {done} von {payers.length}
        </span>
      </h2>
      <p className="mb-2 text-sm text-ink-muted">
        {booker ? "Du hast" : `${shown(bookerOf(g))} hat`} den Platz bezahlt. Alle anderen geben{" "}
        {booker ? "dir" : shown(bookerOf(g))} ihren Anteil
        {g.perHead && ` von ${euros(g.perHead.amount)}`} und bestätigen es hier.
        {booker && " Bekommst du Geld direkt, hakst du es selbst ab."}
      </p>
      {meOpen && (
        <button
          type="button"
          className={`${primary} mb-3 w-full`}
          disabled={paid.isPending}
          onClick={() => paid.mutate({ email, paid: true })}
        >
          Ich habe bezahlt
          {g.perHead && ` (${euros(g.perHead.amount)})`}
        </button>
      )}
      <ul className={`${card} divide-y divide-line`}>
        {payers.map((p) => {
          const ok = p.paid === true;
          const mine = p.email === email;
          return (
            <li key={p.email} className="flex items-center justify-between gap-3 px-4 py-2">
              <span className="min-w-0 truncate">
                {shown(p)}
                {mine && " (du)"}
              </span>
              <span className="flex shrink-0 items-center gap-3">
                {ok ? (
                  <span className="text-sm font-semibold text-accent-text">✓ Bezahlt</span>
                ) : (
                  <span className="text-sm font-semibold text-warning-text">Offen</span>
                )}
                {booker && !ok && (
                  <button
                    type="button"
                    className={quiet}
                    disabled={paid.isPending}
                    onClick={() => paid.mutate({ email: p.email, paid: true })}
                  >
                    Erhalten
                  </button>
                )}
                {ok && (booker || mine) && (
                  <button
                    type="button"
                    className={`${link} text-sm`}
                    disabled={paid.isPending}
                    aria-label={`${shown(p)}: doch nicht bezahlt`}
                    onClick={() => paid.mutate({ email: p.email, paid: false })}
                  >
                    Zurück
                  </button>
                )}
              </span>
            </li>
          );
        })}
      </ul>
      {paid.isError && (
        <p role="alert" className="mt-2 text-sm text-danger-text">
          {errorText(paid.error)}
        </p>
      )}
    </section>
  );
}
