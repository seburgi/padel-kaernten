# Konto: who owes whom, without paying every game

Seb, 2026-12-03: instead of sending each game's share back and forth,
everyone has a running account with whoever paid for them, and now and
then transfers, say, 50 € and enters it in the app. The vision and the
decisions are in Seb's doc "Padel: Konto und Buchen ohne Seb".

## How it works

- **Entries, never changed** (`games/konto.go`, migration 0017): every
  movement is a row in `konto_entries`: `debtor` owes `creditor` `cents`
  more (negative: less). Kinds: `share` (a game's share), `expense`
  (drinks and the like), `payment` (money sent, negative), `rejected`
  (cancels a payment) and `change` (a correction of another row, by its
  `ref`). A row is never updated or deleted; an amount now is the row plus
  its changes. A balance between two people is the sum of every row
  between them, whichever way round: one account per pair, across all
  groups (Seb, 2026-12-03: "über alle Gruppen").
- **Shares** (`Service.Settle`): once a booked game with `games.konto` is
  over (its end passed, in Vienna), each player in, and each player out
  too late, owes whoever booked it (`booked_by`, else whoever proposed)
  the price per head over the places, rounded to the cent. Whoever booked
  owes nothing; reserves owe nothing. It runs lazily, whenever an account
  or a game's amounts are read, and once per game (`settled_at`, and a
  unique share per game and debtor).
- **Locked within 24 hours** (`games.Late`, `ErrLocked`, 409 `locked`;
  Seb, 2026-12-03, evening): a booked game that starts in less than 24
  hours can no longer be called off, moved or unbooked in the app, and
  nobody in may say no or be taken out (a reserve may still leave). Who
  is in then pays (the API hands `locked` on the game). Earlier the same
  day a no then, without a reserve, cost the share instead
  (`game_players.late_out`); nothing sets it any more, but the shares
  still count such rows.
- **A game's amounts** (`GET /api/v1/games/{gameId}/konto`): everyone who
  took part (`TakesPart`: in, out too late, proposed or booked) sees its
  shares and expenses and may change any of them (`PUT
  …/konto/{entryId}`, a `change` row to the new amount, 0 to 1000 €) or
  enter an expense (`POST …/expenses`: who paid, what for, an amount for
  each of the others; the app splits a total evenly). Seb, 2026-12-03:
  "Jeder Teilnehmer kann Beträge eines Spiels editieren."
- **Payments** (`POST /api/v1/konto/payments`, `to` or `from`, amount,
  note): count at once (Seb: "Sofort gutschreiben"). Either side may enter
  one, with anyone who shares a group (409 `not-together` otherwise); the
  other side hears by push. The one who should have got the money, if
  someone else entered it, may say "Nicht angekommen" (`…/{entryId}/
  reject`), which adds a `rejected` row and tells the payer.
- **Credit**: paying more than one owes is fine, and stands as credit
  (Seb: "Ja das passt"). No limit either way (Seb: "Wenn es sich ausgeht
  geht es sich aus").
- **Where it shows**: Mehr → Konto (`/konto`, `KontoPage`): one line per
  person with a balance ("Seb schuldet dir 12 €", "Du schuldest Seb
  24,75 €"), Überwiesen / Erhalten to enter a payment (none beside an
  even balance), "Überweisung oder
  Vorauszahlung eintragen" for anyone who shares a group (`Konto.people`),
  also before any game, and the movements. Movements carry no plus or
  minus: the words say which way (`KontoEntry.toMe`): "Von Günther
  erhalten" / "An Seb gezahlt" with who entered it, and for shares and
  expenses "Michi schuldet dir das" / "Du schuldest das Seb" (Seb,
  2026-12-22: signed amounts were "nicht so ganz intuitiv"). Above the movements,
  "Kommt nach dem Spiel" lists the booked games not over yet with each
  share they will bring (`Konto.coming`, `Service.Coming`, the same sum
  Settle writes), not counted in the balances (Seb, 2026-12-22: the
  account looked empty before the first game ended).
  Mehr shows the sum beside Konto. On a game that is over, the section
  Konto (`GameKontoSection`) lists the shares and expenses with Ändern
  and Ausgabe eintragen.
- **Push** (`notify.md`): a payment to the one it is for, a rejection to
  the payer, an expense to the others in the game.

## Deliberately not

- **No "Stimmt nicht" flow** for amounts: anyone in the game corrects
  them directly (Seb, 2026-12-03). Every change stays visible as its own
  row.
- **No old games.** Games from before 2026-12-03 have `konto` false and
  finish with Bezahlen (`games.md`); new games have `pay` false (Seb:
  "Nur ab jetzt").
- **No netting across three people.** A owes B and B owes C stays two
  balances; only each pair is netted.
- **No confirmation of payments** before they count; only rejection after.
- **Seb's Spielguthaben is nobody's debt.** What Seb loaded at the venue
  is his; debt comes only from playing (Seb, 2026-12-03).

## Traps

- A game without a price puts no shares on the accounts, so there is
  nothing to change; enter it as an expense instead.
- A cancelled game is never settled. That is right only because a booked
  game cannot be cancelled within 24 hours (`ErrLocked`); loosen that and
  the reservation's cost goes on nobody's account.
- Changing an amount writes the difference, not the new amount: read
  amounts through `entryColumns`, never `cents` alone.
- `Erhalten` entered by the receiver tells nobody yet.
