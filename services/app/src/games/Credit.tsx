// Seb's Spielguthaben at Padel Ten (Seb, 2026-12-03; docs/design/
// booking-sites.md, "Spielguthaben"): the app reads it from the booking
// form with every booking it makes, so Mehr shows him what is left after
// the latest one. Nobody else sees it, and before the first booking there
// is nothing to show.
import { useQuery } from "@tanstack/react-query";
import { api, call, type BookingCredit } from "../api/client";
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
  if (!owner || !credit.data) return null;
  const c = credit.data;
  return (
    <section className={`${card} mt-4 px-4 py-3`} aria-label="Spielguthaben">
      <div className="flex items-baseline gap-3">
        <span className="flex-1 font-medium text-ink">Guthaben bei {c.venueName}</span>
        <span className="text-lg font-semibold text-ink">{euros(c.credit.amount)}</span>
      </div>
      <p className="m-0 mt-1 text-[13px] text-ink-muted">
        Stand {seenText(c.seenAt)}, vorher {euros(c.before.amount)}.
      </p>
    </section>
  );
}
