// Ein Spiel (docs/design/games.md): who is in, who is a reserve, who has
// not answered; saying yes or no; and, for whoever proposed it, the way to
// the venue's booking page, "Gebucht" and cancelling, and how many places
// the game has: fewer for two or three, more to take reserves in and share
// the court (Seb, 2026-11-11). A booked game shows its access code to those
// playing (Code.tsx).
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import { api, ApiError, call, useWriteKey, type Game as G } from "../api/client";
import { card, link, primary, quiet } from "../ui";
import {
  byTime,
  countWord,
  dayLabel,
  errorText,
  euros,
  MAX_PLAYERS,
  MIN_PLAYERS,
  names,
  owing,
  playing,
  reserves,
  shown,
  span,
} from "./games";
import { CodeCard, CodeSheet } from "./Code";
import { Seats } from "./Seats";
import { TakenNote } from "./Taken";
import { ChangeSheets, MovedNote, type Step } from "./Change";
import { PageHead } from "../PageHead";
import { PaySection } from "./Pay";
import { GameKontoSection } from "./GameKonto";
import { BookingSheet, CancelSheet } from "./Booking";

const STATE: Record<string, string> = {
  proposed: "Vorgeschlagen",
  booked: "Gebucht",
  cancelled: "Abgesagt",
};

/** notify is the way to turn Mitteilungen on, from the push slice (App
 * puts it in); shown to whoever is in. */
export function Game({ notify }: { notify?: ReactNode }) {
  const id = Number(useParams().id);
  const client = useQueryClient();
  const me = useQuery({
    queryKey: ["me"],
    queryFn: () => call(api.GET("/api/v1/me")),
    retry: false,
  });
  const game = useQuery({
    queryKey: ["game", id],
    queryFn: () => call(api.GET("/api/v1/games/{gameId}", { params: { path: { gameId: id } } })),
    retry: false,
    enabled: Number.isSafeInteger(id),
  });
  const groupId = game.data?.groupId;
  const group = useQuery({
    queryKey: ["group", groupId],
    queryFn: () =>
      call(api.GET("/api/v1/groups/{groupId}", { params: { path: { groupId: groupId! } } })),
    retry: false,
    enabled: groupId !== undefined,
  });
  // What the members entered in "Wann kann ich?", to say who of those
  // without an answer would have time (feedback #69); the same query as Wer
  // kann wann on the group's page.
  const times = useQuery({
    queryKey: ["group-availability", groupId],
    queryFn: () =>
      call(
        api.GET("/api/v1/groups/{groupId}/availability", {
          params: { path: { groupId: groupId! } },
        }),
      ),
    retry: false,
    enabled: groupId !== undefined,
  });
  const done = (g: G) => {
    client.setQueryData(["game", id], g);
    void client.invalidateQueries({ queryKey: ["games"] });
  };
  const answerKey = useWriteKey();
  const answer = useMutation({
    mutationFn: (a: "in" | "out") =>
      call(
        api.PUT("/api/v1/games/{gameId}/players/me", {
          params: { path: { gameId: id }, header: { "Idempotency-Key": answerKey(a) } },
          body: { answer: a },
        }),
      ),
    onSuccess: done,
  });
  // The sheet for the access code: when saying Gebucht, or to change it.
  const [codeSheet, setCodeSheet] = useState<"book" | "edit" | null>(null);
  // Bei Padel Ten buchen, Seb alone (Booking.tsx).
  const [bookSheet, setBookSheet] = useState(false);
  const [cancelSheet, setCancelSheet] = useState(false);
  const stateKey = useWriteKey();
  const setState = useMutation({
    mutationFn: (change: { state: "booked"; code?: string }) =>
      call(
        api.PATCH("/api/v1/games/{gameId}", {
          params: {
            path: { gameId: id },
            header: { "Idempotency-Key": stateKey(JSON.stringify(change)) },
          },
          body: change,
        }),
      ),
    onSuccess: (g) => {
      done(g);
      setCodeSheet(null);
    },
  });
  const codeKey = useWriteKey();
  const saveCode = useMutation({
    mutationFn: (code: string) =>
      call(
        api.PATCH("/api/v1/games/{gameId}", {
          params: { path: { gameId: id }, header: { "Idempotency-Key": codeKey(code) } },
          body: { code },
        }),
      ),
    onSuccess: (g) => {
      done(g);
      setCodeSheet(null);
    },
  });
  const placesKey = useWriteKey();
  const places = useMutation({
    mutationFn: (change: { players: number } | { accept: string }) =>
      call(
        api.PATCH("/api/v1/games/{gameId}", {
          params: {
            path: { gameId: id },
            header: { "Idempotency-Key": placesKey(JSON.stringify(change)) },
          },
          body: change,
        }),
      ),
    onSuccess: done,
  });
  const [step, setStep] = useState<Step>(null);

  if (!Number.isSafeInteger(id) || (game.error instanceof ApiError && game.error.status === 404))
    return (
      <main>
        <PageHead title="Kein Spiel">Dieses Spiel gibt es nicht, oder du siehst es nicht.</PageHead>
        <Link to="/play" className={quiet}>
          Zu deinen Spielen
        </Link>
      </main>
    );
  if (game.isPending)
    return (
      <main aria-busy="true" aria-label="Lädt">
        <div className="mt-2 mb-4 h-8 w-56 animate-skeleton rounded-lg bg-sunken" />
        <div className="h-48 animate-skeleton rounded-2xl border border-line bg-sunken" />
      </main>
    );
  if (game.isError)
    return (
      <main className={`${card} mt-2 p-4`} role="alert">
        <p className="mb-3">Das Spiel konnte nicht geladen werden.</p>
        <button type="button" className={quiet} onClick={() => void game.refetch()}>
          Nochmal versuchen
        </button>
      </main>
    );

  const g = game.data;
  const email = me.data?.email ?? "";
  const mine = g.lineup.find((p) => p.email === email)?.state;
  const proposer = g.proposedBy.email === email;
  // Over (waiting for paying, or played on the accounts): nothing to
  // answer or change any more.
  const played = g.state === "booked" && Boolean(g.konto) && Boolean(g.over);
  const open = g.state !== "cancelled" && !g.payDue && !played;
  const ins = playing(g);
  const asked = g.lineup.filter((p) => p.state === "asked");
  const res = reserves(g);
  const outs = g.lineup.filter((p) => p.state === "out");
  const answered = new Set(g.lineup.map((p) => p.email));
  const silent = (group.data?.memberList ?? []).filter((m) => !answered.has(m.email));
  const full = ins.length >= g.players;
  const could = byTime(g, silent, times.data?.members);
  const booker = g.autoBook
    ? "Die App bucht"
    : proposer
      ? "Du buchst"
      : `${shown(g.proposedBy)} bucht`;
  const unpaid = owing(g);
  const headline = g.payDue
    ? unpaid.length === 0
      ? "Gespielt · alle haben bezahlt"
      : `Gespielt · noch offen: ${names(unpaid)}`
    : played
      ? "Gespielt"
      : g.state === "booked"
        ? "Gebucht"
        : g.state === "cancelled"
          ? "Abgesagt"
          : asked.length > 0
            ? `Warten auf ${names(asked)}`
            : full
              ? `Ihr seid ${countWord(g.players)}. ${booker} jetzt.`
              : `Noch ${g.players - ins.length} gesucht`;
  const steps = [
    { label: "Vorgeschlagen", done: true, note: `von ${proposer ? "dir" : shown(g.proposedBy)}` },
    {
      label: `${upper(countWord(g.players))} sagen zu`,
      done: full || g.state === "booked",
      note: `${ins.length} von ${g.players}`,
    },
    g.bookedBy
      ? {
          label: `Gebucht bei ${g.venueName}`,
          done: true,
          note: `von ${g.bookedBy.email === email ? "dir" : shown(g.bookedBy)}`,
        }
      : { label: `${booker} bei ${g.venueName}`, done: g.state === "booked", note: "" },
  ];
  const now = steps.findIndex((x) => !x.done);

  return (
    <main>
      <PageHead
        back={{ to: `/groups/${g.groupId}`, label: g.groupName }}
        action={
          proposer && open && !g.locked ? (
            <button type="button" className={link} onClick={() => setStep("menu")}>
              Ändern
            </button>
          ) : undefined
        }
        title={
          <>
            {dayLabel(g.day)}, {span(g.start, g.minutes)}
          </>
        }
      >
        {g.venueName} · {g.court}
        {g.perHead && ` · ${euros(g.perHead.amount)} pro Kopf`}
      </PageHead>
      <TakenNote g={g} proposer={proposer} onMove={() => setStep("move")} />
      <MovedNote
        g={g}
        asked={mine === "asked"}
        proposer={proposer}
        busy={answer.isPending}
        answer={(a) => answer.mutate(a)}
      />
      {g.state === "cancelled" && g.cancelNote && (
        <p className={`${card} mt-3 p-4 text-sm`}>
          <span className="font-semibold">Abgesagt:</span> „{g.cancelNote}“
        </p>
      )}
      <div className={`${card} mt-3 mb-4 flex flex-col items-center gap-2 p-4 text-center`}>
        <Seats g={g} big />
        <p className="font-semibold">{headline}</p>
        <p className="text-sm text-ink-muted">
          {g.state === "proposed"
            ? "Vorgeschlagen von "
            : `${STATE[g.state] ?? g.state} · vorgeschlagen von `}
          {proposer ? "dir" : shown(g.proposedBy)}
        </p>
        {g.state === "proposed" && !full && could.free.length > 0 && (
          <p className="text-sm font-semibold text-accent-text">
            {names(could.free)} {could.free.length === 1 ? "hätte" : "hätten"} Zeit
          </p>
        )}
      </div>
      <PaySection g={g} email={email} />
      <GameKontoSection g={g} email={email} over={played} />
      {!g.payDue && !played && (
        <CodeCard
          g={g}
          // Whoever booked enters it too: Padel Ten mails Seb the code when
          // the app booked with his login.
          proposer={proposer || g.bookedBy?.email === email}
          onEdit={() => {
            saveCode.reset();
            setCodeSheet("edit");
          }}
        />
      )}

      {open && (
        <section className="mb-4" aria-labelledby="next">
          <h2 id="next" className="mb-2 font-semibold">
            So geht es weiter
          </h2>
          <ol className={`${card} space-y-2 p-4`}>
            {steps.map((step, i) => (
              <li
                key={step.label}
                className={`flex items-center gap-3 ${!step.done && i !== now ? "text-ink-faint" : ""}`}
                aria-current={i === now ? "step" : undefined}
              >
                <span
                  className={`inline-flex size-6 shrink-0 items-center justify-center rounded-full border-[1.5px] text-xs font-bold ${
                    step.done
                      ? "border-accent bg-accent text-accent-ink"
                      : i === now
                        ? "border-accent text-accent-text"
                        : "border-ink-faint"
                  }`}
                >
                  {step.done ? "✓" : i + 1}
                </span>
                <span className="min-w-0">
                  <span className="font-semibold">{step.label}</span>
                  {step.note && <span className="text-sm text-ink-muted"> {step.note}</span>}
                </span>
              </li>
            ))}
          </ol>
        </section>
      )}

      {open && mine !== "asked" && (
        <div className="mb-6 flex flex-wrap gap-2">
          {mine === "in" && g.locked ? (
            // Within 24 hours of a booked game nobody in may leave; they pay
            // their share (Seb, 2026-12-03).
            <p className="m-0 text-sm text-ink-muted">
              Das Spiel ist gebucht und beginnt in weniger als 24 Stunden. Absagen geht jetzt nicht
              mehr, dein Anteil zählt.
            </p>
          ) : mine === "in" || mine === "reserve" ? (
            <button
              type="button"
              className={quiet}
              disabled={answer.isPending}
              onClick={() => answer.mutate("out")}
            >
              Kann doch nicht
            </button>
          ) : (
            <button
              type="button"
              className={primary}
              disabled={answer.isPending || !me.data}
              onClick={() => answer.mutate("in")}
            >
              {ins.length + asked.length >= g.players ? "Als Ersatz dabei" : "Bin dabei"}
            </button>
          )}
          {mine === undefined && (
            <button
              type="button"
              className={quiet}
              disabled={answer.isPending || !me.data}
              onClick={() => answer.mutate("out")}
            >
              Kann nicht
            </button>
          )}
        </div>
      )}
      {answer.isError && (
        <p role="alert" className="mb-3 text-sm text-danger-text">
          {errorText(answer.error)}
        </p>
      )}
      {open && (mine === "in" || mine === "reserve") && notify}

      <section className="mb-6">
        <h2 className="mb-2 font-semibold">
          Dabei ({ins.length} von {g.players})
        </h2>
        {proposer && open && (
          <Places
            players={g.players}
            least={Math.max(MIN_PLAYERS, ins.length)}
            busy={places.isPending}
            onChange={(n) => places.mutate({ players: n })}
          />
        )}
        {places.isError && (
          <p role="alert" className="mb-2 text-sm text-danger-text">
            {errorText(places.error)}
          </p>
        )}
        {ins.length > 0 && (
          <ul className={`${card} divide-y divide-line`}>
            {ins.map((p) => (
              <li key={p.email} className="px-4 py-2.5">
                {shown(p)}
                {p.email === email && " (du)"}
              </li>
            ))}
          </ul>
        )}
        {asked.length > 0 && (
          <p className="mt-2 text-sm">
            <span className="font-semibold">Neu gefragt:</span> {asked.map(shown).join(", ")}
            <span className="text-ink-muted"> · ihre Plätze bleiben frei</span>
          </p>
        )}
        {res.length > 0 && !(proposer && open) && (
          <p className="mt-2 text-sm">
            <span className="font-semibold">Ersatz:</span> {res.map(shown).join(", ")}
          </p>
        )}
        {res.length > 0 && proposer && open && (
          <div className="mt-3">
            <h3 className="text-sm font-semibold">Ersatz</h3>
            <p className="mb-2 text-sm text-ink-muted">
              {ins.length < MAX_PLAYERS
                ? "Nimmst du jemanden auf, bekommt das Spiel einen Platz mehr und der Preis teilt sich auf mehr Köpfe."
                : `Mehr als ${countWord(MAX_PLAYERS)} gehen nicht.`}
            </p>
            <ul className={`${card} divide-y divide-line`}>
              {res.map((p) => (
                <li key={p.email} className="flex items-center justify-between gap-3 px-4 py-2">
                  <span className="min-w-0 truncate">{shown(p)}</span>
                  <button
                    type="button"
                    className={quiet}
                    disabled={places.isPending || ins.length >= MAX_PLAYERS}
                    onClick={() => places.mutate({ accept: p.email })}
                  >
                    Aufnehmen
                  </button>
                </li>
              ))}
            </ul>
          </div>
        )}
        {outs.length > 0 && (
          <p className="mt-1 text-sm text-ink-muted">Können nicht: {outs.map(shown).join(", ")}</p>
        )}
        {open && silent.length > 0 && (
          <div className="mt-3">
            <h3 className="text-sm font-semibold">
              Noch keine Antwort
              {times.data && (
                <span className="font-normal text-ink-muted"> · laut „Wann kann ich?“</span>
              )}
            </h3>
            {could.free.length > 0 && (
              <p className="mt-1 text-sm">
                <span className="font-semibold text-accent-text">
                  {could.free.length === 1 ? "Hätte Zeit:" : "Hätten Zeit:"}
                </span>{" "}
                {could.free.map(shown).join(", ")}
              </p>
            )}
            {could.busy.length > 0 && (
              <p className="mt-1 text-sm text-ink-muted">
                Da nicht frei: {could.busy.map(shown).join(", ")}
              </p>
            )}
            {could.unknown.length > 0 && (
              <p className="mt-1 text-sm text-ink-muted">
                {times.data ? "Nichts eingetragen: " : ""}
                {could.unknown.map(shown).join(", ")}
              </p>
            )}
          </div>
        )}
      </section>

      {proposer && open && (
        <section className="mb-6">
          <h2 className="mb-1 font-semibold">Buchen</h2>
          {g.autoBook ? (
            <p className="mb-2 text-sm text-ink-muted">
              Sobald ihr {countWord(g.players)} seid, bucht die App das Spiel selbst bei{" "}
              {g.venueName}, mehr als 24 Stunden vorher. Du musst nichts tun; die Anteile kommen
              nach dem Spiel aufs Konto. Buchst du doch selbst, tipp danach auf „Gebucht“.
            </p>
          ) : (
            <p className="mb-2 text-sm text-ink-muted">
              Gebucht wird auf der Seite der Anlage. Danach hier „Gebucht“ tippen, damit alle es
              wissen.
              {!full &&
                ` Noch ${g.players - ins.length === 1 ? "fehlt eine Person" : `fehlen ${g.players - ins.length}`}: bucht am besten erst, wenn ihr ${countWord(g.players)} seid.`}
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            {g.link && (
              <a href={g.link} target="_blank" rel="noreferrer" className={quiet}>
                Zur Buchung
              </a>
            )}
            {g.canBook && (
              <button type="button" className={quiet} onClick={() => setBookSheet(true)}>
                Bei Padel Ten buchen
              </button>
            )}
            {g.canCancel && (
              <button type="button" className={quiet} onClick={() => setCancelSheet(true)}>
                Bei Padel Ten stornieren
              </button>
            )}
            {g.state === "proposed" && (
              <button
                type="button"
                // Not the obvious next step while people are missing (Seb,
                // 2026-11-04).
                className={full && !g.autoBook ? primary : quiet}
                disabled={setState.isPending}
                onClick={() => {
                  setState.reset();
                  setCodeSheet("book");
                }}
              >
                Gebucht
              </button>
            )}
          </div>
          {!g.locked && (
            <button
              type="button"
              className={`${link} mt-4 text-sm`}
              onClick={() => setStep("cancel")}
            >
              Spiel absagen …
            </button>
          )}
          {setState.isError && !codeSheet && (
            <p role="alert" className="mt-2 text-sm text-danger-text">
              {errorText(setState.error)}
            </p>
          )}
        </section>
      )}
      {codeSheet && (
        <CodeSheet
          booking={codeSheet === "book"}
          initial={g.code ?? ""}
          busy={codeSheet === "book" ? setState.isPending : saveCode.isPending}
          error={codeSheet === "book" ? setState.error : saveCode.error}
          onSave={(code) =>
            codeSheet === "book"
              ? setState.mutate(code ? { state: "booked", code } : { state: "booked" })
              : saveCode.mutate(code)
          }
          onClose={() => setCodeSheet(null)}
        />
      )}
      {bookSheet && (
        <BookingSheet
          g={g}
          onClose={() => setBookSheet(false)}
          onBooked={(booked) => {
            done(booked);
            setBookSheet(false);
          }}
        />
      )}
      {cancelSheet && (
        <CancelSheet
          g={g}
          onClose={() => setCancelSheet(false)}
          onCancelled={(back) => {
            done(back);
            setCancelSheet(false);
          }}
        />
      )}
      <ChangeSheets g={g} step={step} setStep={setStep} times={times.data?.members} done={done} />
    </main>
  );
}

const upper = (w: string) => w.charAt(0).toUpperCase() + w.slice(1);

/** The places of a game, for whoever proposed it: never fewer than are in. */
function Places({
  players,
  least,
  busy,
  onChange,
}: {
  players: number;
  least: number;
  busy: boolean;
  onChange: (n: number) => void;
}) {
  const step = `${quiet} w-11 px-0 text-lg`;
  return (
    <div className={`${card} mb-3 flex items-center justify-between gap-3 px-4 py-2`}>
      <span className="min-w-0">
        <span className="block font-semibold">Plätze</span>
        <span className="block text-sm text-ink-muted">
          2 bis 8. Mehr Plätze teilen den Preis auf mehr Köpfe.
        </span>
      </span>
      <span className="flex shrink-0 items-center gap-2">
        <button
          type="button"
          className={step}
          aria-label="Ein Platz weniger"
          disabled={busy || players <= least}
          onClick={() => onChange(players - 1)}
        >
          −
        </button>
        <span className="w-6 text-center text-lg font-semibold tabular-nums" aria-live="polite">
          {players}
        </span>
        <button
          type="button"
          className={step}
          aria-label="Ein Platz mehr"
          disabled={busy || players >= MAX_PLAYERS}
          onClick={() => onChange(players + 1)}
        >
          +
        </button>
      </span>
    </div>
  );
}
