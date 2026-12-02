// Bei Padel Ten buchen (Seb, 2026-12-02; docs/design/booking-sites.md): on
// a proposed game of his at Padel Ten, Seb alone (canBook) opens a sheet
// where the app signs in with his login there and reads the booking form:
// price, his Spielguthaben, how it would be paid. This first step books
// nothing; the form is sent in the next one, once this showed it.
import { Sheet } from "@burgstaller/web/sheet";
import { useQuery } from "@tanstack/react-query";
import { api, ApiError, call, type Game } from "../api/client";
import { quiet } from "../ui";
import { dayLabel, span } from "./games";

function failure(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.kind) {
      case "court-gone":
        return "Padel Ten hat den Platz für diese Zeit nicht mehr frei.";
      case "booking-off":
        return "Dieses Spiel kann die App nicht buchen.";
      case "booking-site":
        return e.detail
          ? `Padel Ten sagt: ${e.detail}`
          : "Padel Ten hat das Buchungsformular nicht geöffnet.";
    }
  }
  return "Das hat nicht geklappt. Versuch es nochmal.";
}

/** The sheet: what Padel Ten's form would book, read with Seb's login. */
export function BookingSheet({ g, onClose }: { g: Game; onClose: () => void }) {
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
  const p = preview.data;
  return (
    <Sheet label="Bei Padel Ten buchen" wide="dialog" onClose={onClose}>
      <h2 className="mb-1 text-lg font-semibold">Bei Padel Ten buchen</h2>
      <p className="mb-3 text-sm text-ink-muted">
        {g.court}, {dayLabel(g.day)}, {span(g.start, g.minutes)}
      </p>
      {preview.isFetching && <p className="mb-3">Frage Padel Ten …</p>}
      {preview.isError && !preview.isFetching && (
        <p role="alert" className="mb-3 text-sm text-danger-text">
          {failure(preview.error)}
        </p>
      )}
      {p && (
        <div className="mb-3 text-sm">
          <p className="mb-2">Das Buchungsformular ist offen, mit deinem Login.</p>
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
            <dt className="text-ink-muted">Preis</dt>
            <dd>{p.prices.length ? p.prices.join(" · ") : "steht nicht im Formular"}</dd>
            <dt className="text-ink-muted">Guthaben</dt>
            <dd>{p.credit ?? "steht nicht im Formular"}</dd>
            <dt className="text-ink-muted">Bezahlen</dt>
            <dd>{p.payments.filter(Boolean).join(", ") || "keine Auswahl"}</dd>
            {p.durations.length > 0 && (
              <>
                <dt className="text-ink-muted">Dauer</dt>
                <dd>{p.durations.join(", ")}</dd>
              </>
            )}
          </dl>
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
          <p className="mt-3 text-ink-muted">
            Noch wird nichts abgeschickt: Das Buchen selbst kommt im nächsten Schritt, sobald wir
            das Formular kennen. Bis dahin buchst du wie bisher über „Zur Buchung“.
          </p>
        </div>
      )}
      <div className="flex flex-col gap-2">
        {preview.isError && !preview.isFetching && (
          <button
            type="button"
            className={`${quiet} w-full`}
            onClick={() => void preview.refetch()}
          >
            Nochmal fragen
          </button>
        )}
        <button type="button" className={`${quiet} w-full`} onClick={onClose}>
          Schließen
        </button>
      </div>
    </Sheet>
  );
}
