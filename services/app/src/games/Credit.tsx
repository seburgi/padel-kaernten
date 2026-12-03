// Seb's Spielguthaben at Padel Ten (Seb, 2026-12-03; docs/design/
// booking-sites.md, "Spielguthaben"): the app reads it from the booking
// form with every booking it makes, so Mehr shows him what is left after
// the latest one. Nobody else sees it, and before the first booking there
// is nothing to show.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, call, useWriteKey, type BookingCredit } from "../api/client";
import { card } from "../ui";
import { euros } from "./games";

/** "nach der Buchung vom 10.12., 19:02". */
export function seenText(at: string): string {
  const t = new Date(at);
  const day = t.toLocaleDateString("de-AT", {
    timeZone: "Europe/Vienna",
    day: "numeric",
    month: "numeric",
  });
  const time = t.toLocaleTimeString("de-AT", {
    timeZone: "Europe/Vienna",
    hour: "2-digit",
    minute: "2-digit",
  });
  return `nach der Buchung vom ${day}, ${time}`;
}

export function Credit({ owner }: { owner: boolean }) {
  const credit = useQuery({
    queryKey: ["booking-credit"],
    enabled: owner,
    retry: false,
    queryFn: (): Promise<BookingCredit> => call(api.GET("/api/v1/booking/credit")),
  });
  if (!owner) return null;
  const c = credit.data;
  return (
    <>
      {c && (
        <section className={`${card} mt-4 px-4 py-3`} aria-label="Spielguthaben">
          <div className="flex items-baseline gap-3">
            <span className="flex-1 font-medium text-ink">Guthaben bei {c.venueName}</span>
            <span className="text-lg font-semibold text-ink">{euros(c.credit.amount)}</span>
          </div>
          <p className="m-0 mt-1 text-[13px] text-ink-muted">
            Stand {seenText(c.seenAt)}, vorher {euros(c.before.amount)}.
          </p>
        </section>
      )}
      <AutoBooking />
    </>
  );
}

/** Seb's switch for the app's own booking at Padel Ten: on, it books every
 * game of his groups once all are in, also those he does not play. */
function AutoBooking() {
  const client = useQueryClient();
  const key = useWriteKey();
  const auto = useQuery({
    queryKey: ["booking-auto"],
    retry: false,
    queryFn: () => call(api.GET("/api/v1/booking/auto")),
  });
  const set = useMutation({
    mutationFn: (on: boolean) =>
      call(
        api.PUT("/api/v1/booking/auto", {
          params: { header: { "Idempotency-Key": key({ on }) } },
          body: { on },
        }),
      ),
    onSuccess: (data) => client.setQueryData(["booking-auto"], data),
  });
  if (!auto.data) return null;
  const on = auto.data.on;
  return (
    <section className={`${card} mt-4 px-4 py-3`} aria-label="Automatisch buchen">
      <label className="flex min-h-11 items-center gap-3">
        <span className="flex-1 font-medium text-ink">Automatisch buchen</span>
        <input
          type="checkbox"
          role="switch"
          className="h-5 w-5"
          checked={on}
          disabled={set.isPending}
          onChange={(e) => set.mutate(e.target.checked)}
        />
      </label>
      <p className="m-0 mt-1 text-[13px] text-ink-muted">
        {on
          ? "Die App bucht jedes Spiel deiner Gruppen bei Padel Ten mit deinem Zugang und Guthaben, sobald alle dabei sind, auch wenn du nicht mitspielst."
          : "Aus: Die App bucht nichts selbst. Wer ein Spiel vorschlägt, bucht es wie früher."}
      </p>
      {set.isError && (
        <p role="alert" className="m-0 mt-1 text-sm text-danger-text">
          Das hat nicht geklappt. Versuch es nochmal.
        </p>
      )}
    </section>
  );
}
