// Konto (Seb, 2026-12-03; docs/design/konto.md): instead of paying each
// game, everyone has a running account with whoever paid for them. The page
// shows each balance in words, the movements newest first, and lets one
// enter a transfer (to someone, or received from someone). A payment counts
// at once; whoever it went to may say it never came.
import { Sheet } from "@burgstaller/web/sheet";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { Link } from "react-router";
import { api, call, useWriteKey, type KontoEntry } from "../api/client";
import { PageHead } from "../PageHead";
import { card, field, link, primary, quiet } from "../ui";
import { dayLabel, euros, shown } from "./games";
import { balanceText, euroField, kontoErrorText, parseEuros, useKonto } from "./konto";

type Person = { email: string; name: string };
type Transfer = { person: Person | null; to: boolean; cents: number };

const KIND: Record<string, string> = {
  share: "Spiel",
  expense: "Ausgabe",
  payment: "Überweisung",
  rejected: "Nicht angekommen",
};

/** Who owes whom for it, or who entered a payment. */
function whose(e: KontoEntry): string {
  if (e.kind === "payment")
    return e.by.email === e.other.email
      ? `eingetragen von ${shown(e.other)}`
      : "von dir eingetragen";
  return e.toMe ? `${shown(e.other)} schuldet dir das` : `Du schuldest das ${shown(e.other)}`;
}

/** What a movement was, in a line, from the reader's side: no signs, the
 * words say which way it goes (Seb, 2026-12-22: "nicht so ganz intuitiv"). */
function what(e: KontoEntry): string {
  const game = e.day ? `${dayLabel(e.day)}${e.venueName ? `, ${e.venueName}` : ""}` : "";
  switch (e.kind) {
    case "share":
      return `Anteil am Spiel ${game}`;
    case "expense":
      return `${e.note ?? "Ausgabe"}${game ? ` (Spiel ${game})` : ""}`;
    case "payment": {
      const way = e.toMe ? `Von ${shown(e.other)} erhalten` : `An ${shown(e.other)} gezahlt`;
      return e.note ? `${way}: ${e.note}` : way;
    }
  }
  return KIND[e.kind] ?? e.kind;
}

export function KontoPage() {
  const konto = useKonto();
  const [transfer, setTransfer] = useState<Transfer | null>(null);
  const balances = konto.data?.balances ?? [];
  const entries = konto.data?.entries ?? [];
  const coming = konto.data?.coming ?? [];
  return (
    <main>
      <PageHead title="Konto">
        Statt nach jedem Spiel zu überweisen, steht hier, wer wem wie viel schuldet.
      </PageHead>
      {konto.isPending && <p className="text-ink-muted">Lädt …</p>}
      {konto.isError && (
        <p className="text-danger-text">Das Konto lässt sich gerade nicht laden.</p>
      )}
      {konto.data && balances.length === 0 && coming.length === 0 && (
        <p className={`${card} p-4 text-ink-muted`}>
          Noch nichts. Nach deinem ersten gebuchten Spiel steht hier dein Anteil.
        </p>
      )}
      {balances.length > 0 && (
        <ul className={`${card} m-0 mb-6 list-none divide-y divide-line p-0`} aria-label="Stand">
          {balances.map((b) => (
            <li key={b.person.email} className="flex flex-wrap items-center gap-3 px-4 py-3">
              <span
                className={`flex-1 font-medium ${b.amount.amount < 0 ? "text-danger-text" : "text-ink"}`}
              >
                {balanceText(b.person, b.amount.amount)}
              </span>
              {b.amount.amount !== 0 && (
                <button
                  type="button"
                  className={`${quiet} h-9 px-3 text-sm`}
                  onClick={() =>
                    setTransfer({
                      person: b.person,
                      to: b.amount.amount <= 0,
                      cents: Math.abs(b.amount.amount),
                    })
                  }
                >
                  {b.amount.amount > 0 ? "Erhalten" : "Überwiesen"}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
      {(konto.data?.people.length ?? 0) > 0 && (
        <button
          type="button"
          className={`${quiet} mb-6 w-full`}
          onClick={() => setTransfer({ person: null, to: true, cents: 0 })}
        >
          Überweisung oder Vorauszahlung eintragen
        </button>
      )}
      {coming.length > 0 && <Coming coming={coming} />}
      {entries.length > 0 && (
        <section aria-labelledby="moves">
          <h2 id="moves" className="mb-2 font-semibold">
            Bewegungen
          </h2>
          <ul className={`${card} m-0 list-none divide-y divide-line p-0`}>
            {entries.map((e) => (
              <Entry key={e.id} e={e} />
            ))}
          </ul>
        </section>
      )}
      {transfer && (
        <TransferSheet
          t={transfer}
          people={konto.data?.people ?? []}
          onClose={() => setTransfer(null)}
        />
      )}
    </main>
  );
}

/** Booked games not over yet, by game: what each share will be once the
 * game is over (Seb, 2026-12-22: "kommt nach dem Spiel"). */
function Coming({ coming }: { coming: KontoEntry[] }) {
  const games = new Map<number, KontoEntry[]>();
  for (const c of coming) games.set(c.gameId ?? 0, [...(games.get(c.gameId ?? 0) ?? []), c]);
  return (
    <section aria-labelledby="coming" className="mb-6">
      <h2 id="coming" className="mb-1 font-semibold">
        Kommt nach dem Spiel
      </h2>
      <p className="mb-2 text-sm text-ink-muted">
        Gebuchte Spiele, die noch nicht vorbei sind. Die Anteile kommen nach dem Ende aufs Konto.
      </p>
      <ul className={`${card} m-0 list-none divide-y divide-line p-0`}>
        {[...games.entries()].map(([id, lines]) => {
          const first = lines[0]!;
          return (
            <li key={id} className="px-4 py-3">
              <Link to={`/games/${id}`} className={`${link} font-medium`}>
                {first.day ? dayLabel(first.day) : "Spiel"}
                {first.venueName ? `, ${first.venueName}` : ""}
              </Link>
              <ul className="m-0 mt-1 list-none p-0">
                {lines.map((l) => (
                  <li key={l.other.email} className="flex items-baseline gap-3 text-sm">
                    <span className="flex-1 text-ink">
                      {l.amount.amount > 0
                        ? `${shown(l.other)} schuldet dir dann`
                        : `Du schuldest ${shown(l.other)} dann`}
                    </span>
                    <span className="font-semibold text-ink-muted tabular-nums">
                      {euros(Math.abs(l.amount.amount))}
                    </span>
                  </li>
                ))}
              </ul>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

function Entry({ e }: { e: KontoEntry }) {
  const client = useQueryClient();
  const key = useWriteKey();
  const reject = useMutation({
    mutationFn: () =>
      call(
        api.POST("/api/v1/konto/payments/{entryId}/reject", {
          params: { path: { entryId: e.id }, header: { "Idempotency-Key": key(e.id) } },
        }),
      ),
    onSuccess: () => void client.invalidateQueries({ queryKey: ["konto"] }),
  });
  const amount = e.amount.amount;
  return (
    <li className="px-4 py-3">
      <div className="flex items-baseline gap-3">
        <span className={`flex-1 ${e.rejected ? "text-ink-muted line-through" : "text-ink"}`}>
          {what(e)}
        </span>
        <span className="font-semibold text-ink tabular-nums">{euros(Math.abs(amount))}</span>
      </div>
      <p className="m-0 mt-0.5 text-[13px] text-ink-muted">
        {whose(e)}
        {e.rejected && " · nicht angekommen"}
        {e.gameId !== undefined && (
          <>
            {" · "}
            <Link className={link} to={`/games/${e.gameId}`}>
              Spiel
            </Link>
          </>
        )}
      </p>
      {e.canReject && (
        <button
          type="button"
          className={`${quiet} mt-2 h-9 px-3 text-sm`}
          disabled={reject.isPending}
          onClick={() => reject.mutate()}
        >
          Nicht angekommen
        </button>
      )}
      {reject.isError && (
        <p role="alert" className="mt-1 text-sm text-danger-text">
          {kontoErrorText(reject.error)}
        </p>
      )}
    </li>
  );
}

function TransferSheet({
  t,
  people,
  onClose,
}: {
  t: Transfer;
  people: Person[];
  onClose: () => void;
}) {
  const client = useQueryClient();
  const key = useWriteKey();
  const [picked, setPicked] = useState(t.person?.email ?? people[0]?.email ?? "");
  const person = t.person ?? people.find((p) => p.email === picked) ?? null;
  const [amount, setAmount] = useState(t.cents > 0 ? euroField(t.cents) : "");
  const [note, setNote] = useState("");
  const id = useId();
  const cents = parseEuros(amount);
  const save = useMutation({
    mutationFn: () => {
      const email = person?.email ?? "";
      const body = {
        ...(t.to ? { to: email } : { from: email }),
        amount: cents ?? 0,
        ...(note.trim() ? { note: note.trim() } : {}),
      };
      return call(
        api.POST("/api/v1/konto/payments", {
          params: { header: { "Idempotency-Key": key(body) } },
          body,
        }),
      );
    },
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["konto"] });
      onClose();
    },
  });
  const title = !t.person
    ? "Überweisung eintragen"
    : t.to
      ? `Überweisung an ${shown(t.person)}`
      : `Erhalten von ${shown(t.person)}`;
  const whom = person ? shown(person) : "";
  return (
    <Sheet label={title} wide="dialog" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (person && cents !== null && cents > 0) save.mutate();
        }}
      >
        <h2 className="mb-1 text-lg font-semibold">{title}</h2>
        <p className="mb-3 text-sm text-ink-muted">
          {t.to
            ? `Trag ein, was du ${whom} überwiesen hast, gern auch mehr als offen ist: Das steht dann als Guthaben da. Es zählt sofort.`
            : `Trag ein, was ${whom} dir gegeben hat, bar oder überwiesen.`}
        </p>
        {!t.person && (
          <>
            <label htmlFor={`${id}-p`} className="mb-1 block font-semibold">
              An
            </label>
            <select
              id={`${id}-p`}
              className={`${field} mb-3 w-full`}
              value={picked}
              onChange={(e) => setPicked(e.target.value)}
            >
              {people.map((p) => (
                <option key={p.email} value={p.email}>
                  {shown(p)}
                </option>
              ))}
            </select>
          </>
        )}
        <label htmlFor={`${id}-a`} className="mb-1 block font-semibold">
          Betrag in €
        </label>
        <input
          id={`${id}-a`}
          className={`${field} mb-3 w-full`}
          inputMode="decimal"
          autoComplete="off"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
        <label htmlFor={`${id}-n`} className="mb-1 block font-semibold">
          Notiz <span className="font-normal text-ink-muted">(wenn du willst)</span>
        </label>
        <input
          id={`${id}-n`}
          className={`${field} mb-4 w-full`}
          maxLength={140}
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
        {save.isError && (
          <p role="alert" className="mb-3 text-sm text-danger-text">
            {kontoErrorText(save.error)}
          </p>
        )}
        <div className="flex flex-col gap-2">
          <button
            type="submit"
            className={`${primary} w-full`}
            disabled={save.isPending || !person || cents === null || cents <= 0}
          >
            Eintragen
          </button>
          <button type="button" className={`${quiet} w-full`} onClick={onClose}>
            Abbrechen
          </button>
        </div>
      </form>
    </Sheet>
  );
}
