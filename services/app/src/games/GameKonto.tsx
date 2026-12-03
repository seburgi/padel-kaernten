// A game's Konto (docs/design/konto.md): once a booked game on the accounts
// is over, those who took part see each share and each expense's parts,
// may set any of them to another amount (Seb, 2026-12-03: "Jeder
// Teilnehmer kann Beträge eines Spiels editieren"), and may enter an
// expense, e.g. a round of drinks, split over whom it was for.
import { Sheet } from "@burgstaller/web/sheet";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { Link } from "react-router";
import { api, call, useWriteKey, type Game, type GameKonto, type KontoLine } from "../api/client";
import { card, field, link, primary, quiet } from "../ui";
import { euros, shown } from "./games";
import { euroField, kontoErrorText, parseEuros } from "./konto";

type Person = { email: string; name: string };

/** Whether email took part in g, as the API counts it. */
export function takesPart(g: Game, email: string): boolean {
  return (
    g.proposedBy.email === email ||
    g.bookedBy?.email === email ||
    g.lineup.some((p) => p.email === email && (p.state === "in" || p.lateOut))
  );
}

function useGameKonto(g: Game, on: boolean) {
  return useQuery({
    queryKey: ["game-konto", g.id],
    queryFn: () =>
      call(api.GET("/api/v1/games/{gameId}/konto", { params: { path: { gameId: g.id } } })),
    enabled: on,
    retry: false,
  });
}

/** Splits cents evenly over n, the first ones a cent more where it does
 * not go up. */
export function split(cents: number, n: number): number[] {
  const base = Math.floor(cents / n);
  return Array.from({ length: n }, (_, i) => base + (i < cents - base * n ? 1 : 0));
}

export function GameKontoSection({ g, email, over }: { g: Game; email: string; over: boolean }) {
  const on = Boolean(g.konto) && g.state === "booked" && over && takesPart(g, email);
  const konto = useGameKonto(g, on);
  const [edit, setEdit] = useState<KontoLine | null>(null);
  const [adding, setAdding] = useState(false);
  if (!on) return null;
  const data = konto.data;
  const shares = data?.lines.filter((l) => l.kind === "share") ?? [];
  return (
    <section className={`${card} mb-4 p-4`} aria-labelledby="konto">
      <h2 id="konto" className="mb-1 font-semibold">
        Auf euren Konten
      </h2>
      <p className="mb-3 text-sm text-ink-muted">
        Niemand muss für dieses Spiel extra überweisen. Was hier steht, zählt auf dem{" "}
        <Link className={link} to="/konto">
          Konto
        </Link>
        . Alle, die dabei waren, können einen Betrag ändern.
      </p>
      {data && shares.length === 0 && data.expenses.length === 0 && (
        <p className="mb-3 text-sm text-ink-muted">Für dieses Spiel steht nichts auf den Konten.</p>
      )}
      {data && (
        <ul className="m-0 mb-3 list-none divide-y divide-line p-0">
          {shares.map((l) => (
            <Line key={l.id} l={l} email={email} onEdit={() => setEdit(l)} />
          ))}
          {data.expenses.map((x) => (
            <li key={`x${x.id}`} className="py-2">
              <p className="m-0 font-medium">
                {x.note} · bezahlt von {x.payer.email === email ? "dir" : shown(x.payer)}
              </p>
              <ul className="m-0 list-none p-0">
                {data.lines
                  .filter((l) => l.expenseId === x.id)
                  .map((l) => (
                    <Line key={l.id} l={l} email={email} onEdit={() => setEdit(l)} />
                  ))}
              </ul>
            </li>
          ))}
        </ul>
      )}
      <button type="button" className={`${quiet} w-full`} onClick={() => setAdding(true)}>
        Ausgabe eintragen
      </button>
      {edit && <LineSheet g={g} l={edit} onClose={() => setEdit(null)} />}
      {adding && data && (
        <ExpenseSheet g={g} email={email} people={data.people} onClose={() => setAdding(false)} />
      )}
    </section>
  );
}

function Line({ l, email, onEdit }: { l: KontoLine; email: string; onEdit: () => void }) {
  const who = l.debtor.email === email ? "Du" : shown(l.debtor);
  const to = l.creditor.email === email ? "dir" : shown(l.creditor);
  return (
    <li className="flex items-center gap-3 py-2">
      <span className="flex-1">
        {who} an {to}
        {l.changed && <span className="text-ink-muted"> · geändert</span>}
      </span>
      <span className="font-semibold tabular-nums">{euros(l.amount.amount)}</span>
      <button
        type="button"
        className={`${link} text-sm`}
        aria-label={`${who} an ${to} ändern`}
        onClick={onEdit}
      >
        Ändern
      </button>
    </li>
  );
}

function useSaved(g: Game, onClose: () => void) {
  const client = useQueryClient();
  return (next: GameKonto) => {
    client.setQueryData(["game-konto", g.id], next);
    void client.invalidateQueries({ queryKey: ["konto"] });
    onClose();
  };
}

function LineSheet({ g, l, onClose }: { g: Game; l: KontoLine; onClose: () => void }) {
  const key = useWriteKey();
  const saved = useSaved(g, onClose);
  const [amount, setAmount] = useState(euroField(l.amount.amount));
  const id = useId();
  const cents = amount.trim() === "" ? 0 : parseEuros(amount);
  const save = useMutation({
    mutationFn: () =>
      call(
        api.PUT("/api/v1/games/{gameId}/konto/{entryId}", {
          params: {
            path: { gameId: g.id, entryId: l.id },
            header: { "Idempotency-Key": key({ id: l.id, cents }) },
          },
          body: { amount: cents ?? 0 },
        }),
      ),
    onSuccess: saved,
  });
  const title = `${shown(l.debtor)} an ${shown(l.creditor)}`;
  return (
    <Sheet label={title} wide="dialog" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (cents !== null) save.mutate();
        }}
      >
        <h2 className="mb-1 text-lg font-semibold">{title}</h2>
        <p className="mb-3 text-sm text-ink-muted">
          Alle sehen, dass der Betrag geändert wurde. 0 nimmt ihn weg.
        </p>
        <label htmlFor={id} className="mb-1 block font-semibold">
          Betrag in €
        </label>
        <input
          id={id}
          className={`${field} mb-4 w-full`}
          inputMode="decimal"
          autoComplete="off"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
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
            disabled={save.isPending || cents === null}
          >
            Speichern
          </button>
          <button type="button" className={`${quiet} w-full`} onClick={onClose}>
            Abbrechen
          </button>
        </div>
      </form>
    </Sheet>
  );
}

function ExpenseSheet({
  g,
  email,
  people,
  onClose,
}: {
  g: Game;
  email: string;
  people: Person[];
  onClose: () => void;
}) {
  const key = useWriteKey();
  const saved = useSaved(g, onClose);
  const [payer, setPayer] = useState(email);
  const [note, setNote] = useState("Getränke");
  const [amount, setAmount] = useState("");
  const [picked, setPicked] = useState<string[]>(people.map((p) => p.email));
  const id = useId();
  const total = parseEuros(amount);
  // The payer's own part stays with them: split over everyone picked, then
  // leave theirs out.
  const among = picked.filter((e) => people.some((p) => p.email === e));
  const parts =
    total && among.length > 0
      ? split(total, among.length)
          .map((cents, i) => ({ email: among[i]!, amount: cents }))
          .filter((p) => p.email !== payer)
      : [];
  const save = useMutation({
    mutationFn: () => {
      const body = { payer, note: note.trim(), parts };
      return call(
        api.POST("/api/v1/games/{gameId}/expenses", {
          params: { path: { gameId: g.id }, header: { "Idempotency-Key": key(body) } },
          body,
        }),
      );
    },
    onSuccess: saved,
  });
  return (
    <Sheet label="Ausgabe eintragen" wide="dialog" onClose={onClose}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (parts.length > 0 && note.trim()) save.mutate();
        }}
      >
        <h2 className="mb-1 text-lg font-semibold">Ausgabe eintragen</h2>
        <p className="mb-3 text-sm text-ink-muted">
          Zum Beispiel eine Runde Getränke. Der Betrag wird gleich aufgeteilt, einzelne Teile kannst
          du danach ändern.
        </p>
        <label htmlFor={`${id}-n`} className="mb-1 block font-semibold">
          Wofür
        </label>
        <input
          id={`${id}-n`}
          className={`${field} mb-3 w-full`}
          maxLength={140}
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
        <label htmlFor={`${id}-a`} className="mb-1 block font-semibold">
          Betrag in € (alle zusammen)
        </label>
        <input
          id={`${id}-a`}
          className={`${field} mb-3 w-full`}
          inputMode="decimal"
          autoComplete="off"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
        <label htmlFor={`${id}-p`} className="mb-1 block font-semibold">
          Bezahlt hat
        </label>
        <select
          id={`${id}-p`}
          className={`${field} mb-3 w-full`}
          value={payer}
          onChange={(e) => setPayer(e.target.value)}
        >
          {people.map((p) => (
            <option key={p.email} value={p.email}>
              {p.email === email ? "ich" : shown(p)}
            </option>
          ))}
        </select>
        <fieldset className="mb-4">
          <legend className="mb-1 font-semibold">Für wen</legend>
          {people.map((p) => (
            <label key={p.email} className="flex min-h-11 items-center gap-3">
              <input
                type="checkbox"
                className="h-5 w-5"
                checked={picked.includes(p.email)}
                onChange={(e) =>
                  setPicked(
                    e.target.checked ? [...picked, p.email] : picked.filter((x) => x !== p.email),
                  )
                }
              />
              <span className="flex-1">{p.email === email ? "ich" : shown(p)}</span>
              <span className="text-ink-muted tabular-nums">
                {total && among.includes(p.email)
                  ? euros(split(total, among.length)[among.indexOf(p.email)]!)
                  : ""}
              </span>
            </label>
          ))}
        </fieldset>
        {save.isError && (
          <p role="alert" className="mb-3 text-sm text-danger-text">
            {kontoErrorText(save.error)}
          </p>
        )}
        <div className="flex flex-col gap-2">
          <button
            type="submit"
            className={`${primary} w-full`}
            disabled={save.isPending || parts.length === 0 || !note.trim()}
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
