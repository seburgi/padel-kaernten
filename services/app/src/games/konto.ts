// The Konto's shared pieces (docs/design/konto.md): reading amounts typed
// in euros, saying a balance in words, and the account's query.
import { useQuery } from "@tanstack/react-query";
import { api, ApiError, call } from "../api/client";
import { euros, shown } from "./games";

/** "12,50", "12.5", "12" or "12,50 €" in cents; null for anything else or
 * nothing at all. */
export function parseEuros(text: string): number | null {
  const t = text.replace(/€/g, "").replace(/\s/g, "");
  const m = /^(\d{1,4})(?:[.,](\d{1,2}))?$/.exec(t);
  if (!m) return null;
  return Number(m[1]) * 100 + (m[2] ? Number(m[2].padEnd(2, "0")) : 0);
}

/** "12,50" for an amount field. */
export function euroField(cents: number): string {
  return (cents / 100).toFixed(2).replace(".", ",");
}

/** A balance with someone in words: what they owe, what one owes, or even. */
export function balanceText(p: { email: string; name: string }, cents: number): string {
  if (cents > 0) return `${shown(p)} schuldet dir ${euros(cents)}`;
  if (cents < 0) return `Du schuldest ${shown(p)} ${euros(-cents)}`;
  return `Mit ${shown(p)} ausgeglichen`;
}

export function useKonto(enabled = true) {
  return useQuery({
    queryKey: ["konto"],
    enabled,
    queryFn: () => call(api.GET("/api/v1/konto")),
    retry: false,
  });
}

/** What Mehr says beside Konto: what one owes in all, or is owed. */
export function kontoNote(
  balances: { amount: { amount: number } }[] | undefined,
): string | undefined {
  if (!balances || balances.length === 0) return undefined;
  const sum = balances.reduce((n, b) => n + b.amount.amount, 0);
  if (sum < 0) return `−${euros(-sum)}`;
  if (sum > 0) return `+${euros(sum)}`;
  return undefined;
}

export function kontoErrorText(e: unknown): string {
  if (e instanceof ApiError) {
    switch (e.kind) {
      case "not-together":
        return "Das geht nur mit Leuten aus deinen Gruppen.";
      case "not-taking-part":
        return "Das können nur die, die beim Spiel dabei waren.";
      case "not-creditor":
        return "Das kann nur, wer das Geld bekommen sollte.";
      case "invalid-konto":
        return "Bitte einen Betrag zwischen 1 Cent und 1000 € eingeben.";
    }
  }
  return "Das hat nicht geklappt. Versuch es nochmal.";
}
