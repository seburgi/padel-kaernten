// Bei Padel Ten buchen (Seb, 2026-12-02; docs/design/booking-sites.md): on
// a proposed game of his at Padel Ten, Seb alone (canBook) opens a sheet
// where the app signs in with his login there and reads the booking form:
// the end it would pick and the payment by Spielguthaben. "Jetzt buchen"
// then books it, paid from his credit, and the game is Gebucht. Never
// within 24 hours of the game: Padel Ten cancels for free only until then.
import { Sheet } from "@burgstaller/web/sheet";
import { useMutation, useQuery } from "@tanstack/react-query";
import { api, ApiError, call, useWriteKey, type Game } from "../api/client";
import { primary, quiet } from "../ui";
import { dayLabel, euros, span } from "./games";

function failure(e: unknown, booking: boolean): string {
  if (e instanceof ApiError) {
    switch (e.kind) {
      case "court-gone":
        return "Padel Ten hat den Platz für diese Zeit nicht mehr frei.";
      case "booking-off":
        return "Dieses Spiel kann die App nicht buchen.";
      case "too-late":
        return "Weniger als 24 Stunden vor dem Spiel bucht die App nicht mehr.";
      case "booking-site":
        if (e.detail) return `Padel Ten sagt: ${e.detail}`;
        return booking
          ? "Padel Ten hat die Buchung nicht angenommen."
          : "Padel Ten hat das Buchungsformular nicht geöffnet.";
    }
  }
  return booking
    ? "Ob gebucht wurde, ist unklar. Schau bitte bei Padel Ten nach, bevor du es nochmal versuchst."
    : "Das hat nicht geklappt. Versuch es nochmal.";
}

/** The sheet: what Padel Ten's form would book, read with Seb's login, and
 * the booking itself. onBooked gets the game, booked. */
export function BookingSheet({
  g,
  onClose,
  onBooked,
}: {
  g: Game;
  onClose: () => void;
  onBooked: (g: Game) => void;
}) {
  // A query, so it asks once per opening: each ask signs in at Padel Ten.
  const preview = useQuery({
    queryKey: ["booking-preview", g.id],
    queryFn: () =>
      call(
        api.POST("/api/v1/games/{gameId}/booking/preview", {
          params: { path: { gameId: g.id } },
        }),
      ),
    retry: false,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
  const bookKey = useWriteKey();
  const book = useMutation({
    mutationFn: () =>
      call(
        api.POST("/api/v1/games/{gameId}/booking", {
          params: { path: { gameId: g.id }, header: { "Idempotency-Key": bookKey(g.id) } },
        }),
      ),
    onSuccess: onBooked,
  });
  const p = preview.data;
  const busy = preview.isFetching || book.isPending;
  return (
    <Sheet label="Bei Padel Ten buchen" wide="dialog" onClose={onClose}>
      <h2 className="mb-1 text-lg font-semibold">Bei Padel Ten buchen</h2>
      <p className="mb-3 text-sm text-ink-muted">
        {g.court}, {dayLabel(g.day)}, {span(g.start, g.minutes)}
      </p>
      {preview.isFetching && <p className="mb-3">Frage Padel Ten …</p>}
      {book.isPending && <p className="mb-3">Buche bei Padel Ten …</p>}
      {preview.isError && !preview.isFetching && (
        <p role="alert" className="mb-3 text-sm text-danger-text">
          {failure(preview.error, false)}
        </p>
      )}
      {p && !preview.isFetching && (
        <div className="mb-3 text-sm">
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
            <dt className="text-ink-muted">Bis</dt>
            <dd>{p.ends ?? "steht nicht im Formular"}</dd>
            {g.price && (
              <>
                <dt className="text-ink-muted">Preis</dt>
                <dd>{euros(g.price.amount)} (laut Platzliste)</dd>
              </>
            )}
            <dt className="text-ink-muted">Bezahlen</dt>
            <dd>{p.pays ?? "keine Zahlung mit Guthaben im Formular"}</dd>
          </dl>
          {p.bookable ? (
            <p className="mt-3 text-ink-muted">
              Padel Ten zieht den Betrag von deinem Guthaben ab. Alle, die dabei sind, bekommen eine
              Mitteilung. Den Zugangscode schickt Padel Ten dir, trag ihn danach hier ein.
            </p>
          ) : (
            <p className="mt-3 text-ink-muted">
              {p.ends && p.pays
                ? "Weniger als 24 Stunden vor dem Spiel bucht die App nicht mehr, weil Padel Ten dann nicht mehr kostenlos storniert. Buch über „Zur Buchung“."
                : "So bucht die App nicht. Buch über „Zur Buchung“."}
            </p>
          )}
          <details className="mt-3">
            <summary className="cursor-pointer text-ink-muted">Was im Formular steht</summary>
            <ul className="mt-1 list-disc pl-5">
              {p.fields.map((f) => (
                <li key={`${f.name} ${f.kind}`}>
                  {f.name} ({f.kind}
                  {f.required ? ", Pflicht" : ""}
                  {f.options?.length ? `: ${f.options.length} Möglichkeiten` : ""})
                </li>
              ))}
              {p.notes.map((n) => (
                <li key={n}>{n}</li>
              ))}
            </ul>
          </details>
        </div>
      )}
      {book.isError && (
        <p role="alert" className="mb-3 text-sm text-danger-text">
          {failure(book.error, true)}
        </p>
      )}
      <div className="flex flex-col gap-2">
        {p?.bookable && !preview.isFetching && !book.isError && (
          <button
            type="button"
            className={`${primary} w-full`}
            disabled={busy}
            onClick={() => book.mutate()}
          >
            Jetzt buchen
          </button>
        )}
        {preview.isError && !preview.isFetching && (
          <button
            type="button"
            className={`${quiet} w-full`}
            onClick={() => void preview.refetch()}
          >
            Nochmal fragen
          </button>
        )}
        <button
          type="button"
          className={`${quiet} w-full`}
          disabled={book.isPending}
          onClick={onClose}
        >
          Schließen
        </button>
      </div>
    </Sheet>
  );
}

function cancelFailure(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.kind) {
      case "no-reservation":
        return "Bei Padel Ten finde ich für diese Zeit keine Reservierung.";
      case "booking-off":
        return "Dieses Spiel kann die App nicht stornieren.";
      case "too-late":
        return "Weniger als 24 Stunden vor dem Spiel storniert die App nicht mehr.";
      case "booking-site":
        if (e.detail) return `Padel Ten sagt: ${e.detail}`;
        return "Padel Ten hat das Stornieren nicht angenommen.";
    }
  }
  return "Ob storniert wurde, ist unklar. Schau bitte bei Padel Ten nach, bevor du es nochmal versuchst.";
}

/** Bei Padel Ten stornieren (Seb, 2026-12-02): on a booked game of his at
 * Padel Ten, the app signs in with his login and finds the reservation;
 * "Jetzt stornieren" cancels it there, and the game is a proposal again.
 * Never within 24 hours of the game. onCancelled gets the game. */
export function CancelSheet({
  g,
  onClose,
  onCancelled,
}: {
  g: Game;
  onClose: () => void;
  onCancelled: (g: Game) => void;
}) {
  // A query, so it asks once per opening: each ask signs in at Padel Ten.
  const preview = useQuery({
    queryKey: ["cancel-preview", g.id],
    queryFn: () =>
      call(
        api.POST("/api/v1/games/{gameId}/booking/cancel/preview", {
          params: { path: { gameId: g.id } },
        }),
      ),
    retry: false,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
  const cancelKey = useWriteKey();
  const cancel = useMutation({
    mutationFn: () =>
      call(
        api.POST("/api/v1/games/{gameId}/booking/cancel", {
          params: { path: { gameId: g.id }, header: { "Idempotency-Key": cancelKey(g.id) } },
        }),
      ),
    onSuccess: onCancelled,
  });
  const p = preview.data;
  return (
    <Sheet label="Bei Padel Ten stornieren" wide="dialog" onClose={onClose}>
      <h2 className="mb-1 text-lg font-semibold">Bei Padel Ten stornieren</h2>
      <p className="mb-3 text-sm text-ink-muted">
        {g.court}, {dayLabel(g.day)}, {span(g.start, g.minutes)}
      </p>
      {preview.isFetching && <p className="mb-3">Frage Padel Ten …</p>}
      {cancel.isPending && <p className="mb-3">Storniere bei Padel Ten …</p>}
      {preview.isError && !preview.isFetching && (
        <p role="alert" className="mb-3 text-sm text-danger-text">
          {preview.error instanceof ApiError &&
          preview.error.kind === "booking-site" &&
          preview.error.detail
            ? `Padel Ten sagt: ${preview.error.detail}`
            : "Das hat nicht geklappt. Versuch es nochmal."}
        </p>
      )}
      {p && !preview.isFetching && (
        <div className="mb-3 text-sm">
          <p>
            {p.found
              ? "Padel Ten hat den Platz für diese Zeit reserviert."
              : "Bei Padel Ten finde ich für diese Zeit keine Reservierung."}
          </p>
          {p.found && (
            <p className="mt-2 text-ink-muted">
              {p.cancellable
                ? "Padel Ten storniert die Reservierung; bis 24 Stunden vorher bekommst du den Betrag als Spielguthaben zurück. Das Spiel steht danach wieder als Vorschlag, alle, die dabei sind, bekommen eine Mitteilung."
                : "Weniger als 24 Stunden vor dem Spiel, oder Padel Ten bietet hier kein Stornieren an: storniere bitte auf der Seite von Padel Ten."}
            </p>
          )}
        </div>
      )}
      {cancel.isError && (
        <p role="alert" className="mb-3 text-sm text-danger-text">
          {cancelFailure(cancel.error)}
        </p>
      )}
      <div className="flex flex-col gap-2">
        {p?.cancellable && !preview.isFetching && !cancel.isError && (
          <button
            type="button"
            className={`${primary} w-full`}
            disabled={cancel.isPending}
            onClick={() => cancel.mutate()}
          >
            Jetzt stornieren
          </button>
        )}
        {preview.isError && !preview.isFetching && (
          <button
            type="button"
            className={`${quiet} w-full`}
            onClick={() => void preview.refetch()}
          >
            Nochmal fragen
          </button>
        )}
        <button
          type="button"
          className={`${quiet} w-full`}
          disabled={cancel.isPending}
          onClick={onClose}
        >
          Schließen
        </button>
      </div>
    </Sheet>
  );
}
